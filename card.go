package newebpay

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// statusCancelQueued means the bank cancels the authorisation in a batch.
const statusCancelQueued = "TRA20001"

// CardRequest names one card trade and an amount. Set MerchantOrderNo or
// TradeNo; TradeNo wins when both are set.
type CardRequest struct {
	MerchantOrderNo string
	TradeNo         string
	// Amount must equal the authorised amount for CancelAuthorization, and for
	// installment and reward point payments. Other captures and refunds may be
	// partial.
	Amount int64
}

func (req CardRequest) validate(op string) error {
	c := &checker{op: op}
	if req.MerchantOrderNo != "" || req.TradeNo == "" {
		c.orderNo("MerchantOrderNo", req.MerchantOrderNo)
	}
	if req.TradeNo != "" {
		c.length("TradeNo", req.TradeNo, 20)
	}
	c.amount("Amount", req.Amount, maxAmount)
	return c.err
}

func (req CardRequest) params(c *Client, version string) params {
	p := params{url.Values{}}
	p.text("RespondType", "JSON")
	p.text("Version", version)
	p.text("TimeStamp", c.timestamp())
	p.text("Amt", amountText(req.Amount))
	p.text("MerchantOrderNo", req.MerchantOrderNo)
	p.text("TradeNo", req.TradeNo)
	if req.TradeNo != "" {
		p.text("IndexType", "2")
	} else {
		p.text("IndexType", "1")
	}
	return p
}

// CardResult is the accepted card operation.
type CardResult struct {
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	// Queued is true when CancelAuthorization was accepted for the bank's
	// batch (TRA20001). Query the trade for the final state. The other fields
	// may then be empty.
	Queued  bool
	Message string
}

// CancelAuthorization gives up a card authorisation that was not captured
// (NPA-B01).
func (c *Client) CancelAuthorization(ctx context.Context, req CardRequest) (*CardResult, error) {
	const op = "CancelAuthorization"
	if err := req.validate(op); err != nil {
		return nil, err
	}
	resp, err := c.post(ctx, op, "/API/CreditCard/Cancel", c.encryptedForm(req.params(c, "1.0").Values), write)
	if err != nil {
		return nil, err
	}
	if resp.top.get("Status") == statusCancelQueued {
		r := &reader{fields: resp.body()}
		return &CardResult{
			MerchantOrderNo: r.str("MerchantOrderNo"), TradeNo: r.str("TradeNo"),
			Amount: req.Amount, Queued: true, Message: resp.top.get("Message"),
		}, nil
	}
	return c.cardResult(op, req, resp, true)
}

// Capture requests payment of an authorisation (請款, NPA-B031).
func (c *Client) Capture(ctx context.Context, req CardRequest) (*CardResult, error) {
	return c.closeTrade(ctx, "Capture", req, "1", false)
}

// CancelCapture withdraws a capture that is still queued (NPA-B033).
func (c *Client) CancelCapture(ctx context.Context, req CardRequest) (*CardResult, error) {
	return c.closeTrade(ctx, "CancelCapture", req, "1", true)
}

// Refund returns money from a captured card trade (退款, NPA-B032). It is sent
// once. After [ErrUnknownOutcome], compare [Trade.BackBalance] from
// [Client.QueryTrade] before refunding again: a second partial refund is
// accepted as a new one.
func (c *Client) Refund(ctx context.Context, req CardRequest) (*CardResult, error) {
	return c.closeTrade(ctx, "Refund", req, "2", false)
}

// CancelRefund withdraws a refund that is still queued (NPA-B034).
func (c *Client) CancelRefund(ctx context.Context, req CardRequest) (*CardResult, error) {
	return c.closeTrade(ctx, "CancelRefund", req, "2", true)
}

func (c *Client) closeTrade(ctx context.Context, op string, req CardRequest, closeType string, cancel bool) (*CardResult, error) {
	if err := req.validate(op); err != nil {
		return nil, err
	}
	p := req.params(c, "1.1")
	p.text("CloseType", closeType)
	p.flag("Cancel", cancel)
	resp, err := c.post(ctx, op, "/API/CreditCard/Close", c.encryptedForm(p.Values), write)
	if err != nil {
		return nil, err
	}
	return c.cardResult(op, req, resp, false)
}

func (c *Client) cardResult(op string, req CardRequest, resp response, signed bool) (*CardResult, error) {
	if err := resp.check(op, statusSuccess); err != nil {
		return nil, err
	}
	r := &reader{fields: resp.body()}
	result := &CardResult{
		MerchantOrderNo: r.need("MerchantOrderNo"),
		TradeNo:         r.need("TradeNo"),
		Amount:          r.needInteger("Amt"),
		Message:         resp.top.get("Message"),
	}
	if r.err != nil {
		return nil, unknown(op, resp.http, r.err)
	}
	if signed {
		if err := c.verifyCheckCode(r); err != nil {
			return nil, unknown(op, resp.http, errors.Join(ErrInvalidSignature, err))
		}
	}
	if err := sameTrade(result.MerchantOrderNo, req.MerchantOrderNo, result.TradeNo, req.TradeNo, result.Amount, req.Amount); err != nil {
		return nil, unknown(op, resp.http, err)
	}
	return result, nil
}

// sameTrade confirms that a success is about the trade and amount that were
// asked for. An empty wanted identifier was not sent.
func sameTrade(orderNo, wantOrderNo, tradeNo, wantTradeNo string, amount, wantAmount int64) error {
	if wantOrderNo != "" && orderNo != wantOrderNo || wantTradeNo != "" && tradeNo != wantTradeNo {
		return fmt.Errorf("answer is about order %q, trade %q", orderNo, tradeNo)
	}
	if amount != wantAmount {
		return fmt.Errorf("answer is about amount %d, not %d", amount, wantAmount)
	}
	return nil
}
