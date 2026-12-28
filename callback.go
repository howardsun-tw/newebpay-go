package newebpay

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const maxCallbackBytes = 1 << 20

// ReadCallback reads the form NewebPay posts to NotifyURL, ReturnURL or
// CustomerURL, as either urlencoded or multipart: a re-sent notification can
// use a different Content-Type from the first one.
func ReadCallback(r *http.Request) (url.Values, error) {
	const op = "ReadCallback"
	r.Body = http.MaxBytesReader(nil, r.Body, maxCallbackBytes)
	// ParseMultipartForm hides ParseForm's error when the body is not
	// multipart, so an oversized body would look like an empty form.
	err := r.ParseForm()
	if err == nil {
		err = r.ParseMultipartForm(maxCallbackBytes)
	}
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return nil, &Error{Op: op, Kind: KindMalformed, Err: err}
	}
	return r.PostForm, nil
}

// TradeCallback is a verified MPG result: a payment (NotifyURL, ReturnURL) or
// an issued payment code (CustomerURL).
type TradeCallback struct {
	// Status is SUCCESS or an error code; see [LookupCode]. SUCCESS alone does
	// not mean paid. Use [TradeCallback.Paid].
	Status  string
	Message string

	MerchantID      string
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	PaymentType     PaymentType
	PaymentMethod   string
	PayTime         time.Time // zero until paid, and always for CVSCOM
	IP              string
	EscrowBank      string

	// TradeStatus is present on BNPL payments, where it decides the outcome.
	TradeStatus TradeStatus

	// Card payments.
	RespondCode    string
	AuthCode       string
	Card6No        string
	Card4No        string
	ECI            string
	AuthBank       string
	Inst           int64
	InstFirst      int64
	InstEach       int64
	TokenUseStatus string // 1 card remembered, 2 remembered card used, 9 removed

	// Issued payment codes.
	ExpireDate time.Time // includes ExpireTime when NewebPay sent one
	BankCode   string
	CodeNo     string    // ATM account or convenience store code
	Barcodes   [3]string // empty for other methods

	// Raw holds every parameter under NewebPay's own name, for the fields of a
	// single payment method. It can include the card's expiry (Exp) and the
	// recipient's name and phone; do not log it.
	Raw map[string]string
}

// Paid reports that the money was paid or, for a card, authorised. It is false
// for an issued payment code and for a BNPL payment under manual review, which
// both arrive with Status SUCCESS. It is also false for CVSCOM (超商取貨),
// whose callback carries no PayTime: use [Client.QueryTrade] there.
func (t *TradeCallback) Paid() bool {
	if t.Status != statusSuccess || t.PayTime.IsZero() {
		return false
	}
	if t.TradeStatus != "" || t.PaymentType.isBNPL() {
		return t.TradeStatus == TradePaid
	}
	return true
}

// CodeIssued reports that the payer received an ATM account, a convenience
// store code or barcodes, and still has to pay. It is false for CVSCOM, whose
// callback carries no ExpireDate.
func (t *TradeCallback) CodeIssued() bool {
	return t.Status == statusSuccess && t.PayTime.IsZero() && !t.ExpireDate.IsZero()
}

