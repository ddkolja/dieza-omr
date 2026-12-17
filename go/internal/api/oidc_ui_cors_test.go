package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
)

func TestOIDCProviderDispatchAllowlist(t *testing.T) {
	idp := newRealIdP(t)
	srv := New(&config.Config{
		SessionKey:     "0123456789abcdef0123456789abcdef",
		BaseURL:        "https://stage.omr.example",
		SSOMode:        "oidc",
		SSOIssuer:      idp.srv.URL,
		SSOClientID:    "omr-web",
		SSORedirectURL: "https://stage.omr.example/auth/callback",
		SSOScopes:      "openid profile email",
		SSOProviders:   []string{"google", "github", "telegram"},
	}, nil)

	for _, tc := range []struct {
		target   string
		wantCode int
		wantHint string
		hasHint  bool
	}{
		{"/auth/login?next=/jobs", http.StatusFound, "", false},
		{"/auth/login?provider=google&next=/jobs", http.StatusFound, "google", true},
		{"/auth/login?provider=GitHub&next=/jobs", http.StatusFound, "github", true},
		{"/auth/login?provider=telegram&next=/jobs", http.StatusFound, "telegram", true},
		{"/auth/login?provider=evil&next=/jobs", http.StatusBadRequest, "", false},
		{"/auth/login?provider=%20", http.StatusBadRequest, "", false},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s: HTTP %d, want %d", tc.target, rec.Code, tc.wantCode)
		}
		if tc.wantCode != http.StatusFound {
			continue
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatalf("%s: parse Location: %v", tc.target, err)
		}
		q := loc.Query()
		if q.Has("idp_hint") != tc.hasHint || q.Get("idp_hint") != tc.wantHint {
			t.Fatalf("%s: idp_hint=(has=%v,val=%q), want (has=%v,val=%q)", tc.target, q.Has("idp_hint"), q.Get("idp_hint"), tc.hasHint, tc.wantHint)
		}
	}
}

func TestOIDCLogoutIDTokenHintAndPostLogoutURL(t *testing.T) {
	idp := newRealIdP(t)
	store := &fakeAccountStore{}
	srv := New(&config.Config{
		SessionKey:       "0123456789abcdef0123456789abcdef",
		BaseURL:          "https://stage.omr.example",
		SSOMode:          "oidc",
		SSOIssuer:        idp.srv.URL,
		SSOClientID:      "omr-web",
		SSORedirectURL:   "https://stage.omr.example/auth/callback",
		SSOScopes:        "openid profile email",
		SSOPostLogoutURL: "https://stage.omr.example/after-logout",
	}, nil)
	srv.accountSvc = store

	rawID := idp.signTypJWT(t, map[string]any{
		"iss": idp.srv.URL, "aud": []string{"omr-web"}, "sub": "u-logout", "nonce": "n-1",
		"email": "u@example.com", "email_verified": true, "exp": time.Now().Add(time.Hour).Unix(),
	})
	idp.idToken = rawID
	idp.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u-logout", "email": "u@example.com", "email_verified": true})
	}

	// Callback сохраняет omr_id_token_hint в HttpOnly cookie с Path=/auth/logout.
	cbReq := httptest.NewRequest(http.MethodGet, "/auth/callback?code=good&state=st-1", nil)
	cbReq.AddCookie(&http.Cookie{
		Name:  oidcStateCookie,
		Value: srv.sealState(oidcState{State: "st-1", Nonce: "n-1", Verifier: "ver-1", Next: "/", Exp: time.Now().Add(time.Hour).Unix()}),
	})
	cbRec := httptest.NewRecorder()
	srv.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("callback: HTTP %d", cbRec.Code)
	}
	hintCookie := cookieByName(cbRec, oidcIDTokenHintCookie)
	if hintCookie == nil || hintCookie.Value != rawID || hintCookie.Path != "/auth/logout" || !hintCookie.HttpOnly || !hintCookie.Secure || hintCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("omr_id_token_hint cookie mismatch: %+v", hintCookie)
	}

	// Logout пробрасывает id_token_hint и SSOPostLogoutURL и гасит обе cookie.
	loReq := httptest.NewRequest(http.MethodGet, "/auth/logout", nil)
	loReq.AddCookie(hintCookie)
	loRec := httptest.NewRecorder()
	srv.ServeHTTP(loRec, loReq)
	if loRec.Code != http.StatusFound {
		t.Fatalf("logout: HTTP %d", loRec.Code)
	}
	loc, err := url.Parse(loRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("logout Location: %v", err)
	}
	q := loc.Query()
	if q.Get("id_token_hint") != rawID || q.Get("post_logout_redirect_uri") != "https://stage.omr.example/after-logout" {
		t.Fatalf("logout query = %v", q)
	}
	accCleared, hintCleared := cookieByName(loRec, CookieName), cookieByName(loRec, oidcIDTokenHintCookie)
	if accCleared == nil || accCleared.MaxAge >= 0 || accCleared.Path != "/" || !accCleared.Secure || accCleared.SameSite != http.SameSiteLaxMode {
		t.Fatalf("omr_account not cleared properly: %+v", accCleared)
	}
	if hintCleared == nil || hintCleared.MaxAge >= 0 || hintCleared.Path != "/auth/logout" || !hintCleared.Secure || hintCleared.SameSite != http.SameSiteLaxMode {
		t.Fatalf("omr_id_token_hint not cleared properly: %+v", hintCleared)
	}

	// Logout без omr_id_token_hint работает без ошибки и не передаёт пустой id_token_hint.
	noHintRec := httptest.NewRecorder()
	srv.ServeHTTP(noHintRec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
	loc2, _ := url.Parse(noHintRec.Header().Get("Location"))
	if loc2.Query().Has("id_token_hint") || loc2.Query().Get("post_logout_redirect_uri") != "https://stage.omr.example/after-logout" {
		t.Fatalf("logout without hint query = %v", loc2.Query())
	}
}

