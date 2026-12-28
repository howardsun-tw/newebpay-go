package newebpay_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/howardsun-tw/newebpay-go"
	"github.com/howardsun-tw/newebpay-go/newebpaytest"
)

// The expected names and values below are typed from the manuals. A parameter
// NewebPay does not recognise is ignored without an error, so a wrong name
// would only show as a payment page missing an option.

func upperSHA(s string) string { return fmt.Sprintf("%X", sha256.Sum256([]byte(s))) }

func hashOf(encrypted string) string {
	return upperSHA("HashKey=" + newebpaytest.HashKey + "&" + encrypted + "&HashIV=" + newebpaytest.HashIV)
}

func formValue(form *newebpay.Form, name string) string {
	for _, f := range form.Fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

func paramsOf(values map[string]string) url.Values {
	out := url.Values{}
	for name, value := range values {
		out.Set(name, value)
	}
	return out
}

func TestMPGFormEnvelope(t *testing.T) {
	client, _ := setup(t)
	form := must[*newebpay.Form](t)(client.MPGForm(validMPG()))
	if got, want := formValue(form, "TradeSha"), hashOf(formValue(form, "TradeInfo")); got != want {
		t.Errorf("TradeSha = %s, want %s", got, want)
	}
	if formValue(form, "Version") != "2.3" || formValue(form, "EncryptType") != "0" || formValue(form, "MerchantID") != newebpaytest.MerchantID {
		t.Errorf("fields = %+v", form.Fields)
	}
}

func TestMPGPaymentMethodNames(t *testing.T) {
	client, _ := setup(t)
	base := openForm(t, must[*newebpay.Form](t)(client.MPGForm(validMPG())), "TradeInfo")
	flags := map[string]string{ // SDK field: NewebPay parameter
		"Credit": "CREDIT", "ApplePay": "APPLEPAY", "GooglePay": "ANDROIDPAY", "SamsungPay": "SAMSUNGPAY",
		"CreditRed": "CreditRed", "UnionPay": "UNIONPAY", "AmEx": "CREDITAE", "LinePay": "LINEPAY", "WebATM": "WEBATM",
		"ATM": "VACC", "CVS": "CVS", "Barcode": "BARCODE", "ESunWallet": "ESUNWALLET", "TaiwanPay": "TAIWANPAY",
		"BitoPro": "BITOPRO", "TWQR": "TWQR", "WeChatPay": "EZPWECHAT", "Alipay": "EZPALIPAY",
	}
	methods := reflect.TypeOf(newebpay.PaymentMethods{})
	for i := 0; i < methods.NumField(); i++ {
		field := methods.Field(i)
		if field.Type.Kind() != reflect.Bool {
			continue
		}
		req := validMPG()
		reflect.ValueOf(&req.Methods).Elem().Field(i).SetBool(true)
		got := openForm(t, must[*newebpay.Form](t)(client.MPGForm(req)), "TradeInfo")
		if name := flags[field.Name]; name == "" || got.Get(name) != "1" || len(got) != len(base)+1 {
			t.Errorf("%s sent %v", field.Name, got)
		}
	}
}

func TestMPGOptionalParameterNames(t *testing.T) {
	client, _ := setup(t)
	req := validMPG()
	req.CustomerURL, req.ClientBackURL, req.ImageURL = "https://shop.example/c", "https://shop.example/b", "https://shop.example/i.png"
	req.Email, req.Language, req.Comment = "a@example.com", newebpay.LanguageJapanese, "備註"
	req.P3D, req.AlwaysShowQRCode = true, true
	req.ExpireDate, req.ExpireTime = "20270103", "120000"
	req.TokenTerm, req.TokenTermDemand = "member@1", 3
	req.BankTypes, req.SourceType, req.SourceBankID, req.SourceAccountNo = []string{"BOT", "KGI"}, 1, "809", "123456"
	req.LgsType, req.TWQRLifetime, req.BNPLCapture = "C2C", 10*time.Minute, 2
	req.TravelCard = &newebpay.NationalTravelCard{Locate: "001", StartDate: "2027-01-01", EndDate: "2027-01-02"}
	req.Methods = newebpay.PaymentMethods{CVSCOM: 3, OPPAY: 2}
	req.Items = []newebpay.OrderItem{{Name: "a", Amount: 1331, Type: 1, No: "1", LinePayActiveCode: "C", LinePayActiveQuantity: 2}}

	req.NotifyURL = "http://shop.example:80/notify"
	expect(t, openForm(t, must[*newebpay.Form](t)(client.MPGForm(req)), "TradeInfo"), map[string]string{
		"MerchantID": newebpaytest.MerchantID, "RespondType": "JSON", "TimeStamp": "1798000000", "Version": "2.3",
		"MerchantOrderNo": "order_1", "Amt": "1331", "ItemDesc": "圍巾",
		"NotifyURL": "http://shop.example:80/notify", "ReturnURL": "https://shop.example/return",
		"CustomerURL": "https://shop.example/c", "ClientBackURL": "https://shop.example/b", "ImageUrl": "https://shop.example/i.png",
		"Email": "a@example.com", "LangType": "jp", "OrderComment": "備註", "P3D": "1", "WalletDisplayMode": "1",
		"ExpireDate": "20270103", "ExpireTime": "120000", "TokenTerm": "member@1", "TokenTermDemand": "3",
		"BankType": "BOT,KGI", "SourceType": "1", "SourceBankId": "809", "SourceAccountNo": "123456",
		"LgsType": "C2C", "TWQR_LifeTime": "600", "BNPL_Capture": "2",
		"NTCB": "1", "NTCBLocate": "001", "NTCBStartDate": "2027-01-01", "NTCBEndDate": "2027-01-02",
		"CVSCOM": "3", "OPPAY": "2",
		"OrderDetail": `[{"ItemName":"a","ItemAmt":1331,"ItemType":1,"ItemOrderNo":"1","LinepayActiveCode":"C","LinepayActiveQuantity":2}]`,
	})
}

func TestPeriodOptionalParameterNames(t *testing.T) {
	client, _ := setup(t)
	req := newebpay.PeriodRequest{
		MerchantOrderNo: "sub_1", ProductDesc: "x", Amount: 1, Type: newebpay.PeriodDays, Point: "30", Start: newebpay.StartNoCheck,
		Times: 3, FirstDate: "2027/01/01", PayerEmail: "a@example.com", EmailModify: newebpay.Bool(true), PaymentInfo: newebpay.Bool(false),
		Memo: "m", ReturnURL: "https://shop.example/r", BackURL: "https://shop.example/b",
	}
	expect(t, openForm(t, must[*newebpay.Form](t)(client.PeriodForm(req)), "PostData_"), map[string]string{
		"RespondType": "JSON", "TimeStamp": "1798000000", "Version": "1.5", "MerOrderNo": "sub_1", "ProdDesc": "x", "PeriodAmt": "1",
		"PeriodType": "D", "PeriodPoint": "30", "PeriodStartType": "3", "PeriodTimes": "3", "PeriodFirstdate": "2027/01/01",
		"PayerEmail": "a@example.com", "EmailModify": "1", "PaymentInfo": "N", "PeriodMemo": "m",
		"ReturnURL": "https://shop.example/r", "BackURL": "https://shop.example/b",
	})
	for field, change := range map[string]func(*newebpay.PeriodRequest){
		"Start":  func(r *newebpay.PeriodRequest) { r.Start = 0; r.FirstDate = "" },
		"Times":  func(r *newebpay.PeriodRequest) { r.Times = 100 },
		"Amount": func(r *newebpay.PeriodRequest) { r.Amount = 1_000_000 },
	} {
		bad := req
		change(&bad)
		expectInvalid(t, field, func() error { _, err := client.PeriodForm(bad); return err })
	}
	both := req
	both.Unlimited = true
	expectInvalid(t, "Times", func() error { _, err := client.PeriodForm(both); return err })
}

func expectInvalid(t *testing.T, field string, call func() error) {
	t.Helper()
	var e *newebpay.Error
	if err := call(); !errors.As(err, &e) || e.Kind != newebpay.KindInvalidInput || e.Field != field {
		t.Errorf("%s: err = %v", field, err)
	}
}

// Each server-to-server request, exactly as it is sent.
func TestServerRequestParameters(t *testing.T) {
	ctx := context.Background()
	ref := newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}
	common := func(version string, extra map[string]string) map[string]string {
		extra["RespondType"], extra["Version"], extra["TimeStamp"] = "JSON", version, "1798000000"
		return extra
	}
	for name, tc := range map[string]struct {
		call func(*newebpay.Client) error
		want map[string]string
	}{
		"cancel by order": {
			func(c *newebpay.Client) error {
				_, err := c.CancelAuthorization(ctx, newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 9})
				return err
			},
			common("1.0", map[string]string{"Amt": "9", "MerchantOrderNo": "o1", "IndexType": "1"}),
		},
		"cancel refund by trade": {
			func(c *newebpay.Client) error {
				_, err := c.CancelRefund(ctx, newebpay.CardRequest{TradeNo: "T1", Amount: 9})
				return err
			},
			common("1.1", map[string]string{"Amt": "9", "TradeNo": "T1", "IndexType": "2", "CloseType": "2", "Cancel": "1"}),
		},
		"suspend": {
			func(c *newebpay.Client) error {
				_, err := c.AlterPeriodStatus(ctx, ref, newebpay.PeriodSuspend)
				return err
			},
			common("1.0", map[string]string{"MerOrderNo": "s1", "PeriodNo": "P1", "AlterType": "suspend"}),
		},
		"alter": {
			func(c *newebpay.Client) error {
				_, err := c.AlterPeriod(ctx, newebpay.AlterPeriodRequest{
					PeriodRef: ref, Amount: 5, Type: newebpay.PeriodWeekly, Point: "7", Times: 6, CardExpiry: "2905", NotifyURL: "https://shop.example/n",
				})
				return err
			},
			common("1.2", map[string]string{
				"MerOrderNo": "s1", "PeriodNo": "P1", "AlterAmt": "5", "PeriodType": "W", "PeriodPoint": "7",
				"PeriodTimes": "6", "Extday": "2905", "NotifyURL": "https://shop.example/n",
			}),
		},
		"period query": {
			func(c *newebpay.Client) error { _, err := c.QueryPeriod(ctx, ref); return err },
			common("1.0", map[string]string{"MerOrderNo": "s1", "PeriodNo": "P1"}),
		},
		"trade query": {
			func(c *newebpay.Client) error {
				_, err := c.QueryTrade(ctx, newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 9})
				return err
			},
			common("1.3", map[string]string{
				"MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "o1", "Amt": "9",
				"CheckValue": upperSHA("IV=" + newebpaytest.HashIV + "&Amt=9&MerchantID=" + newebpaytest.MerchantID + "&MerchantOrderNo=o1&Key=" + newebpaytest.HashKey),
			}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, server := setup(t, func(c *newebpay.Config) { c.UserAgent = "shop/1.0" })
			_ = tc.call(client) // the fake has no such trade; only the request matters
			requests := server.Requests()
			if len(requests) != 1 {
				t.Fatalf("sent %d requests", len(requests))
			}
			expect(t, paramsOf(requests[0].Params), tc.want)
			envelope := "MerchantID_"
			if name == "trade query" {
				envelope = "MerchantID"
			}
			if got := requests[0].Form.Get(envelope); got != newebpaytest.MerchantID {
				t.Errorf("%s = %q", envelope, got)
			}
			if got := requests[0].Header.Get("User-Agent"); got != "shop/1.0" {
				t.Errorf("User-Agent = %q", got)
			}
		})
	}
}