// ParseTradeCallback verifies TradeSha, decrypts TradeInfo and reads the
// result. A failed payment is not an error: it is a callback whose Status is
// an error code. Answer NotifyURL with HTTP 200 only once the result is
// stored; NewebPay tries again up to three times otherwise.
//
// The callback carries no timestamp, so an old one can be replayed. Make
// handling idempotent per TradeNo, and compare Amount with your order.
func (c *Client) ParseTradeCallback(form url.Values) (*TradeCallback, error) {
	const op = "ParseTradeCallback"
	if kind := form.Get("EncryptType"); kind != "" && kind != "0" {
		return nil, &Error{Op: op, Kind: KindMalformed, Err: errors.New("EncryptType 1 (AES/GCM) is not supported")}
	}
	tradeInfo := form.Get("TradeInfo")
	if tradeInfo == "" || !sameHash(form.Get("TradeSha"), c.hashData(tradeInfo)) {
		return nil, &Error{Op: op, Kind: KindInvalidSignature, Err: errors.New("TradeSha does not match TradeInfo")}
	}
	plain, err := c.decrypt(tradeInfo)
	if err != nil {
		return nil, &Error{Op: op, Kind: KindInvalidSignature, Err: err}
	}
	rec, err := decodeRecord(plain)
	if err != nil {
		return nil, &Error{Op: op, Kind: KindMalformed, Err: err}
	}

	top := &reader{fields: rec.top}
	r := &reader{fields: rec.body()}
	callback := &TradeCallback{
		Status:          top.need("Status"),
		Message:         top.str("Message"),
		MerchantID:      r.str("MerchantID"),
		MerchantOrderNo: r.str("MerchantOrderNo"),
		TradeNo:         r.str("TradeNo"),
		Amount:          r.integer("Amt"),
		PaymentType:     PaymentType(r.str("PaymentType")),
		PaymentMethod:   r.str("PaymentMethod"),
		PayTime:         r.time("PayTime"),
		IP:              r.str("IP"),
		EscrowBank:      r.str("EscrowBank"),
		TradeStatus:     TradeStatus(r.str("TradeStatus")),
		RespondCode:     r.str("RespondCode"),
		AuthCode:        r.str("Auth"),
		Card6No:         r.str("Card6No"),
		Card4No:         r.str("Card4No"),
		ECI:             r.str("ECI"),
		AuthBank:        r.str("AuthBank"),
		Inst:            r.integer("Inst"),
		InstFirst:       r.integer("InstFirst"),
		InstEach:        r.integer("InstEach"),
		TokenUseStatus:  r.str("TokenUseStatus"),
		ExpireDate:      r.expiry(),
		BankCode:        r.str("BankCode"),
		CodeNo:          r.str("CodeNo"),
		Barcodes:        [3]string{r.str("Barcode_1"), r.str("Barcode_2"), r.str("Barcode_3")},
		Raw:             rec.raw(),
	}
	if callback.Status == statusSuccess {
		for _, name := range []string{"MerchantID", "MerchantOrderNo", "TradeNo", "PaymentType"} {
			r.need(name)
		}
		r.needInteger("Amt")
	}
	if err := errors.Join(top.err, r.err); err != nil {
		return nil, &Error{Op: op, Kind: KindMalformed, Err: err}
	}
	if err := c.sameMerchant(callback.MerchantID); err != nil {
		return nil, &Error{Op: op, Kind: KindInvalidSignature, Err: err}
	}
	return callback, nil
}

// expiry joins ExpireDate and ExpireTime.
func (r *reader) expiry() time.Time {
	date, clock := r.time("ExpireDate"), strings.ReplaceAll(r.str("ExpireTime"), ":", "")
	if date.IsZero() || clock == "" {
		return date
	}
	parsed, err := time.ParseInLocation("20060102 150405", date.Format("20060102")+" "+clock, taipei)
	if err != nil {
		r.fail("ExpireTime", "is not a readable time")
	}
	return parsed
}

func (c *Client) sameMerchant(id string) error {
	if id != "" && id != c.cfg.MerchantID {
		return fmt.Errorf("callback belongs to store %q", id)
	}
	return nil
}

// PeriodCallback is one decrypted periodic payment notification. At most one of
// Created, Charge and CardUpdate is set. All are nil when a sign-up failed
// without details.
type PeriodCallback struct {
	// Status is SUCCESS or an error code. A card update has none.
	Status  string
	Message string
	// Created is the result of a sign-up.
	Created *PeriodCreated
	// Charge is the result of one scheduled charge.
	Charge *PeriodCharge
	// CardUpdate is a card updater (CAU) notification.
	CardUpdate *PeriodCardUpdate
	Raw        map[string]string
}

// PeriodCreated describes a new mandate. The callback does not say whether a
// first charge was made: TradeNo is also set for the TWD 10 check, which
// NewebPay cancels. Decide from the [PeriodStart] you sent.
type PeriodCreated struct {
	PeriodRef
	Type   PeriodType
	Amount int64
	// AuthTimes is the number of charges, as text because an unlimited mandate
	// may not have one.
	AuthTimes string
	Schedule  []time.Time // DateArray

	// Set for StartTenDollarCheck and StartChargeNow.
	AuthTime    time.Time
	TradeNo     string
	CardNo      string // first six and last four digits
	AuthCode    string
	RespondCode string
}

// PeriodCharge describes one scheduled charge.
type PeriodCharge struct {
	PeriodRef
	// OrderNo is "{MerchantOrderNo}_{n}" and identifies this charge.
	OrderNo string
	TradeNo string
	Amount  int64
	// AlreadyTimes counts charges so far, including failed ones.
	AlreadyTimes int64
	TotalTimes   string
	AuthDate     time.Time
	// NextAuthDate repeats this charge's date on the last one.
	NextAuthDate time.Time
	AuthCode     string
	RespondCode  string
}

// PeriodCardUpdate reports a replaced or blocked card.
type PeriodCardUpdate struct {
	PeriodRef
	// CardStatus is ACTIVE or CARD_NOT_ALLOWED. On anything but ACTIVE, ask
	// the payer for another card; NewebPay has stopped charging.
	CardStatus string
	NewExpiry  string // for example "2030-05"; empty when unchanged
	// AlterType is the state of the mandate, as NewebPay writes it.
	AlterType      string
	Amount         int64
	RemainingTimes string
	NextAuthDate   time.Time
	Schedule       []time.Time
}

