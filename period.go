package newebpay

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// PeriodType is the billing cycle of a mandate (委託).
type PeriodType string

const (
	PeriodDays    PeriodType = "D" // every PeriodPoint days, 2 to 999
	PeriodWeekly  PeriodType = "W" // on weekday PeriodPoint, 1 Monday to 7 Sunday
	PeriodMonthly PeriodType = "M" // on day PeriodPoint, 01 to 31
	PeriodYearly  PeriodType = "Y" // on date PeriodPoint, MMDD
)

// PeriodStart says what happens when the payer signs up.
type PeriodStart int

const (
	// StartTenDollarCheck authorises TWD 10 to test the card and cancels it.
	StartTenDollarCheck PeriodStart = 1
	// StartChargeNow charges the first period at once.
	StartChargeNow PeriodStart = 2
	// StartNoCheck creates the mandate without testing the card.
	StartNoCheck PeriodStart = 3
)

// PeriodRequest creates a mandate that NewebPay charges on schedule (NPA-B05).
type PeriodRequest struct {
	MerchantOrderNo string // MerOrderNo
	// ProductDesc allows Chinese, letters, digits, spaces and underscores.
	ProductDesc string
	Amount      int64 // TWD per period
	Type        PeriodType
	// Point is when to charge within the cycle; its format follows Type.
	Point string
	Start PeriodStart
	// Times is the number of charges, 1 to 99. NewebPay lowers it to what the
	// card's expiry allows.
	Times int
	// Unlimited sends PeriodTimes NE and replaces Times. It needs the card
	// updater service (CAU).
	Unlimited bool
	// FirstDate (YYYY/MM/DD) is the first charge. It needs Type D and
	// StartNoCheck.
	FirstDate string

	PayerEmail  string
	EmailModify *bool // default true
	PaymentInfo *bool // ask for the payer's details; default true
	OrderInfo   *bool // ask for the recipient's details; default true
	Memo        string
	Language    Language

	// NotifyURL receives the sign-up result and the result of every charge.
	NotifyURL string
	ReturnURL string
	// BackURL is where a payer who cancels goes.
	BackURL string
}

// PeriodForm builds the signed form that opens the periodic payment page. It
// performs no I/O.
func (c *Client) PeriodForm(req PeriodRequest) (*Form, error) {
	const op = "PeriodForm"
	check := &checker{op: op}
	check.orderNo("MerchantOrderNo", req.MerchantOrderNo)
	check.required("ProductDesc", req.ProductDesc, 100)
	check.amount("Amount", req.Amount, maxPeriodAmount)
	check.cycle(req.Type, req.Point)
	check.between("Start", int(req.Start), 1, 3)
	if req.Unlimited {
		if req.Times != 0 {
			check.fail("Times", "must be empty with Unlimited")
		}
	} else {
		check.between("Times", req.Times, 1, 99)
	}
	check.layout("FirstDate", req.FirstDate, "2006/01/02", "2026/12/31")
	if req.FirstDate != "" && (req.Type != PeriodDays || req.Start != StartNoCheck) {
		check.fail("FirstDate", "needs Type D and StartNoCheck; NewebPay ignores it otherwise")
	}
	check.required("PayerEmail", req.PayerEmail, 50)
	check.length("Memo", req.Memo, 255)
	check.url("NotifyURL", req.NotifyURL, 100)
	check.url("ReturnURL", req.ReturnURL, 100)
	check.url("BackURL", req.BackURL, 100)
	if req.NotifyURL != "" && req.NotifyURL == req.ReturnURL {
		check.fail("ReturnURL", "must differ from NotifyURL, or one result arrives twice")
	}
	if check.err != nil {
		return nil, check.err
	}

	p := params{url.Values{}}
	p.text("RespondType", "JSON")
	p.text("TimeStamp", c.timestamp())
	p.text("Version", "1.5")
	language := string(req.Language)
	if req.Language == LanguageChinese {
		language = "zh-Tw" // this API spells it differently from MPG
	}
	p.text("LangType", language)
	p.text("MerOrderNo", req.MerchantOrderNo)
	p.text("ProdDesc", req.ProductDesc)
	p.text("PeriodAmt", amountText(req.Amount))
	p.text("PeriodType", string(req.Type))
	p.text("PeriodPoint", req.Point)
	p.number("PeriodStartType", int(req.Start))
	p.number("PeriodTimes", req.Times)
	if req.Unlimited {
		p.text("PeriodTimes", "NE")
	}
	p.text("PeriodFirstdate", req.FirstDate)
	p.text("PayerEmail", req.PayerEmail)
	p.optional("EmailModify", req.EmailModify, "1", "0")
	p.optional("PaymentInfo", req.PaymentInfo, "Y", "N")
	p.optional("OrderInfo", req.OrderInfo, "Y", "N")
	p.text("PeriodMemo", req.Memo)
	p.text("NotifyURL", req.NotifyURL)
	p.text("ReturnURL", req.ReturnURL)
	p.text("BackURL", req.BackURL)

	return &Form{
		Action: c.cfg.BaseURL + "/MPG/period",
		Fields: []FormField{
			{"MerchantID_", c.cfg.MerchantID},
			{"PostData_", c.encrypt(p.Encode())},
		},
	}, nil
}

