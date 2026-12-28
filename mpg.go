package newebpay

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const mpgVersion = "2.3"

// Language is the language of a hosted payment page. Empty means Traditional
// Chinese.
type Language string

const (
	LanguageEnglish  Language = "en"
	LanguageChinese  Language = "zh-tw"
	LanguageJapanese Language = "jp" // MPG only
)

// PaymentMethods lists what the payer may choose. When it is the zero value,
// NewebPay offers whatever the store has enabled in its console.
type PaymentMethods struct {
	Credit     bool // CREDIT, card paid in full
	ApplePay   bool // APPLEPAY
	GooglePay  bool // ANDROIDPAY
	SamsungPay bool // SAMSUNGPAY
	CreditRed  bool // CreditRed, card reward points
	UnionPay   bool // UNIONPAY
	AmEx       bool // CREDITAE
	LinePay    bool // LINEPAY
	WebATM     bool // WEBATM, up to TWD 49,999
	ATM        bool // VACC, up to TWD 49,999
	CVS        bool // CVS code, TWD 30 to 20,000
	Barcode    bool // BARCODE, TWD 20 to 40,000
	ESunWallet bool // ESUNWALLET
	TaiwanPay  bool // TAIWANPAY, up to TWD 49,999
	BitoPro    bool // BITOPRO, TWD 100 to 49,999
	TWQR       bool // TWQR
	WeChatPay  bool // EZPWECHAT
	Alipay     bool // EZPALIPAY

	// Installments is InstFlag: 3, 6, 8, 12, 18, 24 or 30, or 1 alone for
	// every term.
	Installments []int
	// CVSCOM is store pickup: 1 without payment, 2 with payment, 3 both.
	CVSCOM int
	// AFTEE is 1 for a single payment, 2 to add installments.
	AFTEE int
	// AFTEEInstallments is AFTEE_Inst: 3 to 24 in steps of 3, or 1 alone for
	// every term. It needs AFTEE 2.
	AFTEEInstallments []int
	// OPPAY (大哥付你分期) is 1 when the payer bears the fee, 2 when the store
	// does.
	OPPAY int
}

// OrderItem is one line of OrderDetail.
type OrderItem struct {
	Name string // at most 20 characters
	// Amount may be negative for a discount.
	Amount int64
	// Type is 1 goods, 2 ticket, 3 stored value, 4 discount.
	Type int
	// No is unique within the order.
	No string

	// LINE Pay bonus point campaign. Set Amount or Quantity, not both.
	LinePayActiveCode     string
	LinePayActiveAmount   int
	LinePayActiveQuantity int
}

// NationalTravelCard marks a 國民旅遊卡 payment. All three fields are needed.
type NationalTravelCard struct {
	Locate    string // area code, for example "001" for Taipei
	StartDate string // YYYY-MM-DD
	EndDate   string // YYYY-MM-DD
}

// MPGRequest is one checkout on the hosted payment page (NPA-F01).
type MPGRequest struct {
	// MerchantOrderNo is unique per store: 1 to 30 letters, digits or "_".
	MerchantOrderNo string
	Amount          int64 // TWD
	ItemDesc        string

	Methods PaymentMethods

	// NotifyURL receives the result in the background. Treat it as the only
	// reliable signal. It must differ from ReturnURL.
	NotifyURL string
	// ReturnURL receives the payer after an instant payment, as a form post.
	ReturnURL string
	// CustomerURL receives the payer after a payment code was issued.
	CustomerURL string
	// ClientBackURL is the target of the page's back button.
	ClientBackURL string

	Email       string
	EmailModify *bool // default true
	Language    Language
	Comment     string // OrderComment

	// P3D forces 3-D Secure, or a passkey when the store has that service.
	P3D bool
	// TradeLimit is how long the page stays payable: 60 to 900 seconds.
	TradeLimit time.Duration
	// ExpireDate (YYYYMMDD) and ExpireTime (HHMMSS) bound ATM and convenience
	// store payments, in Taiwan time. The default is seven days.
	ExpireDate string
	ExpireTime string

	// Items is required with AFTEE and OPPAY. The amounts must add up to
	// Amount.
	Items []OrderItem

	// TokenTerm identifies the payer so NewebPay can remember their card: up
	// to 20 letters, digits or ". _ @ -".
	TokenTerm string
	// TokenTermDemand selects what a returning payer types: 1 expiry and CVC,
	// 2 expiry, 3 CVC, 4 neither.
	TokenTermDemand int

	// BankTypes limits WebATM and ATM to BOT, HNCB or KGI (KGI is ATM only).
	BankTypes []string
	// SourceType, SourceBankID and SourceAccountNo restrict the paying account
	// (智慧 ATM2.0).
	SourceType      int
	SourceBankID    string
	SourceAccountNo string

	// LgsType is B2C or C2C, for CVSCOM.
	LgsType string
	// AlwaysShowQRCode is WalletDisplayMode 1.
	AlwaysShowQRCode bool
	// TWQRLifetime is 1 second to 31 days. The default is 300 seconds.
	TWQRLifetime time.Duration
	// ImageURL is the picture LINE Pay shows.
	ImageURL string
	// BNPLCapture is 1 for automatic capture, 2 for manual.
	BNPLCapture int
	// AFTEEExpireTime closes the AFTEE page, 1 to 24 hours from now.
	AFTEEExpireTime time.Time

	TravelCard *NationalTravelCard
}

