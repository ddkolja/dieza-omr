package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"dieza-omr/internal/db"
)

type stubAccountMeReader struct {
	entitled    bool
	entitledErr error
	providers   []string
	providerErr error
}

func (s stubAccountMeReader) Entitled(_ context.Context, _ int64) (bool, error) {
	return s.entitled, s.entitledErr
}

func (s stubAccountMeReader) IdentityProviders(_ context.Context, _ int64) ([]string, error) {
	return s.providers, s.providerErr
}

func TestWriteAPIMe(t *testing.T) {
	srv := &Server{}
	display := "Анна"

	t.Run("returns real identity providers and profile fields", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyAccount, &db.Account{
			ID:          15,
			DisplayName: &display,
		}))
		rec := httptest.NewRecorder()

		srv.writeAPIMe(rec, req, stubAccountMeReader{
			entitled:  true,
			providers: []string{"apple", "sso"},
		})

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			Methods  []string `json:"methods"`
			Entitled bool     `json:"entitled"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode json: %v (%s)", err, rec.Body.String())
		}
		if got.ID != "0000000000000000000000000000000f" || got.Name != "Анна" || !got.Entitled {
			t.Fatalf("unexpected payload: %+v", got)
		}
		if !slices.Equal(got.Methods, []string{"apple", "sso"}) {
			t.Fatalf("methods = %v, want [apple sso]", got.Methods)
		}
	})

	t.Run("nil providers emits empty json array never null", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 1}))
		rec := httptest.NewRecorder()

		srv.writeAPIMe(rec, req, stubAccountMeReader{providers: nil})

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"methods":[]`) || strings.Contains(body, `"methods":null`) {
			t.Fatalf("expected empty JSON array for methods, got: %s", body)
		}
		if !strings.Contains(body, `"name":"Аккаунт"`) {
			t.Fatalf("expected fallback display name, got: %s", body)
		}
	})

	t.Run("identity provider db error logs warning and falls back to empty array", func(t *testing.T) {
		var logBuf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 7}))
		rec := httptest.NewRecorder()

		srv.writeAPIMe(rec, req, stubAccountMeReader{
			entitled:    true,
			providerErr: errors.New("db query failed"),
		})

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"methods":[]`) || strings.Contains(body, `"methods":null`) {
			t.Fatalf("expected empty JSON array fallback, got: %s", body)
		}
		logOut := logBuf.String()
		if !strings.Contains(logOut, `"level":"WARN"`) || !strings.Contains(logOut, "list identity providers") {
			t.Fatalf("expected slog.Warn on provider lookup error, got: %s", logOut)
		}
	})

	t.Run("entitled error returns 500", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 9}))
		rec := httptest.NewRecorder()

		srv.writeAPIMe(rec, req, stubAccountMeReader{entitledErr: errors.New("db error")})

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})
}

func TestAPIMeIntegration(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	ctx := context.Background()

	acc, err := s.database.CreateAccountWithIdentity(ctx, "sso", "me-sub-1", nil, "Мария")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.database.BindIdentity(ctx, acc.ID, "telegram", "tg-me-1"); err != nil || !ok {
		t.Fatalf("bind telegram: ok=%v err=%v", ok, err)
	}

	var me struct {
		Name    string   `json:"name"`
		Methods []string `json:"methods"`
	}
	h.request(t, http.MethodGet, "/api/me", s.cookie(acc), "", nil).want(t, http.StatusOK).decode(t, &me)
	if me.Name != "Мария" || !slices.Equal(me.Methods, []string{"sso", "telegram"}) {
		t.Fatalf("GET /api/me = %+v, want Name=Мария Methods=[sso telegram]", me)
	}
}
