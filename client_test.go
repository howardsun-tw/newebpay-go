package newebpay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/howardsun-tw/newebpay-go"
	"github.com/howardsun-tw/newebpay-go/newebpaytest"
)

var now = time.Unix(1_798_000_000, 0)

func setup(t *testing.T, change ...func(*newebpay.Config)) (*newebpay.Client, *newebpaytest.Server) {
	t.Helper()
	server := newebpaytest.New()
	t.Cleanup(server.Close)
	cfg := newebpay.Config{
		BaseURL: server.URL, MerchantID: newebpaytest.MerchantID,
		HashKey: newebpaytest.HashKey, HashIV: newebpaytest.HashIV,
		Now: func() time.Time { return now },
	}
	for _, f := range change {
		f(&cfg)
	}
	client, err := newebpay.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}

func must[T any](t *testing.T) func(T, error) T {
	t.Helper()
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func openForm(t *testing.T, form *newebpay.Form, field string) url.Values {
	t.Helper()
	for _, f := range form.Fields {
		if f.Name == field {
			plain, err := newebpaytest.Decrypt(f.Value)
			if err != nil {
				t.Fatal(err)
			}
			values, err := url.ParseQuery(plain)
			if err != nil {
				t.Fatal(err)
			}
			return values
		}
	}
	t.Fatalf("form has no %s", field)
	return nil
}

func expect(t *testing.T, got url.Values, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got.Get(name) != value {
			t.Errorf("%s = %q, want %q", name, got.Get(name), value)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected %s = %q", name, got.Get(name))
		}
	}
}

func validMPG() newebpay.MPGRequest {
	return newebpay.MPGRequest{
		MerchantOrderNo: "order_1", Amount: 1331, ItemDesc: "圍巾",
		NotifyURL: "https://shop.example/notify", ReturnURL: "https://shop.example/return",
	}
}

func TestMPGForm(t *testing.T) {
	client, _ := setup(t)
	req := validMPG()
	req.EmailModify = newebpay.Bool(false)
	req.TradeLimit = 5 * time.Minute
	req.Methods = newebpay.PaymentMethods{Credit: true, GooglePay: true, ATM: true, Installments: []int{3, 6}, AFTEE: 2, AFTEEInstallments: []int{1}}
	req.Items = []newebpay.OrderItem{
		{Name: "圍巾", Amount: 1390, Type: 1, No: "1"},
		{Name: "運費", Amount: 80, Type: 1, No: "2"},
		{Name: "折扣", Amount: -139, Type: 4, No: "3"},
	}
	req.AFTEEExpireTime = time.Date(2026, 12, 28, 16, 30, 0, 0, time.UTC)
	form := must[*newebpay.Form](t)(client.MPGForm(req))

	if !strings.HasSuffix(form.Action, "/MPG/mpg_gateway") {
		t.Errorf("action = %s", form.Action)
	}
	expect(t, openForm(t, form, "TradeInfo"), map[string]string{
		"MerchantID": newebpaytest.MerchantID, "RespondType": "JSON", "TimeStamp": "1798000000", "Version": "2.3",
		"MerchantOrderNo": "order_1", "Amt": "1331", "ItemDesc": "圍巾",
		"NotifyURL": "https://shop.example/notify", "ReturnURL": "https://shop.example/return",
		"EmailModify": "0", "TradeLimit": "300",
		"CREDIT": "1", "ANDROIDPAY": "1", "VACC": "1", "InstFlag": "3,6", "AFTEE": "2", "AFTEE_Inst": "1",
		"AFTEE_ExpireTime": "2026-12-29 00:30:00",
		"OrderDetail": `[{"ItemName":"圍巾","ItemAmt":1390,"ItemType":1,"ItemOrderNo":"1"},` +
			`{"ItemName":"運費","ItemAmt":80,"ItemType":1,"ItemOrderNo":"2"},{"ItemName":"折扣","ItemAmt":-139,"ItemType":4,"ItemOrderNo":"3"}]`,
	})
}

