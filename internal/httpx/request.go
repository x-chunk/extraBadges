package httpx

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"time"
)

type requestKey struct{}

// requestInfo is shared by pointer, so the access log sees what handlers
// learn about the request later.
type requestInfo struct {
	id     string
	userID int64
}

// RequestID returns the ID sent to the client in X-Request-Id.
func RequestID(ctx context.Context) string {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok {
		return info.id
	}
	return ""
}

// SetUserID records the user a request was authorized for.
func SetUserID(ctx context.Context, userID int64) {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok {
		info.userID = userID
	}
}

// UserID returns the verified user of a request to a module.User route.
func UserID(ctx context.Context) int64 {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok {
		return info.userID
	}
	return 0
}

// WithRequest gives each request an ID and logs it when it is done. The log
// holds the route pattern instead of the path, and never a body or a header.
func WithRequest(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestInfo{id: rand.Text()[:16]}
		w.Header().Set("X-Request-Id", info.id)
		r = r.WithContext(context.WithValue(r.Context(), requestKey{}, info))
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		attrs := []any{"method", r.Method, "route", r.Pattern, "status", rec.status,
			"duration", time.Since(start), "request_id", info.id}
		if info.userID != 0 {
			attrs = append(attrs, "user_id", info.userID)
		}
		log.Info("request", attrs...)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
