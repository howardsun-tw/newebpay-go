package newebpay

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// Experimental wire format. See docs/api-coverage.md for the source and limits.
const agreementVersion = "2.4"

func (c *Client) requireTokenSandbox(op string) error {
	if c.cfg.Environment != Testing || c.cfg.BaseURL != "https://ccore.newebpay.com" {
		return invalid(op, "Environment", "card agreements require Testing on the NewebPay test host")
	}
	return nil
}

// TokenCheckoutRequest opens a hosted recurring card agreement with a positive initial payment.
type TokenCheckoutRequest struct {
	MerchantOrderNo string
	Amount          int64
	ItemDesc        string
	Email           string
	NotifyURL       string
	ReturnURL       string
	TokenTerm       string // Stable payer ID. Keep it for subsequent charges.
}

// TokenCheckoutForm builds the experimental testing-only P1 form. It performs no I/O.
func (c *Client) TokenCheckoutForm(req TokenCheckoutRequest) (*Form, error) {
	const op = "TokenCheckoutForm"
	if err := c.requireTokenSandbox(op); err != nil {
		return nil, err
	}
	v := checker{op: op}
	v.required("TokenTerm", req.TokenTerm, 20)
	v.required("Email", strings.TrimSpace(req.Email), 50)
	v.required("NotifyURL", req.NotifyURL, 200)
	v.required("ReturnURL", req.ReturnURL, 200)
	if v.err != nil {
		return nil, v.err
	}
	return c.mpgForm(op, MPGRequest{
		MerchantOrderNo: req.MerchantOrderNo, Amount: req.Amount, ItemDesc: req.ItemDesc,
		Email: req.Email, NotifyURL: req.NotifyURL, ReturnURL: req.ReturnURL, TokenTerm: req.TokenTerm,
		Methods: PaymentMethods{Credit: true}, P3D: true, Language: LanguageChinese,
	}, true)
}

// TokenBinding contains a verified initial payment and its reusable secret.
// Store the secret securely and deduplicate notifications by TradeNo.
type TokenBinding struct {
	TradeNo    string
	TokenValue string `json:"-"`
	TokenLife  string
}

// ParseTokenCallback matches the signed testing callback against the original
// checkout. A missing token does not imply that the initial payment failed.
func (c *Client) ParseTokenCallback(form url.Values, expected TokenCheckoutRequest) (*TokenBinding, error) {
	const op = "ParseTokenCallback"
	if err := c.requireTokenSandbox(op); err != nil {
		return nil, err
	}
	t, err := c.ParseTradeCallback(form)
	if err != nil {
		return nil, err
	}
	if !t.Paid() || t.TradeNo == "-" || t.PaymentType != PaymentCredit || (t.RespondCode != "" && t.RespondCode != "00") ||
		t.MerchantOrderNo != expected.MerchantOrderNo || t.Amount <= 0 || t.Amount != expected.Amount {
		return nil, unknown(op, 0, errors.New("expected a matching paid credit card order"))
	}
	var binding TokenBinding
	binding.TradeNo = t.TradeNo
	for k, value := range t.Raw {
		switch strings.ToLower(k) {
		case "tokenvalue":
			binding.TokenValue = value
		case "tokenlife":
			binding.TokenLife = value
		case "tokenterm":
			if value != expected.TokenTerm {
				return nil, unknown(op, 0, errors.New("TokenTerm mismatch"))
			}
		}
	}
	if expected.TokenTerm == "" || !validToken(binding.TokenValue) {
		return nil, unknown(op, 0, errors.New("missing payer ID or invalid payment token"))
	}
	return &binding, nil
}

func validToken(value string) bool {
	return value != "" && value != "-" && !strings.ContainsFunc(value, func(r rune) bool { return r <= 32 || r == 127 })
}

// TokenChargeRequest authorizes one subsequent payment. Use a fresh order
// number for each payment and the TokenTerm from the original checkout.
type TokenChargeRequest struct {
	MerchantOrderNo string
	Amount          int64
	TokenTerm       string
	TokenValue      string `json:"-"`
	ItemDesc        string
	Email           string
	CardHolderName  string
	NotifyURL       string
}

// TokenCharge is a successful test authorization. It does not confirm settlement.
type TokenCharge struct {
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	TokenUseStatus  string
}

// ChargeToken attempts one experimental testing-only authorization (Pn).
// Resolve an unknown outcome with QueryTrade before considering another charge.
func (c *Client) ChargeToken(ctx context.Context, req TokenChargeRequest) (*TokenCharge, error) {
	const op = "ChargeToken"
	if err := c.requireTokenSandbox(op); err != nil {
		return nil, err
	}
	v := checker{op: op}
	v.orderNo("MerchantOrderNo", req.MerchantOrderNo)
	v.amount("Amount", req.Amount, maxAmount)
	v.required("TokenTerm", req.TokenTerm, 20)
	v.tokenTerm(req.TokenTerm)
	if !validToken(req.TokenValue) {
		v.fail("TokenValue", "must be a nonempty token without whitespace")
	}
	v.required("ItemDesc", strings.TrimSpace(req.ItemDesc), 50)
	v.required("Email", strings.TrimSpace(req.Email), 50)
	v.required("CardHolderName", strings.TrimSpace(req.CardHolderName), 45)
	v.url("NotifyURL", req.NotifyURL, 200)
	if v.err != nil {
		return nil, v.err
	}
	p := params{url.Values{}}
	p.text("MerchantID", c.MerchantID())
	p.text("Version", agreementVersion)
	p.text("TimeStamp", c.timestamp())
	p.text("RespondType", "JSON")
	p.text("MerchantOrderNo", req.MerchantOrderNo)
	p.text("Amt", amountText(req.Amount))
	p.text("TokenSwitch", "on")
	p.text("TokenTerm", req.TokenTerm)
	p.text("TokenValue", req.TokenValue)
	p.text("ProdDesc", req.ItemDesc)
	p.text("PayerEmail", req.Email)
	p.text("CardHolderName", req.CardHolderName)
	p.text("NotifyURL", req.NotifyURL)
	form := c.encryptedForm(p.Values)
	form.Set("Pos_", "JSON")
	resp, err := c.post(ctx, op, "/API/CreditCard", form, write)
	if err != nil {
		return nil, err
	}
	if err := resp.check(op, statusSuccess); err != nil {
		return nil, err
	}
	result := resp.result
	if encrypted := resp.top.get("Result"); encrypted != "" {
		plain, err := c.decrypt(encrypted)
		if err != nil {
			return nil, unknown(op, resp.http, errors.New("invalid encrypted Result"))
		}
		decoded, err := decodeJSONRecord(plain)
		if err != nil {
			return nil, unknown(op, resp.http, err)
		}
		result = decoded.top
	}
	r := reader{fields: result}
	charge := TokenCharge{
		MerchantOrderNo: r.need("MerchantOrderNo"), TradeNo: r.need("TradeNo"),
		Amount: r.needInteger("Amt"), TokenUseStatus: r.str("TokenUseStatus"),
	}
	if r.err != nil {
		return nil, unknown(op, resp.http, r.err)
	}
	if r.str("MerchantID") != c.MerchantID() || charge.MerchantOrderNo != req.MerchantOrderNo ||
		charge.Amount != req.Amount || r.str("RespondCode") != "00" || charge.TradeNo == "-" {
		return nil, unknown(op, resp.http, errors.New("expected a matching approved card authorization"))
	}
	return &charge, nil
}