func TestLowerCaseHashIsAccepted(t *testing.T) {
	client, _ := setup(t)
	form := newebpaytest.TradeCallback("SUCCESS", "", paid(nil))
	form.Set("TradeSha", strings.ToLower(form.Get("TradeSha")))
	if _, err := client.ParseTradeCallback(form); err != nil {
		t.Error(err)
	}
}

func TestBNPLCaptureEnvelope(t *testing.T) {
	client, server := setup(t)
	_, _ = client.CaptureBNPL(context.Background(), newebpay.BNPLCaptureRequest{MerchantOrderNo: "b1", Amount: 5, PaymentType: newebpay.PaymentOPPAY})
	form := server.Requests()[0].Form
	if form.Get("UID_") != newebpaytest.MerchantID || form.Get("Version_") != "1.1" || form.Get("RespondType_") != "JSON" {
		t.Errorf("form = %v", form)
	}
}

func TestCompositeStoreSendsGateway(t *testing.T) {
	client, server := setup(t, func(c *newebpay.Config) { c.MerchantID = "MS512345" })
	_, _ = client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 9})
	if got := server.Requests()[0].Form.Get("Gateway"); got != "Composite" {
		t.Errorf("Gateway = %q", got)
	}
}

func TestQueryTradeFields(t *testing.T) {
	client, server := setup(t)
	server.PutTrade(newebpaytest.Trade{
		MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, PaymentType: "VACC", CloseStatus: "4", BackStatus: "4",
		Extra: map[string]any{
			"OrderStatus": "9", "PaymentMethod": "FOREIGN", "CloseAmt": "80", "RespondCode": "00", "RespondMsg": "授權成功", "Auth": "115468",
			"ECI": "5", "Card6No": "400022", "Card4No": "1111", "AuthBank": "KGI", "Inst": "3", "InstFirst": "34", "InstEach": 33,
			"PayInfo": "(031)1234567890", "ExpireDate": "2027-01-03 23:59:59", "ShopMerchantID": "MS9", "PayTime": "", "FundTime": "2027-01-10",
		},
	})
	got := must[*newebpay.Trade](t)(client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 100}))
	if got.Paid() || got.CaptureState() != newebpay.SettlementFailed || got.RefundState() != newebpay.SettlementFailed || got.Raw["ShopMerchantID"] != "MS9" {
		t.Errorf("trade = %+v", got)
	}
	taipei := time.FixedZone("Asia/Taipei", 8*60*60)
	if !got.ExpireDate.Equal(time.Date(2027, 1, 3, 23, 59, 59, 0, taipei)) || !got.FundTime.Equal(time.Date(2027, 1, 10, 0, 0, 0, 0, taipei)) ||
		!got.CreateTime.Equal(time.Date(2026, 12, 28, 10, 0, 0, 0, taipei)) {
		t.Errorf("times = %v, %v, %v", got.ExpireDate, got.FundTime, got.CreateTime)
	}
	got.Raw, got.ExpireDate, got.FundTime, got.CreateTime = nil, time.Time{}, time.Time{}, time.Time{}
	want := newebpay.Trade{
		MerchantID: newebpaytest.MerchantID, MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, Status: newebpay.TradeUnpaid,
		OrderStatus: newebpay.TradePending, PaymentType: newebpay.PaymentATM, PaymentMethod: "FOREIGN", CloseStatus: "4", BackStatus: "4",
		CloseAmount: 80, BackBalance: 100, RespondCode: "00", RespondMsg: "授權成功", AuthCode: "115468", ECI: "5", Card6No: "400022",
		Card4No: "1111", AuthBank: "KGI", Inst: 3, InstFirst: 34, InstEach: 33, PayInfo: "(031)1234567890", ShopMerchantID: "MS9",
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("trade = %+v\nwant    %+v", *got, want)
	}
}

