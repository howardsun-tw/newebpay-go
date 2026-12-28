# API coverage

Sources, downloaded 2026-12-28 from
[NewebPay's API page](https://www.newebpay.com/website/Page/content/download_api):

| Manual | Date | SHA-256 |
| --- | --- | --- |
| 線上交易─幕前支付技術串接手冊 NDNF-1.2.6 | 2026-10-01 | `e6c9e2ebba00bb492762b4789ca77aab77a5039b83be2c40cc0bd7cb9dbad376` |
| 信用卡定期定額串接技術手冊 NDNP-1.0.9 | 2026-11-09 | `444c10dacf783708aaa09c6c050c86ad242e2bc5910a5e753b02485c2208c881` |

Every API in both manuals is implemented, with every request parameter except the two under
[Not implemented](#not-implemented).

## How far each part is verified

**Against the manuals' own ciphertexts** (`testdata/manual-vectors.json`): request encryption
for both manuals, TradeSha, HashData, CheckCode, and decryption of the MPG callback, the
BNPL answers and all four periodic payloads.

**Against the testing host**, 2026-12-28, with a store ID that does not exist: reachability
and the refusal format of the nine server-to-server APIs.

**Only against the local fake:** every successful server-to-server answer, all state changes,
and both payment pages. No request has been made with a real store. Before going live, run
one payment, query, refund and mandate on the testing host with your own store.

## What the testing host does differently from the manuals

| Observation | SDK |
| --- | --- |
| Periodic APIs answer an unknown store with a plain query string although `RespondType` was JSON. | Both formats are read everywhere. A plain success is not trusted. |
| They use `PER10006` for 商店資料取得失敗; the manual gives that text to `PER10001`. | `Error.Message` keeps the original text. |
| BNPL APIs use `1101` for 查無此商店代號; the manual says 退款失敗. | `1101` is an unknown outcome. |
| An empty `Result` is `[]`, not an object. | Read as empty. |
| The edge refuses curl's User-Agent with HTTP 403 and accepts Go's. | Go's default is kept. See `Config.UserAgent`. |

## Contradictions inside the manuals

- Answers are padded to 32-byte blocks, not PKCS7's 16 (NDNP 4.2 Step5). Padding of 1 to 32
  is accepted.
- `PeriodPoint` for type D is 2–999 in the request table and 2–364 in `PER10013`. The SDK
  allows 999.
- The order number is `MerOrderNo` or `MerchantOrderNo`, and other names differ in case,
  between answers. Names are read without case.
- `AFTEE_Inst` is printed as `AFTEE_ Inst`. The SDK sends it without the space; untested.
- `CloseStatus` 2 means processing for cards and completed for BNPL. Use `CaptureState()`.
- The BNPL sections print only the String format as an example and allow JSON. The SDK sends
  JSON; untested.
- The card updater (CAU) section does not say whether its body is encrypted. The SDK expects
  the same `Period` field as the other notifications; untested.

- No example shows a mandate with `PeriodTimes=NE`. Its counts are returned as text, so a value
  that is not a number does not fail a successful answer; untested.
- A charge's OrderNo is "{order}_{n}" and can pass the 30-character limit of a trade query. The
  SDK allows 36 characters there; whether NewebPay finds such a charge is untested.

## Not implemented

- `EncryptType=1` (AES/GCM). The manual gives no format for the authentication tag. A
  callback that uses it returns `ErrMalformed`.
- `RespondType=String` in requests. The SDK always asks for JSON. It reads both formats, except
  in periodic callbacks, where it accepts only JSON because they carry no signature.