// ClaimsCharged reports that the callback says a scheduled charge was
// authorised. It is a claim, not proof: see [Client.ParsePeriodCallback]. It is
// false for a sign-up, whose first charge is described by Created.
func (p *PeriodCallback) ClaimsCharged() bool {
	return p.Charge != nil && p.Status == statusSuccess &&
		(p.Charge.RespondCode == "00" || p.Charge.RespondCode == "0000")
}

// errPeriodCallback is the only error of ParsePeriodCallback. Telling a wrong
// padding from an unreadable payload would let an attacker who can send
// callbacks decrypt and forge them (a CBC padding oracle).
var errPeriodCallback = errors.New("period callback cannot be authenticated or read")

// ParsePeriodCallback decrypts a periodic payment notification.
//
// NewebPay encrypts it but does not sign it, and this encryption does not
// detect tampering. Before granting anything valuable, compare the amount with
// your own record and look the charge up at NewebPay. An unguessable token in
// each NotifyURL also keeps strangers from sending callbacks at all.
//
// Every failure is the same [ErrInvalidSignature]. Give all of them the same
// HTTP answer; the reason goes to [Config.Logf] only. Only JSON payloads are
// accepted, which is what [Client.PeriodForm] asks for: a mandate created
// elsewhere with RespondType String cannot be read.
//
// Answer with HTTP 200 once the result is stored.
func (c *Client) ParsePeriodCallback(form url.Values) (*PeriodCallback, error) {
	const op = "ParsePeriodCallback"
	callback, err := c.parsePeriodCallback(form)
	if err != nil {
		c.cfg.Logf("newebpay: op=%s refused: %v", op, err)
		return nil, &Error{Op: op, Kind: KindInvalidSignature, Err: errPeriodCallback}
	}
	return callback, nil
}

func (c *Client) parsePeriodCallback(form url.Values) (*PeriodCallback, error) {
	encrypted := form.Get("Period")
	if encrypted == "" {
		encrypted = form.Get("period")
	}
	plain, err := c.decrypt(encrypted)
	if err != nil {
		return nil, err
	}
	// A forged ciphertext starts with a block the attacker cannot choose. A
	// query string would absorb that garbage as one more parameter.
	if !utf8.ValidString(plain) {
		return nil, errors.New("payload is not UTF-8")
	}
	rec, err := decodeJSONRecord(plain)
	if err != nil {
		return nil, err
	}

	body := rec.body()
	r := &reader{fields: body}
	callback := &PeriodCallback{Status: rec.top.get("Status"), Message: rec.top.get("Message"), Raw: rec.raw()}
	success := callback.Status == statusSuccess
	switch {
	case body.has("cardStatus"):
		callback.CardUpdate = &PeriodCardUpdate{
			PeriodRef:      r.periodRef(),
			CardStatus:     r.need("cardStatus"),
			NewExpiry:      r.str("newExpiry"),
			AlterType:      r.str("AlterType"),
			Amount:         r.integer("AuthAmt"),
			RemainingTimes: r.str("remainingTimes"),
			NextAuthDate:   r.time("NextAuthDate"),
			Schedule:       r.dates("scheduleDates"),
		}
	case callback.Status == "":
		r.fail("Status", "is missing")
	case body.has("AlreadyTimes") || body.has("OrderNo"):
		callback.Charge = &PeriodCharge{
			PeriodRef:    r.periodRef(),
			OrderNo:      r.need("OrderNo"),
			TradeNo:      r.str("TradeNo"),
			Amount:       r.integer("AuthAmt"),
			AlreadyTimes: r.integer("AlreadyTimes"),
			TotalTimes:   r.str("TotalTimes"),
			AuthDate:     r.time("AuthDate"),
			NextAuthDate: r.time("NextAuthDate"),
			AuthCode:     r.str("AuthCode"),
			RespondCode:  r.str("RespondCode"),
		}
		if success {
			r.need("TradeNo")
			r.needInteger("AuthAmt")
		}
	case success:
		callback.Created = &PeriodCreated{
			PeriodRef:   r.periodRef(),
			Type:        PeriodType(r.str("PeriodType")),
			Amount:      r.needInteger("PeriodAmt"),
			AuthTimes:   r.str("AuthTimes"),
			Schedule:    r.dates("DateArray"),
			AuthTime:    r.time("AuthTime"),
			TradeNo:     r.str("TradeNo"),
			CardNo:      r.str("CardNo"),
			AuthCode:    r.str("AuthCode"),
			RespondCode: r.str("RespondCode"),
		}
	}
	if callback.Created != nil || callback.Charge != nil || callback.CardUpdate != nil {
		r.need("MerchantID")
	}
	if r.err != nil {
		return nil, r.err
	}
	if err := c.sameMerchant(r.str("MerchantID")); err != nil {
		return nil, err
	}
	return callback, nil
}