func TestTradeCallbackFields(t *testing.T) {
	client, _ := setup(t)
	got := must[*newebpay.TradeCallback](t)(client.ParseTradeCallback(newebpaytest.TradeCallback("SUCCESS", "成功", paid(map[string]any{
		"PayTime": nil, "PaymentMethod": "CREDIT", "IP": "1.2.3.4", "EscrowBank": "HNCB", "RespondCode": "00", "Auth": "115468", "Card6No": "400022",
		"Card4No": "1111", "ECI": "5", "AuthBank": "KGI", "Inst": 3, "InstFirst": 34, "InstEach": 33, "TokenUseStatus": 1, "BankCode": "031",
		"CodeNo": "C1", "Barcode_1": "B1", "Barcode_2": "B2", "Barcode_3": "B3",
	}))))
	got.Raw = nil
	want := newebpay.TradeCallback{
		Status: "SUCCESS", Message: "成功", MerchantID: newebpaytest.MerchantID, MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100,
		PaymentType: "CREDIT", PaymentMethod: "CREDIT", IP: "1.2.3.4", EscrowBank: "HNCB", RespondCode: "00", AuthCode: "115468",
		Card6No: "400022", Card4No: "1111", ECI: "5", AuthBank: "KGI", Inst: 3, InstFirst: 34, InstEach: 33, TokenUseStatus: "1",
		BankCode: "031", CodeNo: "C1", Barcodes: [3]string{"B1", "B2", "B3"},
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("callback = %+v\nwant       %+v", *got, want)
	}
}