func TestCORSAllowedOriginsOIDCVsLegacy(t *testing.T) {
	oidcSrv := New(&config.Config{
		SessionKey: "0123456789abcdef0123456789abcdef",
		BaseURL:    "https://stage.omr.example",
		DiezaURL:   "https://dieza.net",
		SSOMode:    "oidc",
	}, nil)

	checkCORS := func(srv *Server, origin, wantAllow string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodOptions, "/api/me", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "GET")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		got := rec.Header().Get("Access-Control-Allow-Origin")
		if got != wantAllow {
			t.Errorf("Origin %q: Access-Control-Allow-Origin = %q, want %q", origin, got, wantAllow)
		}
	}

	// В режиме oidc разрешён только BaseURL (P2-8).
	checkCORS(oidcSrv, "https://stage.omr.example", "https://stage.omr.example")
	checkCORS(oidcSrv, "https://dieza.net", "")
	checkCORS(oidcSrv, "https://omr.dieza.net", "")
	checkCORS(oidcSrv, "https://evil.example", "")

	// В режиме legacy разрешены и BaseURL, и DiezaURL.
	legacySrv := New(&config.Config{
		SessionKey: "0123456789abcdef0123456789abcdef",
		BaseURL:    "http://localhost:8142",
		DiezaURL:   "https://dieza.example",
		SSOMode:    "legacy",
	}, nil)
	checkCORS(legacySrv, "http://localhost:8142", "http://localhost:8142")
	checkCORS(legacySrv, "https://dieza.example", "https://dieza.example")
	checkCORS(legacySrv, "https://omr.dieza.net", "")
	checkCORS(legacySrv, "https://evil.example", "")
}

