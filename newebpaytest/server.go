// Package newebpaytest provides a programmable fake of the NewebPay API.
//
// It is a real httptest.Server that keeps trades and mandates, checks the
// signatures a client sends, and signs its answers and callbacks. It does not
// import the SDK and has its own cipher code, so a mistake in one is not
// hidden by the same mistake in the other.
package newebpaytest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// Credentials of the fake store. They are not real.
const (
	MerchantID = "MS000000001"
	HashKey    = "newebpaytest-hash-key-32-bytes!!"
	HashIV     = "newebpaytest-iv!"
)

// Endpoint paths, for [Server.Queue] and [Request.Path].
const (
	PathQuery        = "/API/QueryTradeInfo"
	PathCancel       = "/API/CreditCard/Cancel"
	PathClose        = "/API/CreditCard/Close"
	PathWalletRefund = "/API/EWallet/refund"
	PathBNPLRefund   = "/API/Bnpl/refund"
	PathBNPLSettle   = "/API/Bnpl/settle"
	PathAlterStatus  = "/MPG/period/AlterStatus"
	PathAlterAmount  = "/MPG/period/AlterAmt"
	PathPeriodQuery  = "/MPG/period/query"
)

// Trade is one stored trade. Zero codes read as "0".
type Trade struct {
	MerchantOrderNo string
	TradeNo         string
	Amount          int64
	PaymentType     string
	TradeStatus     string
	CloseStatus     string
	BackStatus      string
	BackBalance     int64
	// Extra adds or replaces parameters in the answer to a query. They are not
	// part of the signature.
	Extra map[string]any
}

// Period is one stored mandate. Status is NewebPay's code: "1" active, "3"
// terminated, "5" suspended.
type Period struct {
	MerchantOrderNo string
	PeriodNo        string
	Amount          int64
	Type            string
	Point           string
	Times           int
	AlreadyTimes    int
	Status          string
}

// Request is one request the fake received.
type Request struct {
	Path   string
	Header http.Header
	Form   url.Values
	// Params is the decrypted PostData_ or EncryptData_, or Form itself for a
	// trade query.
	Params map[string]string
}

// Response replaces the default answer of one request.
type Response struct {
	StatusCode int // default 200
	Header     http.Header
	Body       string
	// Apply lets the request change the fake's state before Body is written:
	// NewebPay did the work and the caller did not hear about it.
	Apply bool
	// Hang drops the connection without an answer, once the client leaves or
	// the server closes.
	Hang bool
}

// Server is the fake. Its methods are safe for concurrent use.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	trades   map[string]*Trade
	periods  map[string]*Period
	queued   map[string][]Response
	requests []Request

	closed    chan struct{}
	closeOnce sync.Once
}

// New starts a fake. Close it when done.
func New() *Server {
	s := &Server{
		trades: map[string]*Trade{}, periods: map[string]*Period{},
		queued: map[string][]Response{}, closed: make(chan struct{}),
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Close releases hanging requests and stops the server.
func (s *Server) Close() {
	s.closeOnce.Do(func() { close(s.closed) })
	s.Server.Close()
}

// PutTrade stores a trade, replacing one with the same order number.
func (s *Server) PutTrade(trade Trade) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, code := range []*string{&trade.TradeStatus, &trade.CloseStatus, &trade.BackStatus} {
		if *code == "" {
			*code = "0"
		}
	}
	if trade.BackBalance == 0 {
		trade.BackBalance = trade.Amount
	}
	s.trades[trade.MerchantOrderNo] = &trade
}

// Trade returns a stored trade.
func (s *Server) Trade(orderNo string) (Trade, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if trade, ok := s.trades[orderNo]; ok {
		return *trade, true
	}
	return Trade{}, false
}

// PutPeriod stores a mandate.
func (s *Server) PutPeriod(period Period) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.periods[period.PeriodNo] = &period
}

// Period returns a stored mandate.
func (s *Server) Period(periodNo string) (Period, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if period, ok := s.periods[periodNo]; ok {
		return *period, true
	}
	return Period{}, false
}

// Queue replaces the next answers of one endpoint, in order.
func (s *Server) Queue(path string, responses ...Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queued[path] = append(s.queued[path], responses...)
}

