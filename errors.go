package newebpay

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Kind says what the caller may do next.
type Kind string

const (
	// KindDeclined is a refusal of the payment itself. No money moved.
	KindDeclined Kind = "declined"
	// KindInvalidRequest means NewebPay rejected the parameters. This request
	// was not applied; an earlier one with an unknown outcome still may have
	// been.
	KindInvalidRequest Kind = "invalid_request"
	// KindUnauthorized means the store, its keys or its permissions were not
	// accepted. Nothing was applied.
	KindUnauthorized Kind = "unauthorized"
	// KindNotFound means NewebPay has no such trade or mandate. Repeating a
	// query that finds nothing locks the store's queries for four hours.
	KindNotFound Kind = "not_found"
	// KindTransactionState means the trade or mandate is not in a state that
	// allows the operation. After an unknown outcome this often means the
	// first request did apply: query it.
	KindTransactionState Kind = "transaction_state"
	// KindRateLimited means NewebPay locked this function for the store; see
	// [RetryAfter]. An HTTP 429 to a write also matches [ErrUnknownOutcome].
	KindRateLimited Kind = "rate_limited"
	// KindUnknownOutcome means the result could not be established. A write
	// may have applied. Query before doing anything else.
	KindUnknownOutcome Kind = "unknown_outcome"
	// KindInvalidInput is a local validation failure. No request was sent.
	KindInvalidInput Kind = "invalid_input"
	// KindInvalidSignature means a payload was not produced with this store's
	// keys. A periodic callback that cannot be read has this kind too: it has no
	// signature that would tell the two apart. Do not act on it.
	KindInvalidSignature Kind = "invalid_signature"
	// KindMalformed means an authentic callback lacks a parameter NewebPay
	// documents, or carries one the SDK cannot read.
	KindMalformed Kind = "malformed"
)

// Sentinels for errors.Is. Use errors.As with [Error] for the details.
var (
	ErrDeclined         = errors.New("newebpay: payment declined")
	ErrInvalidRequest   = errors.New("newebpay: request rejected")
	ErrUnauthorized     = errors.New("newebpay: store or credentials rejected")
	ErrNotFound         = errors.New("newebpay: trade or mandate not found")
	ErrTransactionState = errors.New("newebpay: state does not allow the operation")
	ErrRateLimited      = errors.New("newebpay: function is rate limited")
	ErrUnknownOutcome   = errors.New("newebpay: outcome is unknown")
	ErrInvalidInput     = errors.New("newebpay: request is not valid")
	ErrInvalidSignature = errors.New("newebpay: signature is not valid")
	ErrMalformed        = errors.New("newebpay: callback is malformed")
)

var kindSentinels = map[Kind]error{
	KindDeclined:         ErrDeclined,
	KindInvalidRequest:   ErrInvalidRequest,
	KindUnauthorized:     ErrUnauthorized,
	KindNotFound:         ErrNotFound,
	KindTransactionState: ErrTransactionState,
	KindRateLimited:      ErrRateLimited,
	KindUnknownOutcome:   ErrUnknownOutcome,
	KindInvalidInput:     ErrInvalidInput,
	KindInvalidSignature: ErrInvalidSignature,
	KindMalformed:        ErrMalformed,
}

// Error is every failure the SDK reports.
type Error struct {
	// Op is the SDK method that failed, such as "Refund".
	Op string
	// Kind says what the caller may do next.
	Kind Kind
	// Field names the rejected input for [KindInvalidInput].
	Field string
	// Code is NewebPay's Status when the response carried one. The live API
	// does not always use a code as the manual describes it, so read Message
	// too.
	Code string
	// Message is NewebPay's own text, unmodified. Treat it as untrusted.
	Message string
	// HTTPStatus is the response status, or 0 when no response arrived.
	HTTPStatus int
	// RetryAfter is how long the lock lasts for [KindRateLimited], when known.
	RetryAfter time.Duration
	// Err is the underlying cause.
	Err error
}

func (e *Error) Error() string {
	parts := []string{"newebpay: " + e.Op, string(e.Kind)}
	if e.Field != "" {
		parts = append(parts, e.Field)
	}
	if e.Code != "" {
		parts = append(parts, "code="+e.Code)
	}
	if e.HTTPStatus != 0 {
		parts = append(parts, fmt.Sprintf("http=%d", e.HTTPStatus))
	}
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	if e.Err != nil {
		parts = append(parts, e.Err.Error())
	}
	return strings.Join(parts, ": ")
}

func (e *Error) Unwrap() error { return e.Err }

// Is matches the sentinel for the error's kind.
func (e *Error) Is(target error) bool {
	sentinel, ok := kindSentinels[e.Kind]
	return ok && target == sentinel
}

// IsUnknownOutcome reports that the result could not be established. A write
// may have applied; query before retrying.
func IsUnknownOutcome(err error) bool { return errors.Is(err, ErrUnknownOutcome) }

// IsNotFound reports that NewebPay has no such trade or mandate.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

// IsRateLimited reports that NewebPay locked the function for this store.
func IsRateLimited(err error) bool { return errors.Is(err, ErrRateLimited) }

// RetryAfter returns how long a rate limit lasts, or zero when unknown.
func RetryAfter(err error) time.Duration {
	var target *Error
	if errors.As(err, &target) {
		return target.RetryAfter
	}
	return 0
}

func invalid(op, field, problem string) *Error {
	return &Error{Op: op, Kind: KindInvalidInput, Field: field, Err: errors.New(problem)}
}

func unknown(op string, status int, cause error) *Error {
	return &Error{Op: op, Kind: KindUnknownOutcome, HTTPStatus: status, Err: cause}
}

// providerError maps a non-success Status. A code this SDK does not know is an
// unknown outcome, not a refusal.
func providerError(op string, httpStatus int, code, message string) *Error {
	info, ok := LookupCode(code)
	if !ok {
		info.Kind = KindUnknownOutcome
	}
	return &Error{Op: op, Kind: info.Kind, Code: code, Message: message, HTTPStatus: httpStatus, RetryAfter: info.RetryAfter}
}
