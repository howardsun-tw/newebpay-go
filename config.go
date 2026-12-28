package newebpay

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/howardsun-tw/newebpay-go/internal/httpx"
)

const defaultTimeout = 30 * time.Second

// Environment selects the NewebPay host. There is no default: an integration
// that guesses would send live requests to the wrong place.
type Environment string

const (
	Production Environment = "production" // https://core.newebpay.com
	Testing    Environment = "testing"    // https://ccore.newebpay.com
)

// Config describes one NewebPay store (商店).
type Config struct {
	// Environment fills BaseURL when it is empty.
	Environment Environment

	// BaseURL overrides the host, for example with a local fake.
	BaseURL string

	// MerchantID is the store ID (商店代號), for example "MS127874575".
	MerchantID string

	// HashKey (32 bytes) and HashIV (16 bytes) are the store's API keys. They
	// are never logged and never returned in an error.
	HashKey string
	HashIV  string

	// Timeout bounds one HTTP request. It defaults to 30 seconds. A timeout on
	// a refund does not mean the refund failed; see [ErrUnknownOutcome].
	Timeout time.Duration

	// HTTPClient is used for every request. The SDK copies it and disables
	// redirects. A custom transport must not retry requests.
	HTTPClient *http.Client

	// UserAgent replaces Go's default. NewebPay's edge refuses some values:
	// curl's was answered with HTTP 403 on 2026-12-28.
	UserAgent string

	// Now supplies the clock for TimeStamp, which NewebPay accepts within 120
	// seconds of its own.
	Now func() time.Time

	// Logf receives one line per request: path, HTTP status, outcome and
	// duration. It also receives the reason a periodic callback was refused,
	// which the returned error leaves out on purpose. It never receives keys,
	// payloads or customer data.
	Logf func(format string, args ...any)
}

func (cfg Config) normalized() (Config, error) {
	const op = "Config"
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")

	if !validMerchantID(cfg.MerchantID) {
		return Config{}, invalid(op, "MerchantID", "must be 1 to 15 letters or digits")
	}
	if len(cfg.HashKey) != 32 {
		return Config{}, invalid(op, "HashKey", "must be 32 bytes")
	}
	if len(cfg.HashIV) != 16 {
		return Config{}, invalid(op, "HashIV", "must be 16 bytes")
	}
	// net/http refuses such a header at send time, which would read as an
	// unknown outcome for a request that never left the process.
	if httpx.HasControlChars(cfg.UserAgent) {
		return Config{}, invalid(op, "UserAgent", "must not contain control characters")
	}

	host := ""
	switch cfg.Environment {
	case Production:
		host = "https://core.newebpay.com"
	case Testing:
		host = "https://ccore.newebpay.com"
	case "":
		if cfg.BaseURL == "" {
			return Config{}, invalid(op, "Environment", "set Production or Testing, or set BaseURL")
		}
	default:
		return Config{}, invalid(op, "Environment", fmt.Sprintf("unknown environment %q", cfg.Environment))
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = host
	}
	if problem := httpx.CheckBaseURL(cfg.BaseURL); problem != "" {
		return Config{}, invalid(op, "BaseURL", problem)
	}

	if cfg.Timeout < 0 {
		return Config{}, invalid(op, "Timeout", "must not be negative")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	return cfg, nil
}

func validMerchantID(id string) bool {
	if id == "" || len(id) > 15 {
		return false
	}
	for _, r := range id {
		if !isAlnum(r) {
			return false
		}
	}
	return true
}

func isAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
