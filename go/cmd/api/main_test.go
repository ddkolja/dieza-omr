package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHTTPServerTimeouts(t *testing.T) {
	mux := http.NewServeMux()
	srv := newHTTPServer(":0", mux)
	if srv.Addr != ":0" {
		t.Fatalf("Addr = %q, want %q", srv.Addr, ":0")
	}
	if srv.Handler != mux {
		t.Fatalf("Handler = %v, want the handler passed in", srv.Handler)
	}
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("ReadHeaderTimeout = %v, want 10s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout < 10*time.Minute {
		t.Fatalf("ReadTimeout = %v, want >= 10m", srv.ReadTimeout)
	}
	if srv.WriteTimeout < 3*time.Minute {
		t.Fatalf("WriteTimeout = %v, want >= 3m", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Fatalf("IdleTimeout = %v, want 60s", srv.IdleTimeout)
	}
}

func TestSafeDatabaseTarget(t *testing.T) {
	cases := []struct {
		name     string
		dsn      string
		wantHost string
		wantDB   string
	}{
		{
			name:     "standard postgres dsn with credentials and query",
			dsn:      "postgres://omr_user:SUPER_SECRET_PASS@db.internal:5433/dieza_omr?sslmode=require&password=QUERY_SECRET",
			wantHost: "db.internal:5433",
			wantDB:   "dieza_omr",
		},
		{
			name:     "postgresql scheme",
			dsn:      "postgresql://user:SUPER_SECRET_PASS@localhost/dieza_omr",
			wantHost: "localhost",
			wantDB:   "dieza_omr",
		},
		{
			name:     "short url shorter than 20 chars",
			dsn:      "postgres://u:p@h/d",
			wantHost: "h",
			wantDB:   "d",
		},
		{
			name:     "unix socket without host",
			dsn:      "postgres:///dieza_omr?host=/var/run/postgresql",
			wantHost: "",
			wantDB:   "dieza_omr",
		},
		{
			name:     "ipv6 host",
			dsn:      "postgres://u:SUPER_SECRET_PASS@[::1]:5433/dieza_omr",
			wantHost: "[::1]:5433",
			wantDB:   "dieza_omr",
		},
		{
			name:     "short non-url string without panic",
			dsn:      "short",
			wantHost: "",
			wantDB:   "",
		},
		{
			name:     "empty dsn without panic",
			dsn:      "",
			wantHost: "",
			wantDB:   "",
		},
		{
			name:     "invalid url without panic",
			dsn:      "://bad-dsn",
			wantHost: "",
			wantDB:   "",
		},
		{
			name:     "keyword value libpq dsn does not leak password",
			dsn:      "host=localhost port=5433 dbname=dieza_omr user=omr_user password=SUPER_SECRET_PASS",
			wantHost: "",
			wantDB:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host, dbName := safeDatabaseTarget(tc.dsn)
			if host != tc.wantHost || dbName != tc.wantDB {
				t.Fatalf("safeDatabaseTarget() = (%q, %q), want (%q, %q)", host, dbName, tc.wantHost, tc.wantDB)
			}

			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			logger.Info("connected to database", "host", host, "db", dbName)
			logged := buf.String()
			for _, forbidden := range []string{"SUPER_SECRET_PASS", "QUERY_SECRET", "omr_user", "sslmode"} {
				if strings.Contains(logged, forbidden) {
					t.Fatalf("log output leaked %q: %s", forbidden, logged)
				}
			}
		})
	}
}
