package compat_test

import (
	"context"
	"testing"

	"github.com/howardsun-tw/newebpay-go"
	"github.com/howardsun-tw/newebpay-go/newebpaytest"
)

// The runner sets this module's go directive to the current toolchain, so the
// SDK runs under its defaults without changing the SDK's own minimum version.
func TestFromConsumer(t *testing.T) {
	server := newebpaytest.New()
	t.Cleanup(server.Close)
	client, err := newebpay.New(newebpay.Config{
		BaseURL: server.URL, MerchantID: newebpaytest.MerchantID, HashKey: newebpaytest.HashKey, HashIV: newebpaytest.HashIV,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.MPGForm(newebpay.MPGRequest{MerchantOrderNo: "o1", Amount: 100, ItemDesc: "x"}); err != nil {
		t.Fatal(err)
	}
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "o1", TradeNo: "T1", Amount: 100, PaymentType: "CREDIT", TradeStatus: "1"})
	if _, err := client.Refund(context.Background(), newebpay.CardRequest{MerchantOrderNo: "o1", Amount: 100}); err != nil {
		t.Fatal(err)
	}
	server.PutPeriod(newebpaytest.Period{MerchantOrderNo: "s1", PeriodNo: "P1", Amount: 100, Type: "M", Point: "01", Times: 12, Status: "1"})
	if _, err := client.QueryPeriod(context.Background(), newebpay.PeriodRef{MerchantOrderNo: "s1", PeriodNo: "P1"}); err != nil {
		t.Fatal(err)
	}
}