func (c *checker) cycle(kind PeriodType, point string) {
	number, err := strconv.Atoi(point)
	ok := err == nil && point[0] != '+' && point[0] != '-'
	switch kind {
	case PeriodDays:
		// The manual allows 999; PER10013 in its error table says 364. The SDK
		// sends what the request table allows and lets NewebPay decide.
		if !ok || number < 2 || number > 999 {
			c.fail("Point", "must be 2 to 999 for type D")
		}
	case PeriodWeekly:
		if !ok || len(point) != 1 || number < 1 || number > 7 {
			c.fail("Point", "must be 1 to 7 for type W")
		}
	case PeriodMonthly:
		if !ok || len(point) != 2 || number < 1 || number > 31 {
			c.fail("Point", "must be 01 to 31 for type M")
		}
	case PeriodYearly:
		// Checked against a leap year: 0229 is allowed in one.
		if _, err := time.Parse("20060102", "2028"+point); err != nil {
			c.fail("Point", "must be MMDD for type Y")
		}
	default:
		c.fail("Type", "must be D, W, M or Y")
	}
}

// PeriodRef names one mandate. Both fields are required.
type PeriodRef struct {
	MerchantOrderNo string
	PeriodNo        string
}

func (ref PeriodRef) validate(c *checker) {
	c.orderNo("MerchantOrderNo", ref.MerchantOrderNo)
	c.required("PeriodNo", ref.PeriodNo, 20)
}

// PeriodAction changes the state of a mandate.
type PeriodAction string

const (
	PeriodSuspend PeriodAction = "suspend"
	// PeriodTerminate cannot be undone.
	PeriodTerminate PeriodAction = "terminate"
	// PeriodRestart resumes a suspended mandate. The number of charges stays
	// the same, so the last one moves later.
	PeriodRestart PeriodAction = "restart"
)

// AlterStatusResult is the accepted change.
type AlterStatusResult struct {
	PeriodRef
	Action PeriodAction
	// NextAuthDate is set when a mandate restarts.
	NextAuthDate time.Time
	Message      string
}

// AlterPeriodStatus suspends, restarts or terminates a mandate (NPA-B051).
// After [ErrUnknownOutcome], read the mandate with [Client.QueryPeriod].
func (c *Client) AlterPeriodStatus(ctx context.Context, ref PeriodRef, action PeriodAction) (*AlterStatusResult, error) {
	const op = "AlterPeriodStatus"
	check := &checker{op: op}
	ref.validate(check)
	if action != PeriodSuspend && action != PeriodTerminate && action != PeriodRestart {
		check.fail("action", "must be suspend, terminate or restart")
	}
	if check.err != nil {
		return nil, check.err
	}
	p := c.periodParams(ref, "1.0")
	p.text("AlterType", string(action))
	rec, status, err := c.periodCall(ctx, op, "/MPG/period/AlterStatus", p, write)
	if err != nil {
		return nil, err
	}
	r := &reader{fields: rec.body()}
	result := &AlterStatusResult{
		PeriodRef:    r.periodRef(),
		Action:       PeriodAction(r.need("AlterType")),
		NextAuthDate: r.time("NewNextTime"),
		Message:      rec.top.get("Message"),
	}
	if err := r.samePeriod(ref, result.PeriodRef); err != nil {
		return nil, unknown(op, status, err)
	}
	if result.Action != action {
		return nil, unknown(op, status, fmt.Errorf("mandate is now %q, not %q", result.Action, action))
	}
	return result, nil
}