func seal(status string, data map[string]any) string {
	plain, _ := json.Marshal(data)
	encrypted := newebpaytest.Encrypt(string(plain))
	body, _ := json.Marshal(map[string]string{"Status": status, "EncryptData": encrypted, "HashData": hashOf(encrypted)})
	return string(body)
}

func sealPeriod(result map[string]any) string {
	plain, _ := json.Marshal(map[string]any{"Status": "SUCCESS", "Result": result})
	body, _ := json.Marshal(map[string]string{"Period": newebpaytest.Encrypt(string(plain))})
	return string(body)
}

// A readable success that is about something else, or whose signature is wrong,
// must not be reported as this request's success.
func TestSuccessAboutSomethingElseIsUnknown(t *testing.T) {
	ctx := context.Background()
	ref := newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}
	card := func(order, trade string, amount int, code string) string {
		return fmt.Sprintf(`{"Status":"SUCCESS","Result":{"MerchantID":"%s","MerchantOrderNo":"%s","TradeNo":"%s","Amt":%d,"CheckCode":"%s"}}`,
			newebpaytest.MerchantID, order, trade, amount, code)
	}
	capture := func(c *newebpay.Client) error {
		_, err := c.Capture(ctx, newebpay.CardRequest{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 9})
		return err
	}
	cancel := func(c *newebpay.Client) error {
		_, err := c.CancelAuthorization(ctx, newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 9})
		return err
	}
	wallet := func(c *newebpay.Client) error {
		_, err := c.RefundWallet(ctx, newebpay.WalletRefundRequest{MerchantOrderNo: "o1", Amount: 9, PaymentType: newebpay.PaymentTWQR})
		return err
	}
	suspend := func(c *newebpay.Client) error {
		_, err := c.AlterPeriodStatus(ctx, ref, newebpay.PeriodSuspend)
		return err
	}
	refund := func(order string, amount int) map[string]any {
		return map[string]any{"MerchantOrderNo": order, "TradeNo": "T1", "RefundAmount": amount}
	}
	good := seal("1000", refund("o1", 9))
	for name, tc := range map[string]struct {
		path, body string
		call       func(*newebpay.Client) error
		ok         bool
	}{
		"card, right":           {newebpaytest.PathClose, card("o1", "T1", 9, ""), capture, true},
		"card, other order":     {newebpaytest.PathClose, card("o2", "T1", 9, ""), capture, false},
		"card, other trade":     {newebpaytest.PathClose, card("o1", "T2", 9, ""), capture, false},
		"card, other amount":    {newebpaytest.PathClose, card("o1", "T1", 8, ""), capture, false},
		"cancel, bad CheckCode": {newebpaytest.PathCancel, card("o1", "T1", 9, "00"), cancel, false},
		"wallet, right":         {newebpaytest.PathWalletRefund, good, wallet, true},
		"wallet, other order":   {newebpaytest.PathWalletRefund, seal("1000", refund("o2", 9)), wallet, false},
		"wallet, other amount":  {newebpaytest.PathWalletRefund, seal("1000", refund("o1", 8)), wallet, false},
		"wallet, bad HashData":  {newebpaytest.PathWalletRefund, strings.Replace(good, `"HashData":"`, `"HashData":"0`, 1), wallet, false},
		"mandate, right":        {newebpaytest.PathAlterStatus, sealPeriod(map[string]any{"MerOrderNo": "s1", "PeriodNo": "P1", "AlterType": "suspend"}), suspend, true},
		"mandate, other":        {newebpaytest.PathAlterStatus, sealPeriod(map[string]any{"MerOrderNo": "s1", "PeriodNo": "P2", "AlterType": "suspend"}), suspend, false},
		"mandate, other action": {newebpaytest.PathAlterStatus, sealPeriod(map[string]any{"MerOrderNo": "s1", "PeriodNo": "P1", "AlterType": "terminate"}), suspend, false},
	} {
		t.Run(name, func(t *testing.T) {
			client, server := setup(t)
			server.Queue(tc.path, newebpaytest.Response{Body: tc.body})
			err := tc.call(client)
			if tc.ok && err != nil || !tc.ok && !newebpay.IsUnknownOutcome(err) {
				t.Errorf("err = %v", err)
			}
			if signature := strings.Contains(name, "bad"); errors.Is(err, newebpay.ErrInvalidSignature) != signature {
				t.Errorf("ErrInvalidSignature = %v: %v", !signature, err)
			}
		})
	}
}

