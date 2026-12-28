package newebpay

import (
	"fmt"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/howardsun-tw/newebpay-go/internal/httpx"
)

const (
	maxAmount       = 9_999_999_999 // Int(10)
	maxPeriodAmount = 999_999       // Int(6)
)

// Bool returns a pointer to v, for optional fields whose default is not false.
func Bool(v bool) *bool { return &v }

// checker keeps the first problem found in one request.
type checker struct {
	op  string
	err error
}

func (c *checker) fail(field, problem string) {
	if c.err == nil {
		c.err = invalid(c.op, field, problem)
	}
}

// maxQueryOrderNo leaves room for the "_{n}" NewebPay appends to a 30-character
// order number for each charge of a mandate.
const maxQueryOrderNo = 36

func (c *checker) orderNo(field, value string) { c.orderNoUpTo(field, value, 30) }

func (c *checker) orderNoUpTo(field, value string, limit int) {
	ok := value != "" && len(value) <= limit
	for _, r := range value {
		ok = ok && (isAlnum(r) || r == '_')
	}
	if !ok {
		c.fail(field, fmt.Sprintf("must be 1 to %d letters, digits or underscores", limit))
	}
}

func (c *checker) amount(field string, value, limit int64) {
	if value < 1 || value > limit {
		c.fail(field, fmt.Sprintf("must be between 1 and %d", limit))
	}
}

func (c *checker) length(field, value string, limit int) {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		c.fail(field, fmt.Sprintf("must be valid UTF-8 of at most %d characters", limit))
	}
}

func (c *checker) required(field, value string, limit int) {
	if value == "" {
		c.fail(field, "is required")
	}
	c.length(field, value, limit)
}

func (c *checker) url(field, value string, limit int) {
	if value == "" {
		return
	}
	if problem := httpx.CheckHTTPURL(value); problem != "" {
		c.fail(field, problem)
		return
	}
	c.length(field, value, limit)
}

// callbackURL also enforces the ports NewebPay accepts.
func (c *checker) callbackURL(field, value string, limit int) {
	c.url(field, value, limit)
	if parsed, err := url.Parse(value); err == nil {
		if port := parsed.Port(); port != "" && port != "80" && port != "443" {
			c.fail(field, "must use port 80 or 443")
		}
	}
}

func (c *checker) layout(field, value, layout, example string) {
	if value == "" {
		return
	}
	if _, err := time.Parse(layout, value); err != nil {
		c.fail(field, "must look like "+example)
	}
}

func (c *checker) between(field string, value, low, high int) {
	if value < low || value > high {
		c.fail(field, fmt.Sprintf("must be between %d and %d", low, high))
	}
}

// params builds a request, leaving out everything the caller did not set.
type params struct{ url.Values }

func (p params) text(name, value string) {
	if value != "" {
		p.Set(name, value)
	}
}

func (p params) number(name string, value int) {
	if value != 0 {
		p.Set(name, strconv.Itoa(value))
	}
}

func (p params) flag(name string, value bool) {
	if value {
		p.Set(name, "1")
	}
}

func (p params) optional(name string, value *bool, yes, no string) {
	if value == nil {
		return
	}
	if *value {
		p.Set(name, yes)
	} else {
		p.Set(name, no)
	}
}

func amountText(value int64) string { return strconv.FormatInt(value, 10) }
