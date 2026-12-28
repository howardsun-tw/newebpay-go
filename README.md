# NewebPay Go SDK

An unofficial Go client for [NewebPay](https://www.newebpay.com/website/Page/content/download_api)
(藍新金流). It covers both API manuals on that page: 線上交易─幕前支付 (NDNF-1.2.6) and
信用卡定期定額 (NDNP-1.0.9). See [API coverage](docs/api-coverage.md) for the details and for
what has not been tested against NewebPay.

Not affiliated with or endorsed by 藍新科技.

```
go get github.com/howardsun-tw/newebpay-go
```

Requires Go 1.23 or later. No dependencies outside the standard library.

## Getting started

```go
client, err := newebpay.New(newebpay.Config{
    Environment: newebpay.Testing, // or newebpay.Production; there is no default
    MerchantID:  "MS…",
    HashKey:     os.Getenv("NEWEBPAY_HASH_KEY"), // 32 bytes
    HashIV:      os.Getenv("NEWEBPAY_HASH_IV"),  // 16 bytes
})
```

One client serves both manuals: they share the host, the store and the keys.

| Method | NewebPay API |
| --- | --- |
| `MPGForm` | MPG 交易 NPA-F01 (browser form) |
| `QueryTrade` | 單筆交易查詢 NPA-B02 |
| `CancelAuthorization` | 取消授權 NPA-B01 |
| `Capture`, `Refund`, `CancelCapture`, `CancelRefund` | 請退款／取消請退款 NPA-B031–B034 |
| `RefundWallet` | 電子錢包退款 NPA-B06 |
| `RefundBNPL`, `CaptureBNPL` | BNPL 退款 NPA-B07, 請款 NPA-B62 |
| `PeriodForm` | 建立委託 NPA-B05 (browser form) |
| `AlterPeriodStatus`, `AlterPeriod`, `QueryPeriod` | 修改／查詢委託 NPA-B051–B053 |
| `ReadCallback`, `ParseTradeCallback`, `ParsePeriodCallback` | NotifyURL, ReturnURL, CustomerURL |

## Experimental card agreements (testing only)

Use a client with `Environment: newebpay.Testing` and test credentials. Production
and alternative hosts are rejected. This flow has only been tested locally.
See [wire assumptions](docs/api-coverage.md#experimental-card-agreements).

1. Call `TokenCheckoutForm` with a positive initial amount, a unique order number,
   a stable payer ID in `TokenTerm`, and distinct notification and return URLs.
   Save the request with the order and submit the signed form in the payer’s browser.
2. Pass the callback form and the stored request to `ParseTokenCallback`. Deduplicate
   by trade number. Store the returned `TokenValue` securely with the original
   `TokenTerm`. Never log the callback, binding, or charge request.
3. Call `ChargeToken` with that pair, a new order number, the amount, description,
   payer email and cardholder name. A successful response indicates authorization.
   If the outcome is unknown, query the order before attempting another payment.

The standard MPG `TokenTerm` option only remembers a card at checkout.
Zero-amount verification, token status queries and unbinding are unverified
and unsupported.

## Three rules

**1. The payment page opens from the payer's browser.** `MPGForm` and `PeriodForm` return
a signed form and make no request. NewebPay refuses iframes, proxies and server-side posts
(`MPG02005`). The timestamp is valid for 120 seconds, so build the form when the payer is
ready.

```go
form, err := client.MPGForm(newebpay.MPGRequest{
    MerchantOrderNo: "order_1", // letters, digits and "_" only
    Amount:          1000,
    ItemDesc:        "Plan",
    Methods:         newebpay.PaymentMethods{Credit: true, ApplePay: true},
    NotifyURL:       "https://shop.example/newebpay/notify",
    ReturnURL:       "https://shop.example/newebpay/return", // must differ
})
form.WriteHTML(w) // a self-submitting page, or send form as JSON to a frontend
```

**2. `SUCCESS` does not mean paid.** NewebPay also sends it when it issues an ATM account or
store code, and when a BNPL payment waits for manual review. Use `Paid()`:

```go
func notify(w http.ResponseWriter, r *http.Request) {
    form, err := newebpay.ReadCallback(r)
    if err != nil {
        http.Error(w, "unreadable", http.StatusBadRequest)
        return
    }
    result, err := client.ParseTradeCallback(form) // checks TradeSha
    if err != nil {
        // ErrInvalidSignature: forged, or the wrong keys.
        // ErrMalformed: authentic but unreadable; keep the raw form.
        http.Error(w, "rejected", http.StatusBadRequest)
        return
    }
    // Idempotent per result.TradeNo. Compare result.Amount with your order.
    if err := store(result, result.Paid()); err != nil {
        http.Error(w, "try again", http.StatusServiceUnavailable)
        return
    }
    w.WriteHeader(http.StatusOK) // anything else is sent again, up to 3 times
}
```

`Paid()` is always false for 超商取貨 (CVSCOM), whose callback carries no payment time. Use
`QueryTrade` there. Act on NotifyURL; ReturnURL is lost when the payer closes the browser.

**3. Nothing is retried, and an unknown outcome is not a failure.** NewebPay has no
idempotency key. A timeout, a dropped connection, a non-200 status, an unreadable answer or
an unknown code returns `ErrUnknownOutcome`: the refund may have gone through.

```go
_, err := client.Refund(ctx, newebpay.CardRequest{MerchantOrderNo: "order_1", Amount: 300})
if newebpay.IsUnknownOutcome(err) {
    trade, qErr := client.QueryTrade(ctx, newebpay.QueryTradeRequest{
        MerchantOrderNo: "order_1", Amount: 1000, // the order amount
    })
    // Compare trade.BackBalance with the balance you stored before the refund.
}
```

## Periodic payments

```go
form, err := client.PeriodForm(newebpay.PeriodRequest{
    MerchantOrderNo: "sub_1", ProductDesc: "月費方案", Amount: 990,
    Type: newebpay.PeriodMonthly, Point: "05", Times: 12,
    Start:      newebpay.StartChargeNow,
    PayerEmail: "payer@example.com",
    NotifyURL:  "https://shop.example/newebpay/period",
})
```

The same NotifyURL receives the sign-up and every charge. `ParsePeriodCallback` tells them
apart: `Created`, `Charge` (check `ClaimsCharged()`) or `CardUpdate`. Store
`Created.PeriodNo`; every later call needs it.

- With `StartTenDollarCheck` the sign-up callback also has a `TradeNo`, for the TWD 10
  authorisation that NewebPay cancels. It is not a payment.
- A failed charge does not end the mandate. NewebPay continues with the next period.
- These callbacks are encrypted but not signed, so `ClaimsCharged()` is a claim and not proof.
  Compare the amount with your own record, look the charge up at NewebPay, and put an
  unguessable token in each NotifyURL.
- Every `ParsePeriodCallback` failure is the same `ErrInvalidSignature`. Answer all of them the
  same way, or the endpoint becomes a padding oracle that lets callbacks be forged. The reason
  goes to `Config.Logf`.

## Errors

Every failure is a `*newebpay.Error` with `Op`, `Kind`, NewebPay's `Code` and `Message`, and
the HTTP status. Test the kind with `errors.Is`:

| Sentinel | Meaning |
| --- | --- |
| `ErrUnknownOutcome` | May have applied. Query first. |
| `ErrTransactionState` | The trade or mandate does not allow it now. After an unknown outcome, often a sign that the first request applied. |
| `ErrNotFound` | No such trade or mandate. |
| `ErrRateLimited` | Locked for one or four hours; see `RetryAfter(err)`. |
| `ErrUnauthorized` | Store, keys, IP or permission refused. |
| `ErrInvalidRequest` | NewebPay refused the parameters. |
| `ErrInvalidInput` | The SDK refused the parameters. Nothing was sent. |
| `ErrDeclined` | The payment was refused. |
| `ErrInvalidSignature` | The callback or answer was not made with your keys. |
| `ErrMalformed` | An authentic callback the SDK cannot read. |

`LookupCode(code)` returns the manual's description of all 181 documented codes. The live API
does not always follow the manual, so log `Message` too.

Querying orders that do not exist locks the store's queries for four hours (`TRA10071`). Do
not poll for an order whose payer may never have opened the payment page.

## Testing your integration

`newebpaytest` is a fake server that keeps trades and mandates, checks your signatures and
signs callbacks. `Queue` replaces an answer; `Response{Apply: true, Hang: true}` is a refund
that went through while your request timed out.
