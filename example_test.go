package newebpay_test

import (
	"context"
	"fmt"
	"log"

	"github.com/howardsun-tw/newebpay-go"
	"github.com/howardsun-tw/newebpay-go/newebpaytest"
)

// Example shows one card payment against the fake server: open the payment
// page, read the notification, then refund part of it.
func Example() {
	server := newebpaytest.New()
	defer server.Close()

	client, err := newebpay.New(newebpay.Config{
		// Use Environment: newebpay.Testing or newebpay.Production instead.
		BaseURL:    server.URL,
		MerchantID: newebpaytest.MerchantID,
		HashKey:    newebpaytest.HashKey,
		HashIV:     newebpaytest.HashIV,
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	// 1. Render this form in the payer's browser.
	form, err := client.MPGForm(newebpay.MPGRequest{
		MerchantOrderNo: "order_1",
		Amount:          1000,
		ItemDesc:        "Plan",
		Methods:         newebpay.PaymentMethods{Credit: true},
		NotifyURL:       "https://shop.example/newebpay/notify",
		ReturnURL:       "https://shop.example/newebpay/return",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("fields:", len(form.Fields))

	// 2. NewebPay posts the result to NotifyURL. Use ReadCallback(r) for the
	// values in a handler.
	server.PutTrade(newebpaytest.Trade{MerchantOrderNo: "order_1", TradeNo: "T1", Amount: 1000, PaymentType: "CREDIT", TradeStatus: "1", CloseStatus: "3"})
	result, err := client.ParseTradeCallback(newebpaytest.TradeCallback("SUCCESS", "授權成功", map[string]any{
		"MerchantID": newebpaytest.MerchantID, "MerchantOrderNo": "order_1", "TradeNo": "T1",
		"Amt": 1000, "PaymentType": "CREDIT", "PayTime": "2026-12-28 10:00:00",
	}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("paid:", result.Paid(), result.Amount)

	// 3. Refund, then read what is left.
	if _, err := client.Refund(ctx, newebpay.CardRequest{MerchantOrderNo: "order_1", Amount: 300}); err != nil {
		log.Fatal(err)
	}
	trade, err := client.QueryTrade(ctx, newebpay.QueryTradeRequest{MerchantOrderNo: "order_1", Amount: 1000})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("refundable:", trade.BackBalance, "refund:", trade.RefundState())

	// Output:
	// fields: 5
	// paid: true 1000
	// refundable: 700 refund: queued
}