// MPGForm builds the signed form that opens NewebPay's payment page. It
// performs no I/O.
func (c *Client) MPGForm(req MPGRequest) (*Form, error) {
	return c.mpgForm("MPGForm", req, false)
}

func (c *Client) mpgForm(op string, req MPGRequest, agreement bool) (*Form, error) {
	if err := req.validate(op); err != nil {
		return nil, err
	}
	p := params{url.Values{}}
	p.text("MerchantID", c.cfg.MerchantID)
	p.text("RespondType", "JSON")
	p.text("TimeStamp", c.timestamp())
	version := mpgVersion
	if agreement {
		version = agreementVersion
		p.flag("CREDITAGREEMENT", true)
		p.text("UseFor", "2")
	}
	p.text("Version", version)
	p.text("MerchantOrderNo", req.MerchantOrderNo)
	p.text("Amt", amountText(req.Amount))
	p.text("ItemDesc", req.ItemDesc)
	p.text("LangType", string(req.Language))
	p.text("NotifyURL", req.NotifyURL)
	p.text("ReturnURL", req.ReturnURL)
	p.text("CustomerURL", req.CustomerURL)
	p.text("ClientBackURL", req.ClientBackURL)
	p.text("Email", req.Email)
	p.optional("EmailModify", req.EmailModify, "1", "0")
	p.text("OrderComment", req.Comment)
	p.flag("P3D", req.P3D)
	p.number("TradeLimit", int(req.TradeLimit/time.Second))
	p.text("ExpireDate", req.ExpireDate)
	p.text("ExpireTime", req.ExpireTime)
	p.text("TokenTerm", req.TokenTerm)
	p.number("TokenTermDemand", req.TokenTermDemand)
	p.text("BankType", strings.Join(req.BankTypes, ","))
	p.number("SourceType", req.SourceType)
	p.text("SourceBankId", req.SourceBankID)
	p.text("SourceAccountNo", req.SourceAccountNo)
	p.text("LgsType", req.LgsType)
	p.flag("WalletDisplayMode", req.AlwaysShowQRCode)
	p.number("TWQR_LifeTime", int(req.TWQRLifetime/time.Second))
	p.text("ImageUrl", req.ImageURL)
	p.number("BNPL_Capture", req.BNPLCapture)
	if !req.AFTEEExpireTime.IsZero() {
		p.text("AFTEE_ExpireTime", req.AFTEEExpireTime.In(taipei).Format("2006-01-02 15:04:05"))
	}
	if card := req.TravelCard; card != nil {
		p.flag("NTCB", true)
		p.text("NTCBLocate", card.Locate)
		p.text("NTCBStartDate", card.StartDate)
		p.text("NTCBEndDate", card.EndDate)
	}
	req.Methods.add(p)
	if len(req.Items) > 0 {
		detail, err := orderDetail(req.Items)
		if err != nil {
			return nil, &Error{Op: op, Kind: KindInvalidInput, Field: "Items", Err: err}
		}
		p.text("OrderDetail", detail)
	}

	tradeInfo := c.encrypt(p.Encode())
	return &Form{
		Action: c.cfg.BaseURL + "/MPG/mpg_gateway",
		Fields: []FormField{
			{"MerchantID", c.cfg.MerchantID},
			{"TradeInfo", tradeInfo},
			{"TradeSha", c.hashData(tradeInfo)},
			{"Version", version},
			{"EncryptType", "0"},
		},
	}, nil
}