func TestMPGFormRejectsBadInput(t *testing.T) {
	client, _ := setup(t)
	for field, change := range map[string]func(*newebpay.MPGRequest){
		"MerchantOrderNo":           func(r *newebpay.MPGRequest) { r.MerchantOrderNo = "order-1" },
		"Amount":                    func(r *newebpay.MPGRequest) { r.Amount = 0 },
		"ItemDesc":                  func(r *newebpay.MPGRequest) { r.ItemDesc = strings.Repeat("字", 51) },
		"NotifyURL":                 func(r *newebpay.MPGRequest) { r.NotifyURL = "https://shop.example:8443/n" },
		"ReturnURL":                 func(r *newebpay.MPGRequest) { r.ReturnURL = r.NotifyURL },
		"TradeLimit":                func(r *newebpay.MPGRequest) { r.TradeLimit = 30 * time.Second },
		"ExpireDate":                func(r *newebpay.MPGRequest) { r.ExpireDate = "2026-12-31" },
		"TokenTerm":                 func(r *newebpay.MPGRequest) { r.TokenTerm = "會員" },
		"SourceType":                func(r *newebpay.MPGRequest) { r.SourceType = 1 },
		"TravelCard":                func(r *newebpay.MPGRequest) { r.TravelCard = &newebpay.NationalTravelCard{Locate: "001"} },
		"Methods.Installments":      func(r *newebpay.MPGRequest) { r.Methods.Installments = []int{1, 3} },
		"Methods.AFTEEInstallments": func(r *newebpay.MPGRequest) { r.Methods.AFTEEInstallments = []int{3} },
		"Items":                     func(r *newebpay.MPGRequest) { r.Methods.OPPAY = 1 },
		"Items.No": func(r *newebpay.MPGRequest) {
			r.Items = []newebpay.OrderItem{{Name: "a", Amount: 1330, Type: 1, No: "1"}, {Name: "b", Amount: 1, Type: 1, No: "1"}}
		},
	} {
		t.Run(field, func(t *testing.T) {
			req := validMPG()
			change(&req)
			_, err := client.MPGForm(req)
			var e *newebpay.Error
			if !errors.As(err, &e) || !errors.Is(err, newebpay.ErrInvalidInput) || e.Field != field {
				t.Errorf("err = %v", err)
			}
		})
	}
	req := validMPG()
	req.Items = []newebpay.OrderItem{{Name: "a", Amount: 1330, Type: 1, No: "1"}}
	if _, err := client.MPGForm(req); !errors.Is(err, newebpay.ErrInvalidInput) {
		t.Errorf("items that do not add up: %v", err)
	}
}

func TestFormEncodings(t *testing.T) {
	var out bytes.Buffer
	// The JSON shape is what a frontend submits.
	if got, err := json.Marshal(newebpay.Form{Action: "x", Fields: []newebpay.FormField{{Name: "a", Value: "b"}}}); err != nil || string(got) != `{"action":"x","fields":[{"name":"a","value":"b"}]}` {
		t.Errorf("%s, %v", got, err)
	}
	form := newebpay.Form{Action: "https://core.newebpay.com/x", Fields: []newebpay.FormField{{Name: "a", Value: `"><script>`}}}
	if err := form.WriteHTML(&out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"><script>`) || !strings.Contains(out.String(), `action="https://core.newebpay.com/x"`) {
		t.Error(out.String())
	}
}

func TestConfig(t *testing.T) {
	good := newebpay.Config{Environment: newebpay.Production, MerchantID: "MS1", HashKey: newebpaytest.HashKey, HashIV: newebpaytest.HashIV}
	if c, err := newebpay.New(good); err != nil || c.BaseURL() != "https://core.newebpay.com" {
		t.Fatalf("%v", err)
	}
	sandbox := good
	sandbox.Environment = newebpay.Testing
	if c, err := newebpay.New(sandbox); err != nil || c.BaseURL() != "https://ccore.newebpay.com" || c.MerchantID() != "MS1" {
		t.Fatalf("%v", err)
	}
	for field, change := range map[string]func(*newebpay.Config){
		"Timeout":     func(c *newebpay.Config) { c.Timeout = -1 },
		"UserAgent":   func(c *newebpay.Config) { c.UserAgent = "a\nb" },
		"Environment": func(c *newebpay.Config) { c.Environment = "" },
		"MerchantID":  func(c *newebpay.Config) { c.MerchantID = "" },
		"HashKey":     func(c *newebpay.Config) { c.HashKey = c.HashKey[1:] },
		"HashIV":      func(c *newebpay.Config) { c.HashIV += "0" },
		"BaseURL":     func(c *newebpay.Config) { c.BaseURL = "core.newebpay.com" },
	} {
		cfg := good
		change(&cfg)
		_, err := newebpay.New(cfg)
		var e *newebpay.Error
		if !errors.As(err, &e) || e.Field != field {
			t.Errorf("%s: %v", field, err)
		}
		if err != nil && strings.Contains(err.Error(), "hash-key") {
			t.Errorf("%s: error leaks the key", field)
		}
	}
}

