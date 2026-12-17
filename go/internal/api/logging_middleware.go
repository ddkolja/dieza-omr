package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// requestLogger логирует HTTP-запросы через slog без query-строки,
// исключая попадание code, state, token, id_token_hint, session_state и hash в логи.
func requestLogger(next http.Handler) http.Handler {
	return newRequestLogger(nil)(next)
}

// newRequestLogger создаёт middleware для логирования HTTP-запросов через переданный logger
// (при logger == nil используется актуальный slog.Default()).
func newRequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			defer func() {
				l := logger
				if l == nil {
					l = slog.Default()
				}
				status := ww.Status()
				if status == 0 {
					status = http.StatusOK
				}
				path := ""
				if r.URL != nil {
					path = r.URL.Path
				}
				l.InfoContext(r.Context(), "http request",
					slog.String("method", r.Method),
					slog.String("path", path),
					slog.Int("status", status),
					slog.Int64("duration_ms", time.Since(start).Milliseconds()),
					slog.String("request_id", middleware.GetReqID(r.Context())),
				)
			}()

			next.ServeHTTP(ww, r)
		})
	}
}