func (m PaymentMethods) add(p params) {
	p.flag("CREDIT", m.Credit)
	p.flag("APPLEPAY", m.ApplePay)
	p.flag("ANDROIDPAY", m.GooglePay)
	p.flag("SAMSUNGPAY", m.SamsungPay)
	p.flag("CreditRed", m.CreditRed)
	p.flag("UNIONPAY", m.UnionPay)
	p.flag("CREDITAE", m.AmEx)
	p.flag("LINEPAY", m.LinePay)
	p.flag("WEBATM", m.WebATM)
	p.flag("VACC", m.ATM)
	p.flag("CVS", m.CVS)
	p.flag("BARCODE", m.Barcode)
	p.flag("ESUNWALLET", m.ESunWallet)
	p.flag("TAIWANPAY", m.TaiwanPay)
	p.flag("BITOPRO", m.BitoPro)
	p.flag("TWQR", m.TWQR)
	p.flag("EZPWECHAT", m.WeChatPay)
	p.flag("EZPALIPAY", m.Alipay)
	p.text("InstFlag", joinInts(m.Installments))
	p.number("CVSCOM", m.CVSCOM)
	p.number("AFTEE", m.AFTEE)
	// NDNF-1.2.6 prints this name as "AFTEE_ Inst", with a space.
	p.text("AFTEE_Inst", joinInts(m.AFTEEInstallments))
	p.number("OPPAY", m.OPPAY)
}

func (req MPGRequest) validate(op string) error {
	c := &checker{op: op}
	c.orderNo("MerchantOrderNo", req.MerchantOrderNo)
	c.amount("Amount", req.Amount, maxAmount)
	c.required("ItemDesc", req.ItemDesc, 50)
	if strings.ContainsAny(req.ItemDesc, "\r\n") {
		c.fail("ItemDesc", "must not contain line breaks")
	}
	c.callbackURL("NotifyURL", req.NotifyURL, 200)
	c.callbackURL("ReturnURL", req.ReturnURL, 200)
	if req.NotifyURL != "" && req.NotifyURL == req.ReturnURL {
		c.fail("ReturnURL", "must differ from NotifyURL, or one payment arrives as two results")
	}
	c.url("CustomerURL", req.CustomerURL, 200)
	c.url("ClientBackURL", req.ClientBackURL, 200)
	c.url("ImageURL", req.ImageURL, 200)
	c.length("Email", req.Email, 50)
	c.length("Comment", req.Comment, 300)
	if req.TradeLimit != 0 && (req.TradeLimit < time.Minute || req.TradeLimit > 15*time.Minute) {
		c.fail("TradeLimit", "must be 60 to 900 seconds")
	}
	if req.TWQRLifetime != 0 && (req.TWQRLifetime < time.Second || req.TWQRLifetime > 31*24*time.Hour) {
		c.fail("TWQRLifetime", "must be 1 second to 31 days")
	}
	c.layout("ExpireDate", req.ExpireDate, "20060102", "20261231")
	c.layout("ExpireTime", req.ExpireTime, "150405", "235959")

	c.tokenTerm(req.TokenTerm)
	c.between("TokenTermDemand", req.TokenTermDemand, 0, 4)
	for _, bank := range req.BankTypes {
		if !slices.Contains([]string{"BOT", "HNCB", "KGI"}, bank) {
			c.fail("BankTypes", "must be BOT, HNCB or KGI")
		}
	}
	c.between("SourceType", req.SourceType, 0, 4)
	if (req.SourceType == 1 || req.SourceType == 3) && (req.SourceBankID == "" || req.SourceAccountNo == "") {
		c.fail("SourceType", "1 and 3 need SourceBankID and SourceAccountNo")
	}
	c.length("SourceBankID", req.SourceBankID, 3)
	c.length("SourceAccountNo", req.SourceAccountNo, 16)
	if req.LgsType != "" && req.LgsType != "B2C" && req.LgsType != "C2C" {
		c.fail("LgsType", "must be B2C or C2C")
	}
	c.between("BNPLCapture", req.BNPLCapture, 0, 2)
	if card := req.TravelCard; card != nil {
		// NewebPay silently treats an incomplete one as an ordinary payment.
		if len(card.Locate) != 3 || card.StartDate == "" || card.EndDate == "" {
			c.fail("TravelCard", "needs a three-digit Locate, StartDate and EndDate")
		}
		c.layout("TravelCard", card.StartDate, "2006-01-02", "2026-12-31")
		c.layout("TravelCard", card.EndDate, "2006-01-02", "2026-12-31")
	}

	m := req.Methods
	c.terms("Methods.Installments", m.Installments, []int{3, 6, 8, 12, 18, 24, 30})
	c.terms("Methods.AFTEEInstallments", m.AFTEEInstallments, []int{3, 6, 9, 12, 15, 18, 21, 24})
	if len(m.AFTEEInstallments) > 0 && m.AFTEE != 2 {
		c.fail("Methods.AFTEEInstallments", "needs AFTEE 2")
	}
	c.between("Methods.CVSCOM", m.CVSCOM, 0, 3)
	c.between("Methods.AFTEE", m.AFTEE, 0, 2)
	c.between("Methods.OPPAY", m.OPPAY, 0, 2)
	if len(req.Items) == 0 && (m.AFTEE != 0 || m.OPPAY != 0) {
		c.fail("Items", "is required with AFTEE and OPPAY")
	}
	c.items(req.Items, req.Amount)
	return c.err
}