func TestQueryTrade(t *testing.T) {
	client, server := setup(t)
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, PaymentType: "CREDIT", TradeStatus: "1", CloseStatus: "1"})
	trade := must[*newebpay.Trade](t)(client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 100}))
	if !trade.Paid() || trade.Amount != 100 || trade.BackBalance != 100 || trade.CaptureState() != newebpay.SettlementQueued ||
		trade.RefundState() != newebpay.SettlementNone || !trade.FundTime.IsZero() || trade.PayTime.IsZero() {
		t.Errorf("trade = %+v", trade)
	}
	if server.Requests()[0].Form.Has("Gateway") {
		t.Error("Gateway sent for an ordinary store")
	}
	_, err := client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "none", Amount: 100})
	if !newebpay.IsNotFound(err) {
		t.Errorf("missing order: %v", err)
	}
}

func TestQueryTradeRejectsForgedAndForeignAnswers(t *testing.T) {
	client, server := setup(t)
	server.Queue(newebpaytest.PathQuery, newebpaytest.Response{Body: `{"Status":"SUCCESS","Result":{"MerchantID":"MS000000001","Amt":100,"TradeNo":"T1","MerchantOrderNo":"o1","TradeStatus":"1","CheckCode":"00"}}`})
	ask := newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 100}
	if _, err := client.QueryTrade(context.Background(), ask); !errors.Is(err, newebpay.ErrInvalidSignature) {
		t.Errorf("forged: %v", err)
	}
	server.Queue(newebpaytest.PathQuery, newebpaytest.Response{Body: `{"Status":"SUCCESS","Result":{"MerchantID":"MS000000001","Amt":"1e2","TradeNo":"T1","MerchantOrderNo":"o1","TradeStatus":"1"}}`})
	if _, err := client.QueryTrade(context.Background(), ask); !newebpay.IsUnknownOutcome(err) {
		t.Errorf("unreadable amount: %v", err)
	}
}

func TestSettlementCodesDependOnPaymentType(t *testing.T) {
	card := newebpay.Trade{PaymentType: newebpay.PaymentCredit, CloseStatus: "2"}
	bnpl := newebpay.Trade{PaymentType: newebpay.PaymentAFTEE, CloseStatus: "2"}
	if card.CaptureState() != newebpay.SettlementProcessing || bnpl.CaptureState() != newebpay.SettlementCompleted {
		t.Errorf("card %s, BNPL %s", card.CaptureState(), bnpl.CaptureState())
	}
}

func TestCardLifecycle(t *testing.T) {
	client, server := setup(t)
	ctx := context.Background()
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, PaymentType: "CREDIT", TradeStatus: "1"})
	byOrder := newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 100}
	partial := newebpay.CardRequest{TradeNo: "T1", Amount: 30}
	result := must[*newebpay.CardResult](t)

	result(client.Capture(ctx, byOrder))
	if _, err := client.Capture(ctx, byOrder); !errors.Is(err, newebpay.ErrTransactionState) {
		t.Errorf("second capture: %v", err)
	}
	result(client.CancelCapture(ctx, byOrder))
	result(client.Refund(ctx, partial))
	if trade, _ := server.Trade("o1"); trade.BackBalance != 70 || trade.CloseStatus != "0" {
		t.Errorf("trade = %+v", trade)
	}
	result(client.CancelRefund(ctx, partial))
	cancelled := result(client.CancelAuthorization(ctx, byOrder))
	if trade, _ := server.Trade("o1"); trade.TradeStatus != "3" || cancelled.Queued || cancelled.TradeNo != "T1" {
		t.Errorf("trade = %+v, result = %+v", trade, cancelled)
	}

	// IndexType, CloseType, Cancel of each request, as NDNF 4.5.1 numbers them.
	want := []string{"1/1/", "1/1/", "1/1/1", "2/2/", "2/2/1", "1//"}
	for i, r := range server.Requests() {
		if got := r.Params["IndexType"] + "/" + r.Params["CloseType"] + "/" + r.Params["Cancel"]; got != want[i] {
			t.Errorf("request %d = %q, want %q", i, got, want[i])
		}
	}
}

