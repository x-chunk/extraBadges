// Package httpx holds the HTTP conventions of the v1 contract that the core
// and every module share: error bodies, JSON decoding and request metadata.
package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
)

// Error is a response from the error table in docs/api-v1.md. Message is for
// logs and developers, clients branch on Code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func InvalidRequest(format string, args ...any) *Error {
	return &Error{http.StatusBadRequest, "invalid_request", fmt.Sprintf(format, args...)}
}

func InvalidInitData() *Error {
	return &Error{http.StatusUnauthorized, "invalid_init_data", "init data has a bad signature or is too old"}
}

func Unauthorized() *Error {
	return &Error{http.StatusUnauthorized, "unauthorized", "the token is missing, unknown or expired"}
}

func NotFound(message string) *Error {
	return &Error{http.StatusNotFound, "not_found", message}
}

func UnknownEndpoint() *Error {
	return &Error{http.StatusNotFound, "unknown_endpoint", "no such path or method"}
}

func Conflict(message string) *Error {
	return &Error{http.StatusConflict, "conflict", message}
}

// RevisionMismatch rejects a conditional write whose condition does not hold.
func RevisionMismatch(message string) *Error {
	return &Error{http.StatusPreconditionFailed, "revision_mismatch", message}
}

func PreconditionRequired(message string) *Error {
	return &Error{http.StatusPreconditionRequired, "precondition_required", message}
}

func TooLarge(message string) *Error {
	return &Error{http.StatusRequestEntityTooLarge, "payload_too_large", message}
}

func UnsupportedMediaType() *Error {
	return &Error{http.StatusUnsupportedMediaType, "unsupported_media_type", "the body must be application/json"}
}

func RateLimited() *Error {
	return &Error{http.StatusTooManyRequests, "rate_limited", "too many requests"}
}

func ModuleDisabled() *Error {
	return &Error{http.StatusServiceUnavailable, "module_disabled", "the module is turned off on this server"}
}

// HandlerFunc is an HTTP handler that reports failures by returning them.
// An *Error goes to the client as is, anything else becomes a logged 500.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handler adapts h to net/http.
func Handler(log *slog.Logger, h HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var e *Error
		if !errors.As(err, &e) {
			log.Error("request failed", "request_id", RequestID(r.Context()), "err", err)
			e = &Error{http.StatusInternalServerError, "internal", "internal error"}
		}
		type body struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = WriteJSON(w, e.Status, map[string]body{"error": {e.Code, e.Message}})
	})
}
