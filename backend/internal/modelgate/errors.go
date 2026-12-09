package modelgate

import (
	"errors"
	"fmt"
)

// Acceptance classifies whether the upstream took the job. It is the
// single input the worker needs to decide between resubmit, poll and
// park-for-reconciliation (design lock §5).
type Acceptance int

const (
	// AcceptanceUnknown: cannot confirm whether the upstream accepted
	// (timeout, connection dropped after sending, unstructured gateway
	// 5xx, undecodable success body). Never resubmit blindly.
	AcceptanceUnknown Acceptance = iota
	// AcceptanceNotAccepted: the upstream explicitly rejected the
	// request (structured error response), or it provably never left
	// this process (validation, DNS, connection refused). Resubmitting
	// cannot double-bill.
	AcceptanceNotAccepted
	// AcceptanceAccepted: the upstream accepted the job (async task id
	// issued, or stream output already received). Only query / settle
	// partial output; never resubmit.
	AcceptanceAccepted
)

func (a Acceptance) String() string {
	switch a {
	case AcceptanceNotAccepted:
		return "not_accepted"
	case AcceptanceAccepted:
		return "accepted"
	default:
		return "unknown"
	}
}

// ErrorKind is a coarse, vendor-neutral failure category for policy and
// metrics. Vendor/Code keep the upstream detail.
type ErrorKind string

const (
	KindInvalid     ErrorKind = "invalid"     // caller/config input; fix, don't retry
	KindUnsupported ErrorKind = "unsupported" // vendor protocol has no such capability
	KindAuth        ErrorKind = "auth"        // 401/403: bad key or permission
	KindRateLimit   ErrorKind = "rate_limit"  // 429 / overloaded
	KindNotFound    ErrorKind = "not_found"   // 404: model or task not found
	KindUpstream    ErrorKind = "upstream"    // upstream 4xx/5xx rejection
	KindNetwork     ErrorKind = "network"     // transport failure before/without response
	KindTimeout     ErrorKind = "timeout"     // deadline exceeded awaiting upstream
	KindCanceled    ErrorKind = "canceled"    // caller context canceled
	KindDecode      ErrorKind = "decode"      // response body not understood
	KindStream      ErrorKind = "stream"      // failure after streaming began
)

// Error is the only error type this package returns (wrapped causes are
// available via Unwrap). Use AsError / AcceptanceOf / IsRetryable.
type Error struct {
	Kind       ErrorKind
	Acceptance Acceptance
	// Retryable means resubmitting (submit calls) or re-polling (query
	// calls) the same request may succeed and cannot double-bill. It is
	// only ever true when Acceptance is NotAccepted, except for
	// QueryImage reads where the job is already Accepted and re-polling
	// is always safe.
	Retryable  bool
	Vendor     Vendor
	StatusCode int    // HTTP status, 0 when no response was received
	Code       string // upstream error code/type, when provided
	Message    string
	// RequestID is the upstream request id (header or body), for
	// support/reconciliation. Never contains credentials.
	RequestID string
	Err       error
}

func (e *Error) Error() string {
	s := fmt.Sprintf("modelgate %s: %s (acceptance=%s", e.Vendor, e.Kind, e.Acceptance)
	if e.StatusCode != 0 {
		s += fmt.Sprintf(" status=%d", e.StatusCode)
	}
	if e.Code != "" {
		s += " code=" + e.Code
	}
	s += ")"
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// AsError extracts a *Error from err, if present.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// AcceptanceOf returns the acceptance classification of err. A nil error
// reports Accepted (the job completed); a foreign error reports Unknown
// (the safe default: do not resubmit).
func AcceptanceOf(err error) Acceptance {
	if err == nil {
		return AcceptanceAccepted
	}
	if e, ok := AsError(err); ok {
		return e.Acceptance
	}
	return AcceptanceUnknown
}

// IsRetryable reports whether err is safe and potentially useful to
// retry as-is. See Error.Retryable.
func IsRetryable(err error) bool {
	e, ok := AsError(err)
	return ok && e.Retryable
}

func invalidError(vendor Vendor, format string, args ...any) *Error {
	return &Error{
		Kind:       KindInvalid,
		Acceptance: AcceptanceNotAccepted,
		Vendor:     vendor,
		Message:    fmt.Sprintf(format, args...),
	}
}

func unsupportedError(vendor Vendor, what string) *Error {
	return &Error{
		Kind:       KindUnsupported,
		Acceptance: AcceptanceNotAccepted,
		Vendor:     vendor,
		Message:    what + " is not supported by the " + string(vendor) + " protocol",
	}
}
