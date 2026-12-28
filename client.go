package newebpay

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/howardsun-tw/newebpay-go/internal/httpx"
)

// maxResponseBytes bounds one response body. Documented responses are a few
// kilobytes.
const maxResponseBytes = 1 << 20

const statusSuccess = "SUCCESS"

// Client talks to one NewebPay store. It is safe for concurrent use and never
// retries.
type Client struct {
	cfg        Config
	httpClient *http.Client
	block      cipher.Block
}

// New validates the configuration and returns a client. It performs no I/O.
func New(cfg Config) (*Client, error) {
	normalized, err := cfg.normalized()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher([]byte(normalized.HashKey))
	if err != nil {
		return nil, &Error{Op: "Config", Kind: KindInvalidInput, Field: "HashKey", Err: err}
	}
	return &Client{cfg: normalized, httpClient: httpx.WithoutRedirects(normalized.HTTPClient), block: block}, nil
}

// MerchantID returns the store this client acts for.
func (c *Client) MerchantID() string { return c.cfg.MerchantID }

// BaseURL returns the host in use.
func (c *Client) BaseURL() string { return c.cfg.BaseURL }

func (c *Client) timestamp() string { return strconv.FormatInt(c.cfg.Now().Unix(), 10) }

// access says whether a request can change state at NewebPay.
type access bool

const (
	read  access = false
	write access = true
)

type response struct {
	record
	http int
}

// post sends one form and decodes the body. It returns NewebPay's answer
// whatever its Status; the caller checks that. It never sends a second request.
func (c *Client) post(ctx context.Context, op, path string, form url.Values, mode access) (response, error) {
	if ctx == nil {
		return response{}, invalid(op, "ctx", "must not be nil")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return response{}, &Error{Op: op, Kind: KindInvalidInput, Err: fmt.Errorf("build request: %w", err)}
	}
	// net/http replays a request that has GetBody after some connection
	// failures. Keep that decision with the caller.
	request.GetBody = nil
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.cfg.UserAgent != "" {
		request.Header.Set("User-Agent", c.cfg.UserAgent)
	}

	started := time.Now()
	status := 0
	outcome := any("answered")
	defer func() {
		c.cfg.Logf("newebpay: op=%s path=%s status=%d outcome=%v duration=%s", op, path, status, outcome, time.Since(started))
	}()
	fail := func(err *Error) (response, error) {
		outcome = err.Kind
		return response{}, err
	}

	httpResponse, err := c.httpClient.Do(request)
	if err != nil {
		return fail(unknown(op, 0, fmt.Errorf("transport failure: %w", err)))
	}
	defer func() { _ = httpResponse.Body.Close() }()
	status = httpResponse.StatusCode

	if status == http.StatusTooManyRequests {
		limited := &Error{
			Op: op, Kind: KindRateLimited, HTTPStatus: status,
			RetryAfter: httpx.ParseRetryAfter(httpResponse.Header, c.cfg.Now()),
		}
		if mode == write {
			limited.Err = ErrUnknownOutcome
		}
		return fail(limited)
	}
	if status != http.StatusOK {
		// NewebPay reports its own refusals with HTTP 200, so anything else
		// came from a proxy or a failure and proves nothing.
		return fail(unknown(op, status, fmt.Errorf("unexpected HTTP status %d", status)))
	}
	body, err := httpx.ReadLimited(httpResponse, maxResponseBytes)
	if err != nil {
		return fail(unknown(op, status, err))
	}
	rec, err := decodeRecord(string(body))
	if err != nil {
		return fail(unknown(op, status, err))
	}
	return response{record: rec, http: status}, nil
}

// check turns a Status other than success into an error.
func (r response) check(op, success string) error {
	switch status := strings.TrimSpace(r.top.get("Status")); status {
	case success:
		return nil
	case "":
		return unknown(op, r.http, errors.New("response carries no Status"))
	default:
		return providerError(op, r.http, status, r.top.get("Message"))
	}
}

// encryptedForm is the MerchantID_ and PostData_ envelope of the card and
// periodic APIs.
func (c *Client) encryptedForm(params url.Values) url.Values {
	return url.Values{"MerchantID_": {c.cfg.MerchantID}, "PostData_": {c.encrypt(params.Encode())}}
}