func (c *checker) terms(field string, terms, allowed []int) {
	for _, term := range terms {
		if term == 1 && len(terms) == 1 {
			return
		}
		if !slices.Contains(allowed, term) {
			c.fail(field, "must be 1 alone or terms from "+joinInts(allowed))
		}
	}
}

func (c *checker) items(items []OrderItem, amount int64) {
	if len(items) == 0 {
		return
	}
	var total int64
	seen := map[string]bool{}
	for _, item := range items {
		c.required("Items.Name", item.Name, 20)
		c.required("Items.No", item.No, 20)
		c.between("Items.Type", item.Type, 1, 4)
		if item.Amount > maxAmount || item.Amount < -maxAmount {
			c.fail("Items.Amount", "is out of range")
		}
		if seen[item.No] {
			c.fail("Items.No", "must be unique within the order")
		}
		seen[item.No] = true
		if item.LinePayActiveCode != "" && (item.LinePayActiveAmount > 0) == (item.LinePayActiveQuantity > 0) {
			c.fail("Items.LinePayActiveCode", "needs either LinePayActiveAmount or LinePayActiveQuantity")
		}
		total += item.Amount
	}
	if total != amount {
		c.fail("Items", "must add up to Amount")
	}
}

func orderDetail(items []OrderItem) (string, error) {
	type wire struct {
		Name     string `json:"ItemName"`
		Amount   int64  `json:"ItemAmt"`
		Type     int    `json:"ItemType"`
		No       string `json:"ItemOrderNo"`
		Code     string `json:"LinepayActiveCode,omitempty"`
		Active   int    `json:"LinepayActiveAmount,omitempty"`
		Quantity int    `json:"LinepayActiveQuantity,omitempty"`
	}
	out := make([]wire, len(items))
	for i, item := range items {
		out[i] = wire{item.Name, item.Amount, item.Type, item.No, item.LinePayActiveCode, item.LinePayActiveAmount, item.LinePayActiveQuantity}
	}
	encoded, err := json.Marshal(out)
	return string(encoded), err
}

func joinInts(values []int) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = strconv.Itoa(value)
	}
	return strings.Join(parts, ",")
}

func (c *checker) tokenTerm(term string) {
	if len(term) > 20 || strings.ContainsFunc(term, func(r rune) bool {
		return !isAlnum(r) && !strings.ContainsRune("._@-", r)
	}) {
		c.fail("TokenTerm", `must be at most 20 letters, digits or ". _ @ -"`)
	}
}
