package newebpay

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"time"
)

// WalletRefundRequest refunds an e-wallet payment.
type WalletRefundRequest struct {
	MerchantOrderNo string
	// Amount may be partial, except for Taiwan Pay.
	Amount int64
	// PaymentType is ESUNWALLET, LINEPAY, TAIWANPAY, TWQR, EZPALIPAY or
	// EZPWECHAT.
	PaymentType PaymentType
}

// BNPLRefundRequest cancels or refunds a BNPL payment.
type BNPLRefundRequest struct {
	MerchantOrderNo string
	// Amount equals the order amount to cancel an uncaptured payment. A refund
	// may be partial.
	Amount      int64
	PaymentType PaymentType // AFTEE or OPPAY
	Reason      string      // at most 100 characters
}

// BNPLCaptureRequest captures a BNPL payment in full.
type BNPLCaptureRequest struct {
	MerchantOrderNo string
	Amount          int64
	PaymentType     PaymentType // AFTEE or OPPAY
}

// WalletResult is an accepted e-wallet or BNPL operation.
type WalletResult struct {
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	// Time is RefundDate or CloseDate.
	Time time.Time
	// RefundType is "cancel" or "refund" on a BNPL refund.
	RefundType  string
	BankCode    string // e-wallet only
	BankMessage string // e-wallet only
	Message     string
}

// RefundWallet refunds an e-wallet payment (NPA-B06). It takes effect at once
// and cannot be withdrawn. After [ErrUnknownOutcome], query the trade first.
// LINE Pay does not report BackBalance, so check RefundState or its console.
func (c *Client) RefundWallet(ctx context.Context, req WalletRefundRequest) (*WalletResult, error) {
	const op = "RefundWallet"
	allowed := []PaymentType{PaymentESunWallet, PaymentLinePay, PaymentTaiwanPay, PaymentTWQR, PaymentAlipay, PaymentWeChatPay}
	check := &checker{op: op}
	check.wallet(req.MerchantOrderNo, req.Amount, req.PaymentType, allowed)
	if check.err != nil {
		return nil, check.err
	}
	return c.walletCall(ctx, op, "/API/EWallet/refund", "1.0", "1000", "RefundAmount", "RefundDate", walletPayload{
		MerchantOrderNo: req.MerchantOrderNo,
		Amount:          amountText(req.Amount),
		PaymentType:     req.PaymentType,
	}, req.Amount)
}

// RefundBNPL cancels or refunds an AFTEE or OPPAY payment within one year
// (NPA-B07).
func (c *Client) RefundBNPL(ctx context.Context, req BNPLRefundRequest) (*WalletResult, error) {
	const op = "RefundBNPL"
	check := &checker{op: op}
	check.wallet(req.MerchantOrderNo, req.Amount, req.PaymentType, []PaymentType{PaymentAFTEE, PaymentOPPAY})
	check.required("Reason", req.Reason, 100)
	if check.err != nil {
		return nil, check.err
	}
	return c.walletCall(ctx, op, "/API/Bnpl/refund", "1.1", statusSuccess, "RefundAmount", "RefundDate", walletPayload{
		MerchantOrderNo: req.MerchantOrderNo,
		Amt:             amountText(req.Amount),
		PaymentType:     req.PaymentType,
		Reason:          req.Reason,
	}, req.Amount)
}

// CaptureBNPL captures an AFTEE payment within 89 days or an OPPAY payment
// within 365 days (NPA-B62).
func (c *Client) CaptureBNPL(ctx context.Context, req BNPLCaptureRequest) (*WalletResult, error) {
	const op = "CaptureBNPL"
	check := &checker{op: op}
	check.wallet(req.MerchantOrderNo, req.Amount, req.PaymentType, []PaymentType{PaymentAFTEE, PaymentOPPAY})
	if check.err != nil {
		return nil, check.err
	}
	return c.walletCall(ctx, op, "/API/Bnpl/settle", "1.1", statusSuccess, "Amount", "CloseDate", walletPayload{
		MerchantOrderNo: req.MerchantOrderNo,
		Amt:             amountText(req.Amount),
		PaymentType:     req.PaymentType,
	}, req.Amount)
}

func (c *checker) wallet(orderNo string, amount int64, payment PaymentType, allowed []PaymentType) {
	c.orderNo("MerchantOrderNo", orderNo)
	c.amount("Amount", amount, maxAmount)
	if !slices.Contains(allowed, payment) {
		c.fail("PaymentType", "is not supported by this API")
	}
}

type walletPayload struct {
	MerchantOrderNo string      `json:"MerchantOrderNo"`
	Amount          string      `json:"Amount,omitempty"` // e-wallet
	Amt             string      `json:"Amt,omitempty"`    // BNPL
	TimeStamp       int64       `json:"TimeStamp"`
	PaymentType     PaymentType `json:"PaymentType"`
	Reason          string      `json:"Reason,omitempty"`
}

func (c *Client) walletCall(ctx context.Context, op, path, version, success, amountField, timeField string, payload walletPayload, amount int64) (*WalletResult, error) {
	payload.TimeStamp = c.cfg.Now().Unix()
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, &Error{Op: op, Kind: KindInvalidInput, Err: err}
	}
	encrypted := c.encrypt(string(plain))
	resp, err := c.post(ctx, op, path, url.Values{
		"UID_":         {c.cfg.MerchantID},
		"Version_":     {version},
		"EncryptData_": {encrypted},
		"RespondType_": {"JSON"},
		"HashData_":    {c.hashData(encrypted)},
	}, write)
	if err != nil {
		return nil, err
	}
	if err := resp.check(op, success); err != nil {
		return nil, err
	}

	// From here NewebPay says it applied the request, so a payload that cannot
	// be trusted or read is an unknown outcome and never a refusal.
	data := resp.top.get("EncryptData")
	if !sameHash(resp.top.get("HashData"), c.hashData(data)) {
		return nil, unknown(op, resp.http, errors.Join(ErrInvalidSignature, errors.New("HashData does not match EncryptData")))
	}
	decrypted, err := c.decrypt(data)
	if err != nil {
		return nil, unknown(op, resp.http, err)
	}
	rec, err := decodeRecord(decrypted)
	if err != nil {
		return nil, unknown(op, resp.http, err)
	}
	r := &reader{fields: rec.body()}
	result := &WalletResult{
		MerchantOrderNo: r.need("MerchantOrderNo"),
		TradeNo:         r.need("TradeNo"),
		Amount:          r.needInteger(amountField),
		Time:            r.time(timeField),
		RefundType:      r.str("RefundType"),
		BankCode:        r.str("BankCode"),
		BankMessage:     r.str("BankMessage"),
		Message:         resp.top.get("Message"),
	}
	if r.err == nil {
		r.err = sameTrade(result.MerchantOrderNo, payload.MerchantOrderNo, "", "", result.Amount, amount)
	}
	if r.err != nil {
		return nil, unknown(op, resp.http, r.err)
	}
	return result, nil
}