// Reject queues one refusal in the format the endpoint uses for refusals.
func (s *Server) Reject(path, code, message string) {
	s.Queue(path, Response{Body: refusal(path, code, message)})
}

// Requests returns every request so far, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// TradeCallback signs an MPG callback in the JSON format.
func TradeCallback(status, message string, result map[string]any) url.Values {
	info := Encrypt(encodeJSON(map[string]any{"Status": status, "Message": message, "Result": result}))
	return url.Values{
		"Status": {status}, "MerchantID": {MerchantID}, "Version": {"2.3"},
		"TradeInfo": {info}, "TradeSha": {hash(info)},
	}
}

// PeriodCallback encrypts a periodic payment callback in the JSON format.
func PeriodCallback(status, message string, result map[string]any) url.Values {
	return url.Values{"Period": {Encrypt(encodeJSON(map[string]any{"Status": status, "Message": message, "Result": result}))}}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	path := r.URL.Path
	params, code := open(path, r.PostForm)

	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: path, Header: r.Header.Clone(), Form: r.PostForm, Params: params})
	var override *Response
	if queue := s.queued[path]; len(queue) > 0 {
		override, s.queued[path] = &queue[0], queue[1:]
	}
	body := ""
	if override == nil || override.Apply {
		if code != "" {
			body = refusal(path, code, "signature")
		} else {
			body = s.answer(path, params)
		}
	}
	s.mu.Unlock()

	switch {
	case override != nil && override.Hang:
		select {
		case <-r.Context().Done():
		case <-s.closed:
		}
		panic(http.ErrAbortHandler)
	case override != nil:
		for name, values := range override.Header {
			w.Header()[name] = values
		}
		if override.StatusCode != 0 {
			w.WriteHeader(override.StatusCode)
		}
		body = override.Body
	case body == "":
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write([]byte(body))
}

// open verifies and decrypts one request. A non-empty code is the refusal.
func open(path string, form url.Values) (map[string]string, string) {
	params := map[string]string{}
	switch {
	case path == PathQuery:
		for name := range form {
			params[name] = form.Get(name)
		}
		signed := "IV=" + HashIV + "&Amt=" + params["Amt"] + "&MerchantID=" + params["MerchantID"] +
			"&MerchantOrderNo=" + params["MerchantOrderNo"] + "&Key=" + HashKey
		if params["CheckValue"] != digest(signed) {
			return params, "TRA10054"
		}
	case form.Has("EncryptData_"):
		if form.Get("HashData_") != hash(form.Get("EncryptData_")) {
			return params, "4103"
		}
		plain, err := Decrypt(form.Get("EncryptData_"))
		if err != nil {
			return params, "4104"
		}
		var object map[string]any
		decoder := json.NewDecoder(strings.NewReader(plain))
		decoder.UseNumber()
		if decoder.Decode(&object) != nil {
			return params, "4104"
		}
		for name, value := range object {
			params[name] = fmt.Sprint(value)
		}
	default:
		plain, err := Decrypt(form.Get("PostData_"))
		if err != nil {
			return params, "TRA10008"
		}
		values, err := url.ParseQuery(plain)
		if err != nil {
			return params, "TRA10008"
		}
		for name := range values {
			params[name] = values.Get(name)
		}
	}
	return params, ""
}

func (s *Server) answer(path string, p map[string]string) string {
	switch path {
	case PathAlterStatus, PathAlterAmount, PathPeriodQuery:
		return s.answerPeriod(path, p)
	case PathQuery, PathCancel, PathClose, PathWalletRefund, PathBNPLRefund, PathBNPLSettle:
		return s.answerTrade(path, p)
	}
	return ""
}

