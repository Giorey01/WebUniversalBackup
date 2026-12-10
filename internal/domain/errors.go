package domain

import (
	"errors"
	"time"
)

// Storage-level sentinels. Repositories return them; services turn them into *Error
// with a message meant for the caller.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Kind classifies an Error. The HTTP layer maps each kind to a status code;
// services never deal with HTTP.
type Kind int

const (
	KindInvalid Kind = iota + 1
	KindUnauthenticated
	KindForbidden
	KindNotFound
	KindConflict
	KindTooManyRequests
	KindTooLarge
	KindInsufficientStorage
	KindUnavailable
)

// Error is an error the caller can act on: a stable machine-readable Code and
// a Message that says what went wrong and how to fix it.
type Error struct {
	Kind       Kind
	Code       string
	Message    string
	RetryAfter time.Duration // for KindTooManyRequests
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func newErr(k Kind, code, msg string) *Error { return &Error{Kind: k, Code: code, Message: msg} }

func Invalid(code, msg string) *Error         { return newErr(KindInvalid, code, msg) }
func Unauthenticated(code, msg string) *Error { return newErr(KindUnauthenticated, code, msg) }
func Forbidden(code, msg string) *Error       { return newErr(KindForbidden, code, msg) }
func NotFound(msg string) *Error              { return newErr(KindNotFound, "not_found", msg) }

// Missing is NotFound with its own code.
func Missing(code, msg string) *Error  { return newErr(KindNotFound, code, msg) }
func Conflict(code, msg string) *Error { return newErr(KindConflict, code, msg) }
func TooLarge(code, msg string) *Error { return newErr(KindTooLarge, code, msg) }
func InsufficientStorage(msg string) *Error {
	return newErr(KindInsufficientStorage, "insufficient_storage", msg)
}
func Unavailable(code, msg string) *Error { return newErr(KindUnavailable, code, msg) }

func TooManyRequests(code, msg string, retryAfter time.Duration) *Error {
	return &Error{Kind: KindTooManyRequests, Code: code, Message: msg, RetryAfter: retryAfter}
}

// AsError returns the *Error inside err, if any.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