// NewebPay answers with HTTP 200 only, so a proxy's page is never an answer.
func TestSuccessBodyWithOtherHTTPStatusIsUnknown(t *testing.T) {
	client, server := setup(t)
	server.Queue(newebpaytest.PathClose, newebpaytest.Response{StatusCode: 403, Body: `{"Status":"SUCCESS","Result":{"MerchantOrderNo":"o1","TradeNo":"T1","Amt":9}}`})
	if _, err := client.Refund(context.Background(), newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 9}); !newebpay.IsUnknownOutcome(err) {
		t.Errorf("err = %v", err)
	}
}

func TestQueryTradeForAnotherOrder(t *testing.T) {
	client, server := setup(t)
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 9, TradeStatus: "1", Extra: map[string]any{
		"MerchantOrderNo": "o2",
		"CheckCode": upperSHA("HashIV=" + newebpaytest.HashIV + "&Amt=9&MerchantID=" + newebpaytest.MerchantID +
			"&MerchantOrderNo=o2&TradeNo=T1&HashKey=" + newebpaytest.HashKey),
	}})
	if _, err := client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: "o1", Amount: 9}); !newebpay.IsUnknownOutcome(err) {
		t.Errorf("err = %v", err)
	}
}

// The status of a mandate must not be read from the envelope.
func TestQueryPeriodWithoutResult(t *testing.T) {
	client, server := setup(t)
	server.Queue(newebpaytest.PathPeriodQuery, newebpaytest.Response{Body: `{"Period":"` + newebpaytest.Encrypt(
		`{"Status":"SUCCESS","MerchantOrderNo":"s1","PeriodNo":"P1","PeriodAmt":1}`) + `"}`})
	if got, err := client.QueryPeriod(context.Background(), newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}); !newebpay.IsUnknownOutcome(err) {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestUnlimitedMandateCountsMayNotBeNumbers(t *testing.T) {
	client, server := setup(t)
	got := must[*newebpay.PeriodCallback](t)(client.ParsePeriodCallback(newebpaytest.PeriodCallback("SUCCESS", "", map[string]any{
		"MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "s1", "PeriodNo": "P1", "PeriodAmt": 1, "AuthTimes": "NE",
	})))
	if got.Created == nil || got.Created.PeriodNo != "P1" || got.Created.AuthTimes != "NE" {
		t.Errorf("created = %+v", got.Created)
	}
	server.Queue(newebpaytest.PathAlterAmount, newebpaytest.Response{Body: sealPeriod(map[string]any{
		"MerOrderNo": "s1", "PeriodNo": "P1", "PeriodTimes": "NE", "NewNextAmt": "-", "NewNextTime": "-",
	})})
	altered := must[*newebpay.AlterPeriodResult](t)(client.AlterPeriod(context.Background(), newebpay.AlterPeriodRequest{
		PeriodRef: newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}, NotifyURL: "https://shop.example/n",
	}))
	if altered.Times != "NE" || altered.NextAmount != 0 {
		t.Errorf("altered = %+v", altered)
	}
}