func TestCancelAuthorizationQueuedByBank(t *testing.T) {
	client, server := setup(t)
	server.Reject(newebpaytest.PathCancel, "TRA20001", "批次處理中")
	got, err := client.CancelAuthorization(context.Background(), newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 100})
	if err != nil || !got.Queued {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestWalletAndBNPL(t *testing.T) {
	client, server := setup(t)
	ctx := context.Background()
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "w1", TradeNo: "W1", Amount: 100, PaymentType: "LINEPAY", TradeStatus: "1"})
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "b1", TradeNo: "B1", Amount: 200, PaymentType: "AFTEE", TradeStatus: "1"})
	result := must[*newebpay.WalletResult](t)

	got := result(client.RefundWallet(ctx, newebpay.WalletRefundRequest{MerchantOrderNo: "w1", Amount: 40, PaymentType: newebpay.PaymentLinePay}))
	if got.Amount != 40 || got.TradeNo != "W1" || got.Time.IsZero() {
		t.Errorf("wallet = %+v", got)
	}
	result(client.CaptureBNPL(ctx, newebpay.BNPLCaptureRequest{MerchantOrderNo: "b1", Amount: 200, PaymentType: newebpay.PaymentAFTEE}))
	if got := result(client.RefundBNPL(ctx, newebpay.BNPLRefundRequest{MerchantOrderNo: "b1", Amount: 50, PaymentType: newebpay.PaymentAFTEE, Reason: "一般退貨"})); got.RefundType != "refund" {
		t.Errorf("BNPL = %+v", got)
	}
	requests := server.Requests()
	if p := requests[0].Params; p["Amount"] != "40" || p["Amt"] != "" || requests[0].Form.Get("Version_") != "1.0" {
		t.Errorf("wallet request = %+v", requests[0])
	}
	if p := requests[2].Params; p["Amt"] != "50" || p["Amount"] != "" || p["Reason"] != "一般退貨" || p["TimeStamp"] != "1798000000" || requests[2].Form.Get("Version_") != "1.1" {
		t.Errorf("BNPL request = %+v", requests[2])
	}
	if _, err := client.RefundWallet(ctx, newebpay.WalletRefundRequest{MerchantOrderNo: "w1", Amount: 1, PaymentType: newebpay.PaymentAFTEE}); !errors.Is(err, newebpay.ErrInvalidInput) {
		t.Errorf("wrong API for BNPL: %v", err)
	}
}

func TestPeriodForm(t *testing.T) {
	client, _ := setup(t)
	req := newebpay.PeriodRequest{
		MerchantOrderNo: "sub_1", ProductDesc: "月費", Amount: 990, Type: newebpay.PeriodMonthly, Point: "05",
		Start: newebpay.StartChargeNow, Times: 12, PayerEmail: "a@example.com", OrderInfo: newebpay.Bool(false),
		Language: newebpay.LanguageChinese, NotifyURL: "https://shop.example/period",
	}
	form := must[*newebpay.Form](t)(client.PeriodForm(req))
	expect(t, openForm(t, form, "PostData_"), map[string]string{
		"RespondType": "JSON", "TimeStamp": "1798000000", "Version": "1.5", "LangType": "zh-Tw", "MerOrderNo": "sub_1",
		"ProdDesc": "月費", "PeriodAmt": "990", "PeriodType": "M", "PeriodPoint": "05", "PeriodStartType": "2",
		"PeriodTimes": "12", "PayerEmail": "a@example.com", "OrderInfo": "N", "NotifyURL": "https://shop.example/period",
	})
	if got := formValue(form, "MerchantID_"); got != newebpaytest.MerchantID || !strings.HasSuffix(form.Action, "/MPG/period") {
		t.Errorf("MerchantID_ = %q, action = %s", got, form.Action)
	}
	unlimited := req
	unlimited.Times, unlimited.Unlimited = 0, true
	if got := openForm(t, must[*newebpay.Form](t)(client.PeriodForm(unlimited)), "PostData_").Get("PeriodTimes"); got != "NE" {
		t.Errorf("PeriodTimes = %q", got)
	}

	for _, tc := range []struct {
		kind  newebpay.PeriodType
		point string
		ok    bool
	}{
		{"D", "2", true}, {"D", "999", true}, {"D", "1", false}, {"D", "", false},
		{"W", "7", true}, {"W", "0", false}, {"W", "07", false},
		{"M", "31", true}, {"M", "5", false}, {"M", "32", false}, {"M", "+5", false},
		{"Y", "0229", true}, {"Y", "0230", false}, {"Y", "315", false}, {"X", "1", false},
	} {
		r := req
		r.Type, r.Point = tc.kind, tc.point
		if _, err := client.PeriodForm(r); (err == nil) != tc.ok {
			t.Errorf("%s %q: %v", tc.kind, tc.point, err)
		}
	}
	first := req
	first.FirstDate = "2027/01/01"
	if _, err := client.PeriodForm(first); !errors.Is(err, newebpay.ErrInvalidInput) {
		t.Errorf("FirstDate with type M: %v", err)
	}
}

