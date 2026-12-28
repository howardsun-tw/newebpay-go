package newebpay

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// TradeStatus is the state of one trade (支付狀態).
type TradeStatus string

const (
	TradeUnpaid    TradeStatus = "0"
	TradePaid      TradeStatus = "1"
	TradeFailed    TradeStatus = "2"
	TradeCancelled TradeStatus = "3"
	TradeRefunded  TradeStatus = "6"
	// TradePending appears only in [Trade.OrderStatus]: the payer has paid and
	// the bank has not confirmed yet.
	TradePending TradeStatus = "9"
)

// PaymentType is a payment method in a callback or query.
type PaymentType string

const (
	PaymentCredit     PaymentType = "CREDIT"
	PaymentATM        PaymentType = "VACC"
	PaymentWebATM     PaymentType = "WEBATM"
	PaymentBarcode    PaymentType = "BARCODE"
	PaymentCVS        PaymentType = "CVS"
	PaymentCVSCOM     PaymentType = "CVSCOM"
	PaymentLinePay    PaymentType = "LINEPAY"
	PaymentESunWallet PaymentType = "ESUNWALLET"
	PaymentTaiwanPay  PaymentType = "TAIWANPAY"
	PaymentTWQR       PaymentType = "TWQR"
	PaymentAlipay     PaymentType = "EZPALIPAY"
	PaymentWeChatPay  PaymentType = "EZPWECHAT"
	PaymentBitoPro    PaymentType = "BITOPRO"
	PaymentAFTEE      PaymentType = "AFTEE"
	PaymentOPPAY      PaymentType = "OPPAY"
)

func (p PaymentType) isBNPL() bool { return p == PaymentAFTEE || p == PaymentOPPAY }

// SettlementState is the progress of a capture (請款) or refund (退款).
type SettlementState string

const (
	SettlementNone       SettlementState = "none"
	SettlementQueued     SettlementState = "queued" // can still be cancelled
	SettlementProcessing SettlementState = "processing"
	SettlementCompleted  SettlementState = "completed"
	SettlementFailed     SettlementState = "failed"
	// SettlementUnknown is a missing or undocumented status.
	SettlementUnknown SettlementState = "unknown"
)

// QueryTradeRequest identifies one trade.
type QueryTradeRequest struct {
	// MerchantOrderNo may also be the OrderNo of a [PeriodCharge].
	MerchantOrderNo string
	// Amount must equal the order amount; it is part of the signature.
	Amount int64
}

// Trade is NewebPay's current view of one trade.
type Trade struct {
	MerchantID      string
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	Status          TradeStatus // TradeStatus
	OrderStatus     TradeStatus // convenience store, LINE Pay and ATM only
	PaymentType     PaymentType
	PaymentMethod   string // CREDIT, FOREIGN, APPLEPAY, …
	CreateTime      time.Time
	PayTime         time.Time // zero until paid
	FundTime        time.Time // expected payout date; zero when not set

	// CloseStatus and BackStatus are NewebPay's raw codes. CloseStatus means
	// different things per payment type; use CaptureState and RefundState.
	CloseStatus string
	BackStatus  string
	// CloseAmount is the captured amount and BackBalance what can still be
	// refunded.
	CloseAmount int64
	BackBalance int64

	RespondCode string
	RespondMsg  string
	AuthCode    string
	ECI         string
	Card6No     string
	Card4No     string
	AuthBank    string
	Inst        int64 // number of installments
	InstFirst   int64
	InstEach    int64

	// PayInfo is the payment code, barcodes or "(bank)account".
	PayInfo    string
	ExpireDate time.Time

	// ShopMerchantID is the store that took the payment, for a composite store.
	ShopMerchantID string

	// Raw holds every parameter under NewebPay's own name, including those
	// without a field here.
	Raw map[string]string
}

// Paid reports that the payment succeeded. A card payment is then authorised;
// see [Trade.CaptureState] for the capture.
func (t *Trade) Paid() bool { return t.Status == TradePaid }

// CaptureState reads CloseStatus, whose codes differ for BNPL.
func (t *Trade) CaptureState() SettlementState {
	if t.PaymentType.isBNPL() {
		switch t.CloseStatus {
		case "0":
			return SettlementNone
		case "1":
			return SettlementProcessing
		case "2":
			return SettlementCompleted
		case "3":
			return SettlementFailed
		}
		return SettlementUnknown
	}
	return settlementState(t.CloseStatus)
}