// Any visible difference between these failures is a padding oracle.
func TestPeriodCallbackFailuresLookTheSame(t *testing.T) {
	var log strings.Builder
	client, _ := setup(t, func(c *newebpay.Config) {
		c.Logf = func(format string, args ...any) { fmt.Fprintf(&log, format+"\n", args...) }
	})
	result := func(change map[string]any) url.Values {
		fields := map[string]any{"MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "s1", "PeriodNo": "P1", "OrderNo": "s1_1", "TradeNo": "T1", "AuthAmt": 1, "RespondCode": "00"}
		for name, value := range change {
			fields[name] = value
		}
		return newebpaytest.PeriodCallback("SUCCESS", "", fields)
	}
	raw := func(plain string) url.Values { return url.Values{"Period": {newebpaytest.Encrypt(plain)}} }
	if got := must[*newebpay.PeriodCallback](t)(client.ParsePeriodCallback(result(nil))); !got.ClaimsCharged() {
		t.Fatal("the unchanged callback must pass")
	}
	cases := map[string]url.Values{
		"missing": {}, "not hex": {"Period": {"zz"}}, "wrong padding": {"Period": {strings.Repeat("ab", 32)}},
		"not JSON": raw("hello"), "no Status": raw(`{"Message":"x"}`),
		// What a forged ciphertext looks like: one garbage block, then chosen text.
		"garbage then query string": raw("\x01garbage-block\x02&Status=SUCCESS&Result[MerchantID]=" + newebpaytest.MerchantID +
			"&Result[MerchantOrderNo]=s1&Result[PeriodNo]=P1&Result[OrderNo]=s1_1&Result[TradeNo]=T1&Result[AuthAmt]=1&Result[RespondCode]=00"),
		"invalid UTF-8":   raw("{\"x\":\"\xff\",\"Status\":\"PER10034\"}"),
		"no trade number": result(map[string]any{"TradeNo": ""}),
		"no store":        result(map[string]any{"MerchantID": ""}),
		"other store":     result(map[string]any{"MerchantID": "MS2"}),
		"dash amount":     result(map[string]any{"AuthAmt": "-"}),
		"broken amount":   result(map[string]any{"AuthAmt": "1,000"}),
	}
	var first error
	for name, form := range cases {
		log.Reset()
		got, err := client.ParsePeriodCallback(form)
		if got != nil || !errors.Is(err, newebpay.ErrInvalidSignature) {
			t.Errorf("%s: %+v, %v", name, got, err)
			continue
		}
		if first == nil {
			first = err
		}
		if !reflect.DeepEqual(err, first) {
			t.Errorf("%s: %v differs from %v", name, err, first)
		}
		if !strings.Contains(log.String(), "refused: ") {
			t.Errorf("%s: no reason was logged", name)
		}
	}
}

func TestPeriodCardUpdateFields(t *testing.T) {
	client, _ := setup(t)
	got := must[*newebpay.PeriodCallback](t)(client.ParsePeriodCallback(url.Values{"Period": {newebpaytest.Encrypt(
		`{"Message":"續卡","Result":{"MerchantID":"` + newebpaytest.MerchantID + `","MerchantOrderNo":"s1","PeriodNo":"P1","remainingTimes":"3","AuthAmt":990,"AlterType":"restart","cardStatus":"ACTIVE","newExpiry":"2030-05"}}`)}}))
	want := newebpay.PeriodCardUpdate{PeriodRef: newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}, CardStatus: "ACTIVE", NewExpiry: "2030-05", AlterType: "restart", Amount: 990, RemainingTimes: "3"}
	if got.CardUpdate == nil || !reflect.DeepEqual(*got.CardUpdate, want) {
		t.Errorf("update = %+v", got.CardUpdate)
	}
}