func TestPeriodLifecycle(t *testing.T) {
	client, server := setup(t)
	ctx := context.Background()
	ref := newebpay.PeriodRef{MerchantOrderNo: "sub_1", PeriodNo: "P1"}
	server.PutPeriod(newebpaytest.Period{MerchantOrderNo: "sub_1", PeriodNo: "P1", Amount: 990, Type: "M", Point: "05", Times: 12, AlreadyTimes: 2, Status: "1"})

	altered := must[*newebpay.AlterPeriodResult](t)(client.AlterPeriod(ctx, newebpay.AlterPeriodRequest{PeriodRef: ref, Amount: 1200}))
	if altered.NextAmount != 1200 || altered.Times != "12" || altered.NextAuthDate.IsZero() {
		t.Errorf("altered = %+v", altered)
	}
	must[*newebpay.AlterStatusResult](t)(client.AlterPeriodStatus(ctx, ref, newebpay.PeriodSuspend))
	period := must[*newebpay.Period](t)(client.QueryPeriod(ctx, ref))
	if period.Status != newebpay.PeriodSuspended || period.Amount != 1200 || period.AlreadyTimes != 2 || period.Type != newebpay.PeriodMonthly {
		t.Errorf("period = %+v", period)
	}
	must[*newebpay.AlterStatusResult](t)(client.AlterPeriodStatus(ctx, ref, newebpay.PeriodTerminate))
	if _, err := client.AlterPeriodStatus(ctx, ref, newebpay.PeriodRestart); !errors.Is(err, newebpay.ErrTransactionState) {
		t.Errorf("restart after terminate: %v", err)
	}
	if _, err := client.QueryPeriod(ctx, newebpay.PeriodRef{MerchantOrderNo: "sub_1", PeriodNo: "P2"}); !newebpay.IsNotFound(err) {
		t.Errorf("missing mandate: %v", err)
	}
	for name, req := range map[string]newebpay.AlterPeriodRequest{
		"nothing":            {PeriodRef: ref},
		"type without point": {PeriodRef: ref, Type: newebpay.PeriodWeekly},
		"expiry alone":       {PeriodRef: ref, CardExpiry: "2905"},
		"expiry as MMYY":     {PeriodRef: ref, CardExpiry: "0530", Times: 3},
	} {
		if _, err := client.AlterPeriod(ctx, req); !errors.Is(err, newebpay.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Every write must say "unknown" when it cannot prove what happened, and must
// be sent once.
func TestWritesNeverGuess(t *testing.T) {
	ctx := context.Background()
	card := newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 100}
	ref := newebpay.PeriodRef{MerchantOrderNo: "sub_1", PeriodNo: "P1"}
	writes := map[string]struct {
		path string
		call func(*newebpay.Client) error
	}{
		"Refund":              {newebpaytest.PathClose, func(c *newebpay.Client) error { _, err := c.Refund(ctx, card); return err }},
		"CancelAuthorization": {newebpaytest.PathCancel, func(c *newebpay.Client) error { _, err := c.CancelAuthorization(ctx, card); return err }},
		"RefundWallet": {newebpaytest.PathWalletRefund, func(c *newebpay.Client) error {
			_, err := c.RefundWallet(ctx, newebpay.WalletRefundRequest{MerchantOrderNo: "o1", Amount: 100, PaymentType: newebpay.PaymentLinePay})
			return err
		}},
		"RefundBNPL": {newebpaytest.PathBNPLRefund, func(c *newebpay.Client) error {
			_, err := c.RefundBNPL(ctx, newebpay.BNPLRefundRequest{MerchantOrderNo: "o1", Amount: 100, PaymentType: newebpay.PaymentAFTEE, Reason: "x"})
			return err
		}},
		"AlterPeriod": {newebpaytest.PathAlterAmount, func(c *newebpay.Client) error {
			_, err := c.AlterPeriod(ctx, newebpay.AlterPeriodRequest{PeriodRef: ref, Amount: 1})
			return err
		}},
		"AlterPeriodStatus": {newebpaytest.PathAlterStatus, func(c *newebpay.Client) error {
			_, err := c.AlterPeriodStatus(ctx, ref, newebpay.PeriodSuspend)
			return err
		}},
	}
	answers := map[string]newebpaytest.Response{
		"HTTP 500":        {StatusCode: 500},
		"edge 403":        {StatusCode: 403, Body: "<HTML>Access Denied</HTML>"},
		"redirect":        {StatusCode: 307, Header: http.Header{"Location": {"/elsewhere"}}},
		"HTTP 429":        {StatusCode: 429, Header: http.Header{"Retry-After": {"7"}}},
		"HTML":            {Body: "<html>"},
		"empty":           {Body: ""},
		"unknown code":    {Body: `{"Status":"ZZZ99999","Message":"?"}`},
		"bare success":    {Body: `{"Status":"SUCCESS","Message":"ok"}`},
		"bare 1000":       {Body: `{"Status":"1000","Message":"ok"}`},
		"unreadable data": {Body: `{"Status":"SUCCESS","EncryptData":"00","HashData":"00","Period":"00"}`},
		"too large":       {Body: strings.Repeat("x", 1<<20+1)},
	}
	for name, w := range writes {
		for answer, response := range answers {
			t.Run(name+"/"+answer, func(t *testing.T) {
				client, server := setup(t)
				server.Queue(w.path, response)
				err := w.call(client)
				if !newebpay.IsUnknownOutcome(err) {
					t.Errorf("err = %v", err)
				}
				if answer == "HTTP 429" && (!newebpay.IsRateLimited(err) || newebpay.RetryAfter(err) != 7*time.Second) {
					t.Errorf("429 = %v", err)
				}
				if n := len(server.Requests()); n != 1 {
					t.Errorf("sent %d requests", n)
				}
			})
		}
	}
}

func TestTimeoutAfterApplyIsUnknownAndQueryResolvesIt(t *testing.T) {
	client, server := setup(t, func(c *newebpay.Config) { c.Timeout = 100 * time.Millisecond })
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, PaymentType: "CREDIT", TradeStatus: "1", CloseStatus: "3"})
	server.Queue(newebpaytest.PathClose, newebpaytest.Response{Apply: true, Hang: true})
	_, err := client.Refund(context.Background(), newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 40})
	if !newebpay.IsUnknownOutcome(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	patient, _ := newebpay.New(newebpay.Config{BaseURL: server.URL, MerchantID: newebpaytest.MerchantID, HashKey: newebpaytest.HashKey, HashIV: newebpaytest.HashIV})
	trade := must[*newebpay.Trade](t)(patient.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 100}))
	if trade.BackBalance != 60 {
		t.Errorf("BackBalance = %d", trade.BackBalance)
	}
}