func (s *Server) answerTrade(path string, p map[string]string) string {
	trade := s.trades[p["MerchantOrderNo"]]
	if p["IndexType"] == "2" {
		trade = nil
		for _, candidate := range s.trades {
			if candidate.TradeNo == p["TradeNo"] {
				trade = candidate
			}
		}
	}
	if trade == nil {
		if strings.HasPrefix(path, "/API/EWallet") || strings.HasPrefix(path, "/API/Bnpl") {
			return refusal(path, "1103", "查無訂單資料")
		}
		return refusal(path, "TRA10021", "查無該筆交易")
	}
	amount, _ := strconv.ParseInt(p["Amt"]+p["Amount"], 10, 64)
	signed := func(extra map[string]any) string {
		result := map[string]any{
			"MerchantID": MerchantID, "MerchantOrderNo": trade.MerchantOrderNo, "TradeNo": trade.TradeNo, "Amt": trade.Amount,
			"CheckCode": digest(fmt.Sprintf("HashIV=%s&Amt=%d&MerchantID=%s&MerchantOrderNo=%s&TradeNo=%s&HashKey=%s",
				HashIV, trade.Amount, MerchantID, trade.MerchantOrderNo, trade.TradeNo, HashKey)),
		}
		for name, value := range extra {
			result[name] = value
		}
		return encodeJSON(map[string]any{"Status": "SUCCESS", "Message": "成功", "Result": result})
	}
	sealed := func(status string, data map[string]any) string {
		data["MerchantOrderNo"], data["TradeNo"] = trade.MerchantOrderNo, trade.TradeNo
		encrypted := Encrypt(encodeJSON(data))
		return encodeJSON(map[string]any{"Status": status, "Message": "成功", "EncryptData": encrypted, "HashData": hash(encrypted), "UID": MerchantID, "Version": "1.0"})
	}

	switch path {
	case PathQuery:
		answer := map[string]any{
			"TradeStatus": trade.TradeStatus, "PaymentType": trade.PaymentType, "CloseStatus": trade.CloseStatus,
			"BackStatus": trade.BackStatus, "BackBalance": strconv.FormatInt(trade.BackBalance, 10),
			"CloseAmt": nil, "CreateTime": "2026-12-28 10:00:00", "PayTime": "2026-12-28 10:01:00", "FundTime": "0000-00-00",
		}
		for name, value := range trade.Extra {
			answer[name] = value
		}
		return signed(answer)
	case PathCancel:
		if amount != trade.Amount {
			return refusal(path, "TRA10050", "金額不符")
		}
		if trade.TradeStatus != "1" || trade.CloseStatus != "0" {
			return refusal(path, "TRA10047", "該交易不為授權成功狀態，不可放棄授權")
		}
		trade.TradeStatus = "3"
		return signed(nil)
	case PathClose:
		undo := p["Cancel"] == "1"
		if p["CloseType"] == "1" {
			switch {
			case undo && trade.CloseStatus == "1":
				trade.CloseStatus = "0"
			case !undo && trade.CloseStatus == "0":
				trade.CloseStatus = "1"
			default:
				return refusal(path, "TRA10027", "此訂單已申請過請款")
			}
		} else {
			switch {
			case undo && trade.BackStatus == "1":
				trade.BackStatus, trade.BackBalance = "0", trade.BackBalance+amount
			case !undo && amount <= trade.BackBalance:
				trade.BackStatus, trade.BackBalance = "1", trade.BackBalance-amount
			default:
				return refusal(path, "TRA10036", "已超過剩餘可退款金額，請確認")
			}
		}
		return encodeJSON(map[string]any{"Status": "SUCCESS", "Message": "成功", "Result": map[string]any{
			"MerchantID": MerchantID, "MerchantOrderNo": trade.MerchantOrderNo, "TradeNo": trade.TradeNo, "Amt": amount,
		}})
	case PathBNPLSettle:
		trade.CloseStatus = "1"
		return sealed("SUCCESS", map[string]any{"Amount": amount, "CloseDate": "2026-12-28 10:02:00"})
	default:
		if amount > trade.BackBalance {
			return refusal(path, "1105", "可退金額不足")
		}
		trade.BackStatus, trade.BackBalance = "3", trade.BackBalance-amount
		data := map[string]any{"RefundAmount": strconv.FormatInt(amount, 10), "RefundDate": "2026-12-28 10:02:00"}
		if path == PathWalletRefund {
			return sealed("1000", data)
		}
		data["RefundType"] = "refund"
		return sealed("SUCCESS", data)
	}
}