// RefundState reads BackStatus.
func (t *Trade) RefundState() SettlementState { return settlementState(t.BackStatus) }

func settlementState(code string) SettlementState {
	switch code {
	case "0":
		return SettlementNone
	case "1":
		return SettlementQueued
	case "2":
		return SettlementProcessing
	case "3":
		return SettlementCompleted
	case "4":
		return SettlementFailed
	}
	return SettlementUnknown
}

// QueryTrade reads one trade (NPA-B02) and verifies its CheckCode. An order
// NewebPay does not have is [ErrNotFound]; asking too often for such orders
// locks the store's queries for four hours ([ErrRateLimited]), so do not poll
// for an order whose payer may never have opened the payment page.
func (c *Client) QueryTrade(ctx context.Context, req QueryTradeRequest) (*Trade, error) {
	const op = "QueryTrade"
	check := &checker{op: op}
	check.orderNoUpTo("MerchantOrderNo", req.MerchantOrderNo, maxQueryOrderNo)
	check.amount("Amount", req.Amount, maxAmount)
	if check.err != nil {
		return nil, check.err
	}

	amount := amountText(req.Amount)
	p := params{url.Values{}}
	p.text("MerchantID", c.cfg.MerchantID)
	p.text("Version", "1.3")
	p.text("RespondType", "JSON")
	p.text("CheckValue", c.checkValue(amount, req.MerchantOrderNo))
	p.text("TimeStamp", c.timestamp())
	p.text("MerchantOrderNo", req.MerchantOrderNo)
	p.text("Amt", amount)
	if len(c.cfg.MerchantID) >= 3 && c.cfg.MerchantID[:3] == "MS5" {
		p.text("Gateway", "Composite")
	}

	resp, err := c.post(ctx, op, "/API/QueryTradeInfo", p.Values, read)
	if err != nil {
		return nil, err
	}
	if err := resp.check(op, statusSuccess); err != nil {
		return nil, err
	}
	r := &reader{fields: resp.body()}
	trade := &Trade{
		MerchantID:      r.need("MerchantID"),
		MerchantOrderNo: r.need("MerchantOrderNo"),
		TradeNo:         r.need("TradeNo"),
		Amount:          r.needInteger("Amt"),
		Status:          TradeStatus(r.need("TradeStatus")),
		OrderStatus:     TradeStatus(r.str("OrderStatus")),
		PaymentType:     PaymentType(r.str("PaymentType")),
		PaymentMethod:   r.str("PaymentMethod"),
		CreateTime:      r.time("CreateTime"),
		PayTime:         r.time("PayTime"),
		FundTime:        r.time("FundTime"),
		CloseStatus:     r.str("CloseStatus"),
		BackStatus:      r.str("BackStatus"),
		CloseAmount:     r.integer("CloseAmt"),
		BackBalance:     r.integer("BackBalance"),
		RespondCode:     r.str("RespondCode"),
		RespondMsg:      r.str("RespondMsg"),
		AuthCode:        r.str("Auth"),
		ECI:             r.str("ECI"),
		Card6No:         r.str("Card6No"),
		Card4No:         r.str("Card4No"),
		AuthBank:        r.str("AuthBank"),
		Inst:            r.integer("Inst"),
		InstFirst:       r.integer("InstFirst"),
		InstEach:        r.integer("InstEach"),
		PayInfo:         r.str("PayInfo"),
		ExpireDate:      r.time("ExpireDate"),
		ShopMerchantID:  r.str("ShopMerchantID"),
		Raw:             resp.raw(),
	}
	if r.err != nil {
		return nil, unknown(op, resp.http, r.err)
	}
	if err := c.verifyCheckCode(r); err != nil {
		return nil, &Error{Op: op, Kind: KindInvalidSignature, HTTPStatus: resp.http, Err: err}
	}
	if trade.MerchantOrderNo != req.MerchantOrderNo {
		return nil, unknown(op, resp.http, fmt.Errorf("answer is about order %q", trade.MerchantOrderNo))
	}
	return trade, nil
}

func (c *Client) verifyCheckCode(r *reader) error {
	want := c.checkCode(r.str("Amt"), r.str("MerchantID"), r.str("MerchantOrderNo"), r.str("TradeNo"))
	if !sameHash(r.str("CheckCode"), want) {
		return errors.New("CheckCode does not match the answer")
	}
	return nil
}