func TestProviderCodes(t *testing.T) {
	client, server := setup(t)
	for code, want := range map[string]error{
		"TRA10021": newebpay.ErrNotFound, "TRA10071": newebpay.ErrRateLimited, "TRA10001": newebpay.ErrUnauthorized,
		"TRA10015": newebpay.ErrUnknownOutcome, "MEM40013": newebpay.ErrInvalidRequest,
	} {
		server.Reject(newebpaytest.PathQuery, code, "原文")
		_, err := client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 1})
		var e *newebpay.Error
		if !errors.Is(err, want) || !errors.As(err, &e) || e.Code != code || e.Message != "原文" {
			t.Errorf("%s: %v", code, err)
		}
		if code == "TRA10071" && newebpay.RetryAfter(err) != 4*time.Hour {
			t.Errorf("RetryAfter = %s", newebpay.RetryAfter(err))
		}
	}
}

func TestLogCarriesNoSecrets(t *testing.T) {
	var log strings.Builder
	client, server := setup(t, func(c *newebpay.Config) {
		c.Logf = func(format string, args ...any) { fmt.Fprintf(&log, format+"\n", args...) }
	})
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "order_secret", TradeNo: "T1", Amount: 100, TradeStatus: "1"})
	must[*newebpay.Trade](t)(client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "order_secret", Amount: 100}))
	if !strings.Contains(log.String(), "op=QueryTrade") || strings.Contains(log.String(), "order_secret") || strings.Contains(log.String(), newebpaytest.HashKey) {
		t.Error(log.String())
	}
}

