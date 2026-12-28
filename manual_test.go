package newebpay

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests use the ciphertexts printed in NewebPay's manuals, so they check
// the SDK against NewebPay's own implementation and not against itself.

type vectors struct {
	NDNF, NDNP map[string]string
}

func manual(t *testing.T) (v vectors) {
	t.Helper()
	raw, err := os.ReadFile("testdata/manual-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func clientFor(t *testing.T, v map[string]string) *Client {
	t.Helper()
	c, err := New(Config{Environment: Testing, MerchantID: v["merchantID"], HashKey: v["hashKey"], HashIV: v["hashIV"]})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestManualEncryption(t *testing.T) {
	v := manual(t)
	for name, tc := range map[string]struct {
		vector map[string]string
		key    string
		plain  string
	}{
		"mpg":    {v.NDNF, "mpgRequest", "MerchantID=MS127874575&RespondType=String&TimeStamp=1695795410&Version=2.0&MerchantOrderNo=Vanespl_ec_1695795410&Amt=30&ItemDesc=test&NotifyURL=https%3A%2F%2Fwebhook.site%2Fd4db5ad1-2278-466a-9d66-78585c0dbadb"},
		"period": {v.NDNP, "createRequest", "RespondType=JSON&TimeStamp=1700033460&Version=1.5&LangType=zh-Tw&MerOrderNo=myorder1700033460&ProdDesc=Test+commssion&PeriodAmt=10&PeriodType=M&PeriodPoint=05&PeriodStartType=2&PeriodTimes=12&PayerEmail=test%40neweb.com.tw&PaymentInfo=Y&OrderInfo=N&EmailModify=1&NotifyURL=https%3A%2F%2Fwebhook.site%2Fb728e917-1bf7-478b-b0f9-73b56aeb44e0"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := clientFor(t, tc.vector).encrypt(tc.plain); got != tc.vector[tc.key] {
				t.Errorf("ciphertext differs from the manual:\n%s", got)
			}
		})
	}
	c := clientFor(t, v.NDNF)
	if got := c.hashData(v.NDNF["mpgRequest"]); got != v.NDNF["mpgRequestSha"] {
		t.Errorf("TradeSha = %s", got)
	}
	if got := c.checkCode("30", "MS127874575", "Vanespl_ec_1695795668", "23092714215835071"); got != v.NDNF["queryCheckCode"] {
		t.Errorf("CheckCode = %s", got)
	}
}

func TestManualTradeCallback(t *testing.T) {
	v := manual(t).NDNF
	got, err := clientFor(t, v).ParseTradeCallback(url.Values{"TradeInfo": {v["mpgNotify"]}, "TradeSha": {v["mpgNotifySha"]}})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Paid() || got.CodeIssued() || got.Amount != 30 || got.TradeNo != "23092714215835071" ||
		got.MerchantOrderNo != "Vanespl_ec_1695795668" || got.Message != "授權成功" || got.Card4No != "1111" {
		t.Errorf("callback = %+v", got)
	}
	if want := time.Date(2023, 9, 27, 6, 21, 59, 0, time.UTC); !got.PayTime.Equal(want) {
		t.Errorf("PayTime = %v, want %v", got.PayTime, want)
	}
}

func TestManualBNPLResponsesDecrypt(t *testing.T) {
	v := manual(t).NDNF
	c := clientFor(t, v)
	for key, want := range map[string]string{"bnplRefundResponse": "RefundType=refund", "bnplSettleResponse": "Amount=100"} {
		if !sameHash(v[key+"Hash"], c.hashData(v[key])) {
			t.Errorf("%s: HashData differs", key)
		}
		if plain, err := c.decrypt(v[key]); err != nil || !strings.Contains(plain, want) {
			t.Errorf("%s = %q, %v", key, plain, err)
		}
	}
}

func TestManualPeriodCreatedCallback(t *testing.T) {
	v := manual(t).NDNP
	got, err := clientFor(t, v).ParsePeriodCallback(url.Values{"Period": {v["created"]}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Created == nil || got.Charge != nil || got.ClaimsCharged() {
		t.Fatalf("callback = %+v", got)
	}
	created := got.Created
	if created.PeriodNo != "P231115153213aMDNWZ" || created.Amount != 10 || len(created.Schedule) != 12 ||
		created.AuthTime.Format(time.DateTime) != "2023-11-15 15:32:13" {
		t.Errorf("created = %+v", created)
	}
}

// The periodic answers use two spellings of the envelope and of the order
// number, null for unchanged fields, and numbers both quoted and bare.
func TestManualPeriodAnswers(t *testing.T) {
	v := manual(t).NDNP
	c := clientFor(t, v)
	for _, key := range []string{"alterStatus", "alter", "query"} {
		plain, err := c.decrypt(v[key])
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		rec, err := decodeRecord(plain)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		r := &reader{fields: rec.body()}
		if ref := r.periodRef(); rec.top.get("Status") != "SUCCESS" || ref != (PeriodRef{"myorder1700033460", "P231115153213aMDNWZ"}) || r.err != nil {
			t.Errorf("%s: %+v, %v", key, rec, r.err)
		}
	}
}

func TestStringAndJSONFormatsAgree(t *testing.T) {
	fromJSON, err := decodeRecord(`{"Status":"SUCCESS","Result":{"MerOrderNo":"a_1","AlterAmt":"15","PeriodTimes":12}}`)
	if err != nil {
		t.Fatal(err)
	}
	fromString, err := decodeRecord("Status=SUCCESS&Result%5BMerOrderNo%5D=a_1&Result%5BAlterAmt%5D=15&Result%5BPeriodTimes%5D=12")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"MerOrderNo", "AlterAmt", "PeriodTimes"} {
		if a, b := fromJSON.body().get(name), fromString.body().get(name); a == "" || a != b {
			t.Errorf("%s: JSON %q, String %q", name, a, b)
		}
	}
}

func TestDecodeRecordRejectsAmbiguousPayloads(t *testing.T) {
	for _, plain := range []string{`{"Status":"SUCCESS"} x`, `{"Amt":1,"amt":2}`, "Amt=1&Amt=2", "Amt=1&amt=2", `{"Status"`, "a=%zz"} {
		if _, err := decodeRecord(plain); err == nil {
			t.Errorf("%q was accepted", plain)
		}
	}
}

// Every padding length NewebPay can send, and nothing past it.
func TestDecryptPadding(t *testing.T) {
	c := clientFor(t, manual(t).NDNF)
	for padding := 1; padding <= 48; padding++ {
		body := strings.Repeat("x", 96-padding)
		tail := strings.Repeat(string(rune(padding)), padding)
		// encrypt appends one more full block of its own; cut it off.
		encoded := c.encrypt(body + tail)[:96*2]
		got, err := c.decrypt(encoded)
		if padding <= 32 && (err != nil || got != body) {
			t.Errorf("padding %d: %v", padding, err)
		}
		if padding > 32 && err == nil {
			t.Errorf("padding %d was accepted", padding)
		}
	}
	// One block that claims more padding than it has.
	if _, err := c.decrypt(c.encrypt(strings.Repeat("\x20", 16))[:32]); err == nil {
		t.Error("padding longer than the data was accepted")
	}
	for _, bad := range []string{"", "zz", "00", strings.Repeat("00", 16)} {
		if _, err := c.decrypt(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCodeCatalogueMatchesManuals(t *testing.T) {
	raw, err := os.ReadFile("testdata/error-codes.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := strings.Fields(string(raw))
	for _, code := range listed {
		if info, ok := LookupCode(code); !ok || info.Description == "" || kindSentinels[info.Kind] == nil {
			t.Errorf("%s = %+v, %v", code, info, ok)
		}
	}
	for code := range codes {
		if !slices.Contains(listed, code) {
			t.Errorf("%s is not in the manuals", code)
		}
	}
}