// AlterPeriodRequest changes a mandate that is neither suspended nor
// terminated. Zero fields stay as they are.
type AlterPeriodRequest struct {
	PeriodRef
	Amount int64
	// Type and Point go together.
	Type  PeriodType
	Point string
	// Times is the new total. NewebPay lowers it to what the card allows.
	Times int
	// CardExpiry is YYMM, for example "2905". It needs Times.
	CardExpiry string
	NotifyURL  string
}

// AlterPeriodResult is the mandate after the change.
type AlterPeriodResult struct {
	PeriodRef
	NextAmount   int64
	NextAuthDate time.Time
	Times        int64
	Message      string
	// Raw holds every returned parameter. ExtDay is the card's expiry.
	Raw map[string]string
}

// AlterPeriod changes the amount, cycle, length, card expiry or NotifyURL of a
// mandate (NPA-B052).
func (c *Client) AlterPeriod(ctx context.Context, req AlterPeriodRequest) (*AlterPeriodResult, error) {
	const op = "AlterPeriod"
	check := &checker{op: op}
	req.PeriodRef.validate(check)
	if req.Amount == 0 && req.Type == "" && req.Point == "" && req.Times == 0 && req.CardExpiry == "" && req.NotifyURL == "" {
		check.fail("AlterPeriodRequest", "changes nothing")
	}
	if req.Amount != 0 {
		check.amount("Amount", req.Amount, maxPeriodAmount)
	}
	if req.Type != "" || req.Point != "" {
		check.cycle(req.Type, req.Point)
	}
	check.between("Times", req.Times, 0, 99)
	check.layout("CardExpiry", req.CardExpiry, "0601", "2905")
	if req.CardExpiry != "" && req.Times == 0 {
		check.fail("Times", "is required with CardExpiry")
	}
	check.url("NotifyURL", req.NotifyURL, 100)
	if check.err != nil {
		return nil, check.err
	}

	p := c.periodParams(req.PeriodRef, "1.2")
	if req.Amount != 0 {
		p.text("AlterAmt", amountText(req.Amount))
	}
	p.text("PeriodType", string(req.Type))
	p.text("PeriodPoint", req.Point)
	p.number("PeriodTimes", req.Times)
	p.text("Extday", req.CardExpiry)
	p.text("NotifyURL", req.NotifyURL)
	rec, status, err := c.periodCall(ctx, op, "/MPG/period/AlterAmt", p, write)
	if err != nil {
		return nil, err
	}
	r := &reader{fields: rec.body()}
	result := &AlterPeriodResult{
		PeriodRef:    r.periodRef(),
		NextAmount:   r.integer("NewNextAmt"),
		NextAuthDate: r.time("NewNextTime"),
		Times:        r.integer("PeriodTimes"),
		Message:      rec.top.get("Message"),
		Raw:          rec.raw(),
	}
	if err := r.samePeriod(req.PeriodRef, result.PeriodRef); err != nil {
		return nil, unknown(op, status, err)
	}
	return result, nil
}

// PeriodStatus is the state of a mandate.
type PeriodStatus string

const (
	PeriodUnverified PeriodStatus = "0" // sign-up not finished
	PeriodActive     PeriodStatus = "1"
	PeriodFailed     PeriodStatus = "2" // the first charge or the TWD 10 check failed
	PeriodTerminated PeriodStatus = "3"
	PeriodExpired    PeriodStatus = "4"
	PeriodSuspended  PeriodStatus = "5"
)