func TestRenderLoginMultiProviderUIAndXSS(t *testing.T) {
	idp := newRealIdP(t)
	srv := New(&config.Config{
		SessionKey:     "0123456789abcdef0123456789abcdef",
		BaseURL:        "https://stage.omr.example",
		DiezaURL:       "https://dieza.example",
		SSOMode:        "oidc",
		SSOIssuer:      idp.srv.URL,
		SSOClientID:    "omr-web",
		SSORedirectURL: "https://stage.omr.example/auth/callback",
		SSOScopes:      "openid profile email",
		SSOProviders:   []string{"google", "github", "telegram"},
	}, nil)

	// 1. Все 4 кнопки, логотипы .home-link / .svc-logo, разделитель .sep и host BaseURL.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?next="+url.QueryEscape("https://stage.omr.example/admin/access?x=1"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: HTTP %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`class="home-link" href="https://dieza.example/"`,
		`class="svc-logo" href="/"><img src="/static/omr-logo.svg"`,
		`class="btn google" href="/auth/login?provider=google&amp;next=%2Fadmin%2Faccess%3Fx%3D1"`,
		`>Войти через Google</a>`,
		`class="btn github" href="/auth/login?provider=github&amp;next=%2Fadmin%2Faccess%3Fx%3D1"`,
		`>Войти через GitHub</a>`,
		`class="btn tgb" href="/auth/login?provider=telegram&amp;next=%2Fadmin%2Faccess%3Fx%3D1"`,
		`>Войти через Telegram</a>`,
		`<div class="sep"><span>или</span></div>`,
		`class="btn dieza" href="/auth/login?next=%2Fadmin%2Faccess%3Fx%3D1">Войти через DIEZA.NET</a>`,
		`<svg viewBox="0 0 24 24"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("login page missing %q\nbody: %s", want, body)
		}
	}

	// 2. Чужие хосты (включая старый omr.dieza.net при другом BaseURL) и XSS-попытки.
	for _, evil := range []string{
		"https://omr.dieza.net/admin",
		"https://evil.example/x",
		`/"><script>alert(1)</script>`,
		`javascript:alert(1)`,
		"//evil.example/p",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?next="+url.QueryEscape(evil), nil))
		b := rec.Body.String()
		if strings.Contains(b, "<script>") || strings.Contains(b, "javascript:") || strings.Contains(b, "alert(1)") {
			t.Fatalf("XSS/untrusted content leaked for next=%q: %s", evil, b)
		}
		if evil == "https://omr.dieza.net/admin" || evil == "https://evil.example/x" || evil == "javascript:alert(1)" || evil == "//evil.example/p" {
			if !strings.Contains(b, `href="/auth/login?next=%2F"`) {
				t.Fatalf("untrusted next=%q not reset to /: %s", evil, b)
			}
		}
	}

	// 3. Legacy-режим использует BaseURL/DiezaURL без хардкода omr.dieza.net.
	legacySrv := New(&config.Config{
		SessionKey: "0123456789abcdef0123456789abcdef",
		BaseURL:    "https://stage.omr.example",
		DiezaURL:   "https://dieza.example",
		SSOMode:    "legacy",
	}, nil)
	rec = httptest.NewRecorder()
	legacySrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "https://dieza.example/login?next=https%3A%2F%2Fstage.omr.example%2Fauth%2Fapp") {
		t.Fatalf("legacy /auth/login Location = %q", loc)
	}
	rec = httptest.NewRecorder()
	legacySrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/access", nil))
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "https://dieza.example/login?next=https%3A%2F%2Fstage.omr.example%2Fadmin%2Faccess") {
		t.Fatalf("legacy withAuthPage Location = %q", loc)
	}
}

func TestHandleIndexAuthenticatedNoStoreAndVaryCookie(t *testing.T) {
	static := t.TempDir()
	const workspaceHTML = "<!doctype html><html><body>workspace</body></html>"
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte(workspaceHTML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMR_STATIC_DIR", static)

	idp := newRealIdP(t)
	store := &fakeAccountStore{
		byID: func(_ context.Context, id int64) (*db.Account, error) {
			return &db.Account{ID: id}, nil
		},
	}
	srv := New(&config.Config{
		SessionKey:       "0123456789abcdef0123456789abcdef",
		BaseURL:          "http://localhost:8142",
		SSOMode:          "oidc",
		SSOIssuer:        idp.srv.URL,
		SSOClientID:      "omr-web",
		SSORedirectURL:   "http://localhost:8142/auth/callback",
		SSOScopes:        "openid profile email",
		SSOPostLogoutURL: "http://localhost:8142/",
	}, nil)
	srv.accountSvc = store

	// Аутентифицированный GET / должен отдавать index.html с Cache-Control: no-store и Vary: Cookie.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: srv.cookieValue(1)})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != workspaceHTML {
		t.Fatalf("authenticated GET /: %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("authenticated GET / Cache-Control = %q, want no-store", got)
	}
	if vary := strings.Join(rec.Header().Values("Vary"), ","); !strings.Contains(vary, "Cookie") {
		t.Fatalf("authenticated GET / Vary = %q, want Cookie", vary)
	}

	// Неаутентифицированный GET / также имеет Cache-Control: no-store и Vary: Cookie.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unauthenticated GET /: %d Cache-Control=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if vary := strings.Join(rec.Header().Values("Vary"), ","); !strings.Contains(vary, "Cookie") {
		t.Fatalf("unauthenticated GET / Vary = %q, want Cookie", vary)
	}

	// Logout редирект также помечен Cache-Control: no-store.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /auth/logout: %d Cache-Control=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}
