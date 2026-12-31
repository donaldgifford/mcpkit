package mcpkit

import (
	"errors"
	"fmt"
)

// Registration, construction and handler errors.
var (
	// ErrFrozen is returned when a tool or resource is registered after an
	// endpoint has been built from the registry.
	ErrFrozen = errors.New("registry is frozen")
	// ErrNotFound is what a handler returns for an object that does not
	// exist or that the caller may not see. The two cases must be
	// indistinguishable to the client, so a handler must return this same
	// error for both.
	ErrNotFound = errors.New("not found")
)

// ErrorKind classifies a handler failure. The kind, never the error text,
// decides what the client is told and how the call is audited.
type ErrorKind string

// The kinds a handler may report. Any other error is an internal failure:
// the client sees a fixed message and the audit event ID.
const (
	// KindNotFound means the object does not exist or the caller may not
	// see it. It is what [ErrNotFound] reports.
	KindNotFound ErrorKind = "not_found"
	// KindInvalid means the request is well formed but breaks a rule the
	// input schema cannot express, such as an unknown search field.
	KindInvalid ErrorKind = "invalid"
	// KindUnavailable means something the handler depends on is not
	// working, and the same request may succeed later.
	KindUnavailable ErrorKind = "unavailable"
)

// Error is a handler failure the runtime knows how to report. Return one
// when the client should be told more than "the request could not be
// completed".
type Error struct {
	// Kind classifies the failure.
	Kind ErrorKind
	// Message is sent to the client as written, so it must be safe for any
	// caller to read: no object names, no backend detail. When empty, a
	// fixed message for the kind is used. It is ignored for
	// [KindNotFound], which always reads the same.
	Message string
	// Err is the cause. It is never sent to the client.
	Err error
}

// Error describes the failure for the host's own logs.
func (e *Error) Error() string {
	text := string(e.Kind)
	if e.Message != "" {
		text += ": " + e.Message
	}
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}

	return text
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// Is makes a [KindNotFound] error match [ErrNotFound].
func (e *Error) Is(target error) bool {
	return target == ErrNotFound && e.Kind == KindNotFound
}

// NotFound returns an [Error] of [KindNotFound] that keeps cause for the
// host's logs.
func NotFound(cause error) *Error { return &Error{Kind: KindNotFound, Err: cause} }

// Invalid returns an [Error] of [KindInvalid] with a message for the
// client.
func Invalid(message string) *Error { return &Error{Kind: KindInvalid, Message: message} }

// Unavailable returns an [Error] of [KindUnavailable] with a message for
// the client and the cause for the host's logs.
func Unavailable(message string, cause error) *Error {
	return &Error{Kind: KindUnavailable, Message: message, Err: cause}
}

// failure is how the runtime reports one handler error.
type failure struct {
	outcome Outcome
	// message is what the client reads.
	message string
	// reference says whether the client also gets the audit event ID, so
	// an operator can find the cause.
	reference bool
}

// classify decides how err is reported. canceled says whether the request
// context has ended, which takes precedence over an untyped error.
func classify(err error, canceled bool) failure {
	var typed *Error
	switch {
	case errors.Is(err, ErrNotFound):
		return failure{outcome: OutcomeNotFound, message: messageNotFound}
	case errors.As(err, &typed) && typed.Kind == KindInvalid:
		return failure{outcome: OutcomeInvalid, message: orDefault(typed.Message, messageInvalid)}
	case errors.As(err, &typed) && typed.Kind == KindUnavailable:
		return failure{outcome: OutcomeUnavailable, message: orDefault(typed.Message, messageUnavailable), reference: true}
	case canceled:
		return failure{outcome: OutcomeCanceled, message: messageFailed, reference: true}
	default:
		return failure{outcome: OutcomeError, message: messageFailed, reference: true}
	}
}

func orDefault(message, fallback string) string {
	if message == "" {
		return fallback
	}

	return message
}

// text returns the message for the client, with the audit event ID when
// the failure carries one.
func (f failure) text(eventID string) string {
	if f.reference && eventID != "" {
		return fmt.Sprintf("%s (reference %s)", f.message, eventID)
	}

	return f.message
}