func (s *Server) answerPeriod(path string, p map[string]string) string {
	period := s.periods[p["PeriodNo"]]
	if period == nil || period.MerchantOrderNo != p["MerOrderNo"] {
		return refusal(path, "PER10067", "查無委託單資料")
	}
	result := map[string]any{"PeriodNo": period.PeriodNo}
	switch path {
	case PathPeriodQuery:
		// The live API spells the envelope in lower case here.
		result["MerchantID"], result["MerchantOrderNo"] = MerchantID, period.MerchantOrderNo
		result["PeriodAmt"], result["PeriodType"], result["PeriodPoint"] = period.Amount, period.Type, period.Point
		result["TotalTimes"], result["AlreadyTimes"] = strconv.Itoa(period.Times), strconv.Itoa(period.AlreadyTimes)
		result["CreateDate"], result["NextAuthDate"] = "2026-12-01", "2027-01-05"
		status, _ := strconv.Atoi(period.Status)
		result["Status"] = status
		return encodeJSON(map[string]any{"Period": Encrypt(encodeJSON(map[string]any{"status": "SUCCESS", "message": "查詢成功", "result": result}))})
	case PathAlterStatus:
		if period.Status == "3" {
			return refusal(path, "PER10064", "該定期定額委託單為終止狀態，無法啟用")
		}
		period.Status = map[string]string{"suspend": "5", "terminate": "3", "restart": "1"}[p["AlterType"]]
		result["AlterType"] = p["AlterType"]
	case PathAlterAmount:
		if period.Status != "1" {
			return refusal(path, "PER10071", "該定期定額委託單已暫停無法修改。")
		}
		if amount, err := strconv.ParseInt(p["AlterAmt"], 10, 64); err == nil {
			period.Amount = amount
		}
		if times, err := strconv.Atoi(p["PeriodTimes"]); err == nil {
			period.Times = times
		}
		result["NewNextAmt"], result["NewNextTime"] = strconv.FormatInt(period.Amount, 10), "2027-01-05"
		result["PeriodTimes"], result["PeriodType"], result["NotifyURL"] = period.Times, nil, "-"
	}
	result["MerOrderNo"] = period.MerchantOrderNo
	return encodeJSON(map[string]any{"period": Encrypt(encodeJSON(map[string]any{"Status": "SUCCESS", "Message": "成功", "Result": result}))})
}

// refusal copies the formats the testing host used on 2026-12-28.
func refusal(path, code, message string) string {
	switch {
	case strings.HasPrefix(path, "/MPG/period"):
		return "Status=" + url.QueryEscape(code) + "&Message=" + url.QueryEscape(message)
	case strings.HasPrefix(path, "/API/EWallet"), strings.HasPrefix(path, "/API/Bnpl"):
		return encodeJSON(map[string]any{"Status": code, "Message": message, "EncryptData": "", "HashData": "", "UID": MerchantID, "Version": "1.0"})
	}
	return encodeJSON(map[string]any{"Status": code, "Message": message, "Result": []any{}})
}

func encodeJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("newebpaytest: encode: %v", err))
	}
	return string(encoded)
}

// Encrypt pads to 32-byte blocks, as NewebPay does in its answers.
func Encrypt(plain string) string {
	padding := 32 - len(plain)%32
	data := append([]byte(plain), bytes.Repeat([]byte{byte(padding)}, padding)...)
	block, err := aes.NewCipher([]byte(HashKey))
	if err != nil {
		panic(err)
	}
	cipher.NewCBCEncrypter(block, []byte(HashIV)).CryptBlocks(data, data)
	return hex.EncodeToString(data)
}

// Decrypt opens what a client sent, or a [Request] or form field a test wants
// to inspect.
func Decrypt(encoded string) (string, error) {
	data, err := hex.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", errors.New("newebpaytest: not a ciphertext")
	}
	block, err := aes.NewCipher([]byte(HashKey))
	if err != nil {
		return "", err
	}
	cipher.NewCBCDecrypter(block, []byte(HashIV)).CryptBlocks(data, data)
	padding := int(data[len(data)-1])
	if padding == 0 || padding > 32 || padding > len(data) {
		return "", errors.New("newebpaytest: wrong padding")
	}
	return string(data[:len(data)-padding]), nil
}

func digest(value string) string {
	return fmt.Sprintf("%X", sha256.Sum256([]byte(value)))
}

func hash(encrypted string) string {
	return digest("HashKey=" + HashKey + "&" + encrypted + "&HashIV=" + HashIV)
}
