package newebpay_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	np "github.com/howardsun-tw/newebpay-go"
	fake "github.com/howardsun-tw/newebpay-go/newebpaytest"
)

func tokenConfig(rt transport) np.Config {
	if rt == nil {
		rt = func(*http.Request) (*http.Response, error) { panic("unexpected network request") }
	}
	return np.Config{
		Environment: np.Testing,
		MerchantID:  fake.MerchantID,
		HashKey:     fake.HashKey,
		HashIV:      fake.HashIV,
		HTTPClient:  &http.Client{Transport: rt},
	}
}
func checkout() np.TokenCheckoutRequest {
	return np.TokenCheckoutRequest{
		MerchantOrderNo: "first",
		Amount:          100,
		TokenTerm:       "payer1",
		ItemDesc:        "Plan",
		Email:           "a@example.org",
		NotifyURL:       "https://example.org/n",
		ReturnURL:       "https://example.org/r",
	}
}
func charge() np.TokenChargeRequest {
	return np.TokenChargeRequest{
		MerchantOrderNo: "next",
		Amount:          200,
		TokenTerm:       "payer1",
		TokenValue:      "secret+/=&",
		ItemDesc:        "Plan",
		Email:           "a@example.org",
		CardHolderName:  "Jane Doe",
	}
}

func TestTokenSandboxOnly(t *testing.T) {
	for _, tc := range []struct {
		env np.Environment
		url string
	}{
		{np.Production, ""},
		{np.Production, "https://ccore.newebpay.com"},
		{np.Testing, "https://core.newebpay.com"},
		{np.Testing, "https://ccore.newebpay.com.example.org"},
		{"", "https://ccore.newebpay.com"},
	} {
		cfg := tokenConfig(nil)
		cfg.Environment = tc.env
		cfg.BaseURL = tc.url
		c := must[*np.Client](t)(np.New(cfg))
		_, a := c.TokenCheckoutForm(checkout())
		_, b := c.ParseTokenCallback(nil, checkout())
		_, d := c.ChargeToken(context.Background(), charge())
		for _, err := range []error{a, b, d} {
			if !errors.Is(err, np.ErrInvalidInput) {
				t.Fatalf("%v: %v", tc, err)
			}
		}
	}
}

func TestTokenCheckout(t *testing.T) {
	c := must[*np.Client](t)(np.New(tokenConfig(nil)))
	f := must[*np.Form](t)(c.TokenCheckoutForm(checkout()))
	info := formValue(f, "TradeInfo")
	if f.Action != "https://ccore.newebpay.com/MPG/mpg_gateway" || formValue(f, "Version") != "2.4" || formValue(f, "TradeSha") != hashOf(info) {
		t.Fatal("invalid agreement envelope")
	}
	p := must[url.Values](t)(url.ParseQuery(must[string](t)(fake.Decrypt(info))))
	for k, want := range map[string]string{
		"MerchantID":      fake.MerchantID,
		"CREDIT":          "1",
		"CREDITAGREEMENT": "1",
		"P3D":             "1",
		"UseFor":          "2",
		"TokenTerm":       "payer1",
		"Version":         "2.4",
		"Amt":             "100",
		"MerchantOrderNo": "first",
		"NotifyURL":       checkout().NotifyURL,
		"ReturnURL":       checkout().ReturnURL,
	} {
		if p.Get(k) != want {
			t.Errorf("%s = %q", k, p.Get(k))
		}
	}
	req := checkout()
	req.Amount = 0
	if _, err := c.TokenCheckoutForm(req); !errors.Is(err, np.ErrInvalidInput) {
		t.Fatal(err)
	}
}

