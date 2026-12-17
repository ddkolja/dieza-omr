package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dieza-omr/internal/config"
	"github.com/go-chi/chi/v5/middleware"
)

type httpLogEntry struct {
	Msg        string `json:"msg"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	RequestID  string `json:"request_id"`
}

func TestRequestLoggerOmitsQuerySecrets(t *testing.T) {
	secrets := []string{
		"SECRET_CODE",
		"SECRET_STATE",
		"SECRET_TOKEN",
		"SECRET_ID_TOKEN_HINT",
		"SECRET_SESSION_STATE",
		"SECRET_HASH",
	}

	cases := []struct {
		name     string
		target   string
		wantPath string
		status   int
	}{
		{
			name:     "oidc callback code and state",
			target:   "/auth/callback?code=SECRET_CODE&state=SECRET_STATE",
			wantPath: "/auth/callback",
			status:   http.StatusFound,
		},
		{
			name:     "all sensitive query keys",
			target:   "/auth/logout?code=SECRET_CODE&state=SECRET_STATE&token=SECRET_TOKEN&id_token_hint=SECRET_ID_TOKEN_HINT&session_state=SECRET_SESSION_STATE&hash=SECRET_HASH",
			wantPath: "/auth/logout",
			status:   http.StatusOK,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))

			handler := middleware.RequestID(newRequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			})))

			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			raw := buf.String()
			for _, secret := range secrets {
				if strings.Contains(raw, secret) {
					t.Fatalf("log leaked sensitive query parameter %q: %s", secret, raw)
				}
			}

			var entry httpLogEntry
			if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
				t.Fatalf("invalid json log %q: %v", raw, err)
			}
			if entry.Method != http.MethodGet {
				t.Fatalf("method = %q, want GET", entry.Method)
			}
			if entry.Path != tc.wantPath {
				t.Fatalf("path = %q, want %q", entry.Path, tc.wantPath)
			}
			if entry.Status != tc.status {
				t.Fatalf("status = %d, want %d", entry.Status, tc.status)
			}
			if entry.DurationMS < 0 {
				t.Fatalf("duration_ms = %d, want >= 0", entry.DurationMS)
			}
			if entry.RequestID == "" {
				t.Fatalf("request_id is empty: %s", raw)
			}
		})
	}
}

func TestRequestLoggerDefaultStatusAndFallbackLogger(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(prev)
	})

	handler := middleware.RequestID(requestLogger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Implicit 200 OK without Write or WriteHeader.
	})))

	req := httptest.NewRequest(http.MethodPost, "/api/jobs?token=SECRET_TOKEN", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	raw := buf.String()
	if strings.Contains(raw, "SECRET_TOKEN") {
		t.Fatalf("log leaked token: %s", raw)
	}

	var entry httpLogEntry
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("invalid json log %q: %v", raw, err)
	}
	if entry.Method != http.MethodPost || entry.Path != "/api/jobs" || entry.Status != http.StatusOK || entry.RequestID == "" {
		t.Fatalf("unexpected log entry: %+v", entry)
	}
}

func TestServerRouterUsesSafeRequestLogger(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(prev)
	})

	srv := New(&config.Config{StoragePath: t.TempDir()}, nil)
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=SECRET_CODE&state=SECRET_STATE", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	raw := buf.String()
	if strings.Contains(raw, "SECRET_CODE") || strings.Contains(raw, "SECRET_STATE") {
		t.Fatalf("server log leaked query secrets: %s", raw)
	}

	var entry httpLogEntry
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("expected structured slog entry from server router, got %q: %v", raw, err)
	}
	if entry.Path != "/auth/callback" || entry.Status != http.StatusNotFound || entry.RequestID == "" {
		t.Fatalf("unexpected server log entry: %+v", entry)
	}
}
