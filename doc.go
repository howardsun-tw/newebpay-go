// Package newebpay is an unofficial Go SDK for NewebPay (藍新金流).
//
// It covers the two API manuals NewebPay publishes: 線上交易─幕前支付
// (NDNF-1.2.6: MPG, trade query, card cancel/capture/refund, e-wallet refund,
// BNPL) and 信用卡定期定額 (NDNP-1.0.9: periodic payments). Requests and
// responses keep NewebPay's own vocabulary; nothing here knows about orders,
// entitlements or storage.
//
// # Two kinds of calls
//
// Checkout and periodic sign-up are browser form posts. [Client.MPGForm] and
// [Client.PeriodForm] build the signed form and perform no I/O; NewebPay
// rejects a server-side post to those pages. Every other method is a
// server-to-server request sent exactly once.
//
// # Safety rules
//
// The client never retries. NewebPay has no idempotency key, so a refund that
// timed out may have applied. That outcome is [ErrUnknownOutcome] and must be
// resolved with [Client.QueryTrade] or [Client.QueryPeriod], never by
// resending.
//
// A callback proves payment only when [TradeCallback.Paid] is true. Status
// SUCCESS alone also means "a payment code was issued" or "a BNPL payment is
// under manual review". Act on NotifyURL; ReturnURL can be lost.
//
// Times without an offset are Taiwan time (UTC+8).
package newebpay