func paid(extra map[string]any) map[string]any {
	result := map[string]any{"MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "o1", "TradeNo": "T1", "Amt": 100, "PaymentType": "CREDIT", "PayTime": "2026-12-28 10:00:00"}
	for name, value := range extra {
		if value == nil {
			delete(result, name)
			continue
		}
		result[name] = value
	}
	return result
}

// SUCCESS covers results that must not ship goods.
func TestTradeCallbackOutcomes(t *testing.T) {
	client, _ := setup(t)
	for name, tc := range map[string]struct {
		status       string
		result       map[string]any
		paid, issued bool
	}{
		"card":              {"SUCCESS", paid(nil), true, false},
		"time without gap":  {"SUCCESS", paid(map[string]any{"PayTime": "2026-12-2810:00:00"}), true, false},
		"declined":          {"MPG03009", paid(map[string]any{"PayTime": "2026-12-28 10:00:00"}), false, false},
		"declined, no data": {"MPG03009", map[string]any{}, false, false},
		"ATM account":       {"SUCCESS", paid(map[string]any{"PayTime": nil, "PaymentType": "VACC", "ExpireDate": "2027-01-03", "ExpireTime": "235959", "CodeNo": "123"}), false, true},
		"ATM paid":          {"SUCCESS", paid(map[string]any{"PaymentType": "VACC", "PayBankCode": "031"}), true, false},
		"store pickup":      {"SUCCESS", paid(map[string]any{"PaymentType": "CVSCOM", "PayTime": ""}), false, false},
		"BNPL in review":    {"SUCCESS", paid(map[string]any{"PaymentType": "AFTEE", "TradeStatus": 0}), false, false},
		"BNPL paid":         {"SUCCESS", paid(map[string]any{"PaymentType": "AFTEE", "TradeStatus": 1}), true, false},
		"BNPL, no status":   {"SUCCESS", paid(map[string]any{"PaymentType": "OPPAY"}), false, false},
	} {
		got, err := client.ParseTradeCallback(newebpaytest.TradeCallback(tc.status, "訊息", tc.result))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Paid() != tc.paid || got.CodeIssued() != tc.issued {
			t.Errorf("%s: paid %v, issued %v", name, got.Paid(), got.CodeIssued())
		}
		if name == "ATM account" && got.ExpireDate.Format(time.RFC3339) != "2027-01-03T23:59:59+08:00" {
			t.Errorf("ExpireDate = %v", got.ExpireDate)
		}
	}
}

func TestTradeCallbackRejects(t *testing.T) {
	client, _ := setup(t)
	good := newebpaytest.TradeCallback("SUCCESS", "", paid(nil))
	tampered := url.Values{"TradeInfo": {strings.Replace(good.Get("TradeInfo"), good.Get("TradeInfo")[:2], "00", 1)}, "TradeSha": good["TradeSha"]}
	unsigned := url.Values{"Status": {"SUCCESS"}, "TradeInfo": good["TradeInfo"]}
	gcm := newebpaytest.TradeCallback("SUCCESS", "", paid(nil))
	gcm.Set("EncryptType", "1")
	for name, tc := range map[string]struct {
		form url.Values
		want error
	}{
		"tampered":      {tampered, newebpay.ErrInvalidSignature},
		"unsigned":      {unsigned, newebpay.ErrInvalidSignature},
		"empty":         {url.Values{}, newebpay.ErrInvalidSignature},
		"other store":   {newebpaytest.TradeCallback("SUCCESS", "", paid(map[string]any{"MerchantID": "MS2"})), newebpay.ErrInvalidSignature},
		"no amount":     {newebpaytest.TradeCallback("SUCCESS", "", paid(map[string]any{"Amt": nil})), newebpay.ErrMalformed},
		"dash amount":   {newebpaytest.TradeCallback("SUCCESS", "", paid(map[string]any{"Amt": "-"})), newebpay.ErrMalformed},
		"broken amount": {newebpaytest.TradeCallback("SUCCESS", "", paid(map[string]any{"Amt": "1,000"})), newebpay.ErrMalformed},
		"GCM":           {gcm, newebpay.ErrMalformed},
	} {
		if got, err := client.ParseTradeCallback(tc.form); !errors.Is(err, tc.want) || got != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPeriodCallbacks(t *testing.T) {
	client, _ := setup(t)
	charge := func(code string) map[string]any {
		return map[string]any{
			"RespondCode": code, "MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "sub_1", "OrderNo": "sub_1_2", "TradeNo": "T2",
			"AuthDate": "2026-12-05 07:18:17", "TotalTimes": 12, "AlreadyTimes": 2, "AuthAmt": 990, "NextAuthDate": "2027-01-05", "PeriodNo": "P1",
		}
	}
	parse := func(form url.Values) *newebpay.PeriodCallback {
		t.Helper()
		return must[*newebpay.PeriodCallback](t)(client.ParsePeriodCallback(form))
	}
	ok := parse(newebpaytest.PeriodCallback("SUCCESS", "授權成功", charge("00")))
	if !ok.ClaimsCharged() || ok.Charge.OrderNo != "sub_1_2" || ok.Charge.Amount != 990 || ok.Charge.AlreadyTimes != 2 {
		t.Errorf("charge = %+v", ok.Charge)
	}
	if parse(newebpaytest.PeriodCallback("SUCCESS", "", charge("51"))).ClaimsCharged() {
		t.Error("bank code 51 counted as charged")
	}
	if !parse(newebpaytest.PeriodCallback("SUCCESS", "", charge("0000"))).ClaimsCharged() {
		t.Error("bank code 0000 not counted as charged")
	}
	if failed := parse(newebpaytest.PeriodCallback("PER10034", "授權失敗", charge(""))); failed.ClaimsCharged() || failed.Charge == nil {
		t.Errorf("failed charge = %+v", failed)
	}
	if signUp := parse(newebpaytest.PeriodCallback("PER10034", "授權失敗", nil)); signUp.Created != nil || signUp.Status != "PER10034" {
		t.Errorf("failed sign-up = %+v", signUp)
	}

	card := newebpaytest.Encrypt(`{"Message":"停卡","Result":{"MerchantID":"MS000000001","MerchantOrderNo":"sub_1","PeriodNo":"P1","remainingTimes":"3","AuthAmt":990,"scheduleDates":"2027-01-05,2027-02-05","cardStatus":"CARD_NOT_ALLOWED"}}`)
	if update := parse(url.Values{"period": {card}}).CardUpdate; update == nil || update.CardStatus != "CARD_NOT_ALLOWED" || len(update.Schedule) != 2 {
		t.Errorf("card update = %+v", update)
	}
}

func TestReadCallbackAcceptsBothContentTypes(t *testing.T) {
	client, _ := setup(t)
	form := newebpaytest.TradeCallback("SUCCESS", "", paid(nil))
	encoded := httptest.NewRequest(http.MethodPost, "/n", strings.NewReader(form.Encode()))
	encoded.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name := range form {
		_ = writer.WriteField(name, form.Get(name))
	}
	_ = writer.Close()
	parts := httptest.NewRequest(http.MethodPost, "/n", &body)
	parts.Header.Set("Content-Type", writer.FormDataContentType())

	for name, r := range map[string]*http.Request{"urlencoded": encoded, "multipart": parts} {
		values := must[url.Values](t)(newebpay.ReadCallback(r))
		if got, err := client.ParseTradeCallback(values); err != nil || !got.Paid() {
			t.Errorf("%s: %v", name, err)
		}
	}
	huge := httptest.NewRequest(http.MethodPost, "/n", strings.NewReader("a="+strings.Repeat("x", 1<<20)))
	huge.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := newebpay.ReadCallback(huge); !errors.Is(err, newebpay.ErrMalformed) {
		t.Errorf("huge body: %v", err)
	}
}