// A 30-character order number is legal for a mandate, and NewebPay appends the
// number of the charge to it.
func TestChargeOfLongOrderNumberCanBeQueried(t *testing.T) {
	client, server := setup(t)
	long := strings.Repeat("a", 30) + "_12"
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: long, TradeNo: "T1", Amount: 9, TradeStatus: "1"})
	must[*newebpay.Trade](t)(client.QueryTrade(context.Background(), newebpay.QueryTradeRequest{MerchantOrderNo: long, Amount: 9}))
	req := validMPG()
	req.MerchantOrderNo = long
	expectInvalid(t, "MerchantOrderNo", func() error { _, err := client.MPGForm(req); return err })
}

// After a refund that timed out but applied, the next one is refused for lack
// of balance. That must not read as "nothing was refunded".
func TestRefundPastTheBalanceIsAState(t *testing.T) {
	client, server := setup(t)
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 9, TradeStatus: "1", CloseStatus: "3"})
	server.Queue(newebpaytest.PathClose, newebpaytest.Response{Apply: true, StatusCode: 502})
	refund := func() error {
		_, err := client.Refund(context.Background(), newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 9})
		return err
	}
	if err := refund(); !newebpay.IsUnknownOutcome(err) {
		t.Fatalf("first refund: %v", err)
	}
	if err := refund(); !errors.Is(err, newebpay.ErrTransactionState) {
		t.Errorf("second refund: %v", err)
	}
	for _, code := range []string{"TRA10036", "TRA10039", "TRA20028", "1105", "1116"} {
		if info, _ := newebpay.LookupCode(code); info.Kind != newebpay.KindTransactionState {
			t.Errorf("%s = %s", code, info.Kind)
		}
	}
}

func TestLocalRefusalsSendNothing(t *testing.T) {
	client, server := setup(t)
	expectInvalid(t, "MerchantOrderNo", func() error {
		_, err := client.Refund(context.Background(), newebpay.CardRequest{Amount: 1})
		return err
	})
	expectInvalid(t, "ctx", func() error {
		_, err := client.Refund(nil, newebpay.CardRequest{TradeNo: "T1", Amount: 1}) //nolint:staticcheck // the nil is the point
		return err
	})
	if n := len(server.Requests()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// net/http resends a request that has GetBody when a reused connection breaks.
func TestRequestCannotBeReplayedByTransport(t *testing.T) {
	client, _ := setup(t, func(c *newebpay.Config) {
		c.HTTPClient = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			if r.GetBody != nil {
				t.Error("GetBody is set")
			}
			return nil, errors.New("connection reset")
		})}
	})
	if _, err := client.Refund(context.Background(), newebpay.CardRequest{TradeNo: "T1", Amount: 1}); !newebpay.IsUnknownOutcome(err) {
		t.Errorf("err = %v", err)
	}
}