// Period is NewebPay's current view of one mandate.
type Period struct {
	PeriodRef
	Status PeriodStatus
	Amount int64
	Type   PeriodType
	Point  string
	// TotalTimes is a string because an unlimited mandate may not be a number.
	TotalTimes string
	// AlreadyTimes counts charges so far, including failed ones.
	AlreadyTimes int64
	CreateDate   time.Time
	NextAuthDate time.Time
	Raw          map[string]string
}

// QueryPeriod reads one mandate (NPA-B053). It does not list the individual
// charges. [Client.QueryTrade] with the OrderNo of a [PeriodCharge] should find
// one, but the manuals do not say so and it is untested.
func (c *Client) QueryPeriod(ctx context.Context, ref PeriodRef) (*Period, error) {
	const op = "QueryPeriod"
	check := &checker{op: op}
	ref.validate(check)
	if check.err != nil {
		return nil, check.err
	}
	rec, status, err := c.periodCall(ctx, op, "/MPG/period/query", c.periodParams(ref, "1.0"), read)
	if err != nil {
		return nil, err
	}
	if len(rec.result) == 0 {
		// Status would otherwise be read from the envelope.
		return nil, unknown(op, status, errors.New("answer carries no Result"))
	}
	r := &reader{fields: rec.result}
	period := &Period{
		PeriodRef:    r.periodRef(),
		Status:       PeriodStatus(r.need("Status")),
		Amount:       r.needInteger("PeriodAmt"),
		Type:         PeriodType(r.str("PeriodType")),
		Point:        r.str("PeriodPoint"),
		TotalTimes:   r.str("TotalTimes"),
		AlreadyTimes: r.integer("AlreadyTimes"),
		CreateDate:   r.time("CreateDate"),
		NextAuthDate: r.time("NextAuthDate"),
		Raw:          rec.raw(),
	}
	if err := r.samePeriod(ref, period.PeriodRef); err != nil {
		return nil, unknown(op, status, err)
	}
	return period, nil
}

func (c *Client) periodParams(ref PeriodRef, version string) params {
	return params{url.Values{
		"RespondType": {"JSON"},
		"Version":     {version},
		"TimeStamp":   {c.timestamp()},
		"MerOrderNo":  {ref.MerchantOrderNo},
		"PeriodNo":    {ref.PeriodNo},
	}}
}

// periodCall sends one mandate request and opens the encrypted answer. The API
// reports some refusals in plain text, as a query string whatever RespondType
// asked for (observed 2026-12-28); a plain success is not trusted.
func (c *Client) periodCall(ctx context.Context, op, path string, p params, mode access) (record, int, error) {
	resp, err := c.post(ctx, op, path, c.encryptedForm(p.Values), mode)
	if err != nil {
		return record{}, 0, err
	}
	encrypted := resp.top.get("Period")
	if encrypted == "" {
		if err := resp.check(op, statusSuccess); err != nil {
			return record{}, resp.http, err
		}
		return record{}, resp.http, unknown(op, resp.http, errors.New("success is not encrypted"))
	}
	plain, err := c.decrypt(encrypted)
	if err != nil {
		return record{}, resp.http, unknown(op, resp.http, err)
	}
	rec, err := decodeRecord(plain)
	if err != nil {
		return record{}, resp.http, unknown(op, resp.http, err)
	}
	if err := (response{record: rec, http: resp.http}).check(op, statusSuccess); err != nil {
		return record{}, resp.http, err
	}
	return rec, resp.http, nil
}

// periodRef reads the order number under either of its two names.
func (r *reader) periodRef() PeriodRef {
	orderNo := r.str("MerchantOrderNo")
	if orderNo == "" {
		orderNo = r.need("MerOrderNo")
	}
	return PeriodRef{MerchantOrderNo: orderNo, PeriodNo: r.need("PeriodNo")}
}

func (r *reader) samePeriod(want, got PeriodRef) error {
	if r.err != nil {
		return r.err
	}
	if want != got {
		return fmt.Errorf("answer is about mandate %q, order %q", got.PeriodNo, got.MerchantOrderNo)
	}
	return nil
}