func TestTokenCallback(t *testing.T) {
	c := must[*np.Client](t)(np.New(tokenConfig(nil)))
	result := map[string]any{
		"MerchantID":      fake.MerchantID,
		"MerchantOrderNo": "first",
		"TradeNo":         "A1",
		"Amt":             100,
		"PaymentType":     "CREDIT",
		"PayTime":         "2026-12-28 10:00:00",
		"TokenTerm":       "payer1",
		"TokenValue":      "secret+/=&",
		"TokenLife":       "2812",
	}
	form := fake.TradeCallback("SUCCESS", "ok", result)
	binding := must[*np.TokenBinding](t)(c.ParseTokenCallback(form, checkout()))
	if binding.TokenValue != charge().TokenValue || binding.TradeNo != "A1" || binding.TokenLife != "2812" {
		t.Fatal("wrong binding")
	}
	form.Set("TradeSha", "bad")
	if _, err := c.ParseTokenCallback(form, checkout()); !errors.Is(err, np.ErrInvalidSignature) {
		t.Fatal(err)
	}
	for k, v := range map[string]any{
		"TokenValue":      "",
		"TokenTerm":       "other",
		"PayTime":         "",
		"MerchantID":      "OTHER",
		"PaymentType":     "VACC",
		"Amt":             101,
		"MerchantOrderNo": "next",
		"RespondCode":     "05",
	} {
		old := result[k]
		result[k] = v
		if b, err := c.ParseTokenCallback(fake.TradeCallback("SUCCESS", "ok", result), checkout()); err == nil || b != nil {
			t.Errorf("accepted %s", k)
		}
		result[k] = old
	}
}

func TestChargeToken(t *testing.T) {
	const approved = `{"MerchantID":"MS000000001","MerchantOrderNo":"next","Amt":200,"RespondCode":"00","TradeNo":"T2","TokenUseStatus":"1"}`
	for name, result := range map[string]string{
		"plain": approved, "encrypted": `"` + fake.Encrypt(approved) + `"`,
		"broken":    `"not-ciphertext"`,
		"no result": "[]", "wrong store": strings.Replace(approved, fake.MerchantID,
			"OTHER", 1),
		"wrong order":   strings.Replace(approved, "next", "other", 1),
		"wrong amount":  strings.Replace(approved, "200", "199", 1),
		"declined":      strings.Replace(approved, `"00"`, `"05"`, 1),
		"missing trade": strings.Replace(approved, "T2", "", 1),
		"timeout":       "",
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			cfg := tokenConfig(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://ccore.newebpay.com/API/CreditCard" || r.Method != "POST" || r.GetBody != nil {
					t.Fatal("unexpected request")
				}
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				if len(r.PostForm) != 3 || r.PostForm.Get("MerchantID_") != fake.MerchantID || r.PostForm.Get("Pos_") != "JSON" {
					t.Fatal("unexpected envelope")
				}
				p := must[url.Values](t)(url.ParseQuery(must[string](t)(fake.Decrypt(r.PostForm.Get("PostData_")))))
				for k, want := range map[string]string{
					"MerchantID":      fake.MerchantID,
					"Version":         "2.4",
					"RespondType":     "JSON",
					"TokenSwitch":     "on",
					"TokenValue":      charge().TokenValue,
					"TokenTerm":       "payer1",
					"MerchantOrderNo": "next",
					"Amt":             "200",
					"CardHolderName":  "Jane Doe",
					"ProdDesc":        "Plan",
					"PayerEmail":      "a@example.org",
				} {
					if p.Get(k) != want {
						t.Errorf("wrong %s", k)
					}
				}
				if result == "" {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Status":"SUCCESS","Result":` + result + `}`))}, nil
			})
			c := must[*np.Client](t)(np.New(cfg))
			got, err := c.ChargeToken(context.Background(), charge())
			if calls != 1 {
				t.Fatalf("%d requests", calls)
			}
			if name == "plain" || name == "encrypted" {
				if err != nil || got == nil || got.TradeNo != "T2" || got.Amount != 200 || got.TokenUseStatus != "1" {
					t.Fatalf("%+v %v", got, err)
				}
			} else if got != nil || !np.IsUnknownOutcome(err) {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
}

func TestInvalidTokenCharge(t *testing.T) {
	c := must[*np.Client](t)(np.New(tokenConfig(nil)))
	for _, change := range []func(*np.TokenChargeRequest){
		func(r *np.TokenChargeRequest) { r.Amount = 0 }, func(r *np.TokenChargeRequest) { r.TokenTerm = "" }, func(r *np.TokenChargeRequest) { r.TokenValue = "" }, func(r *np.TokenChargeRequest) { r.CardHolderName = "" }, func(r *np.TokenChargeRequest) { r.MerchantOrderNo = "invalid!" }} {
		req := charge()
		change(&req)
		if _, err := c.ChargeToken(context.Background(), req); !errors.Is(err, np.ErrInvalidInput) {
			t.Fatal(err)
		}
	}
}
