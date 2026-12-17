package api

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dieza-omr/internal/auth"
	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
)

// realAccessJWT — access-токен в форме goauth: scope=openid, БЕЗ email, с client_id (если задан).
func (f *fakeSSO) realAccessJWT(sub, aud, clientID string) string {
	c := map[string]any{"iss": f.srv.URL, "aud": []string{aud}, "sub": sub, "scope": "openid",
		"exp": time.Now().Add(time.Hour).Unix()}
	if clientID != "" {
		c["client_id"] = clientID
	}
	return f.jwt(c)
}

func ssoIdentityAccount(t *testing.T, s testStack, sub string) int64 {
	t.Helper()
	return scalar[int64](t, s, `SELECT account_id AS v FROM account_identity WHERE provider='sso' AND subject=#{s}`, db.P("s", sub))
}

// Реальные токены goauth: id_token (вход по коду) несёт email, access (Bearer) — нет.
// Bearer-запросы не должны стирать почту, сохранённую при входе, и должны попадать в тот же аккаунт.
func TestOIDCRealShapeBearerKeepsStoredEmail(t *testing.T) {
	srv, f, s := oidcServer(t)

	// вход по коду: id_token с email/email_verified → идентичность с подтверждённой почтой
	st, q := begin(t, srv, f, "/")
	rec := do(srv, "GET", "/auth/callback?code=good&state="+url.QueryEscape(q.Get("state")), st)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: %d", rec.Code)
	}
	want := ssoIdentityAccount(t, s, f.sub)
	if e := scalar[string](t, s, `SELECT coalesce(email,'') AS v FROM account_identity WHERE provider='sso' AND subject=#{s}`, db.P("s", f.sub)); e != f.email {
		t.Fatalf("после входа email=%q", e)
	}

	// другой пользователь, чтобы убедиться, что aud=issuer не путает аккаунты
	other, err := srv.accountFromRequest(bearerReq(f.realAccessJWT("goauth-other", f.srv.URL, "omr-ios")))
	if err != nil || other == nil || other.ID == want {
		t.Fatalf("другой sub: %+v %v (want != %d)", other, err, want)
	}

	for i := 0; i < 2; i++ {
		got, err := srv.accountFromRequest(bearerReq(f.realAccessJWT(f.sub, f.srv.URL, "omr-web")))
		if err != nil || got == nil || got.ID != want {
			t.Fatalf("Bearer #%d: %+v %v (want id %d)", i, got, err, want)
		}
		if e := scalar[string](t, s, `SELECT coalesce(email,'') AS v FROM account_identity WHERE provider='sso' AND subject=#{s}`, db.P("s", f.sub)); e != f.email {
			t.Fatalf("Bearer #%d стёр email: %q", i, e)
		}
		if v := scalar[bool](t, s, `SELECT email_verified AS v FROM account_identity WHERE provider='sso' AND subject=#{s}`, db.P("s", f.sub)); !v {
			t.Fatalf("Bearer #%d сбросил email_verified", i)
		}
	}
	// у пользователя, пришедшего только по Bearer, почты нет — и это не ошибка
	if e := scalar[string](t, s, `SELECT coalesce(email,'') AS v FROM account_identity WHERE provider='sso' AND subject='goauth-other'`); e != "" {
		t.Fatalf("email у Bearer-only: %q", e)
	}
}

// Расширение aud (aud=issuer) сужено allowlist по client_id: чужие клиенты goauth не проходят.
func TestOIDCBearerClientIDAllowlist(t *testing.T) {
	var legacy *fakeSSO
	srv, primary, _ := oidcServerCfg(t, func(cfg *config.Config, _ *fakeSSO) {
		legacy = newFakeSSO(t)
		cfg.SSOLegacyIssuer = legacy.srv.URL
	})

	for _, tc := range []struct {
		name string
		tok  string
		ok   bool
	}{
		{"goauth omr-web", primary.realAccessJWT("u", primary.srv.URL, "omr-web"), true},
		{"goauth omr-ios", primary.realAccessJWT("u", primary.srv.URL, "omr-ios"), true},
		{"goauth без client_id", primary.realAccessJWT("u", primary.srv.URL, ""), true},
		{"goauth чужой client_id, aud=issuer", primary.realAccessJWT("u", primary.srv.URL, "foreign-app"), false},
		{"goauth чужой client_id, aud=omr-web", primary.realAccessJWT("u", "omr-web", "foreign-app"), false},
		{"legacy omr-ios", legacy.realAccessJWT("u", "omr-ios", "omr-ios"), true},
		{"legacy без client_id", legacy.realAccessJWT("u", "omr-ios", ""), true},
		{"legacy чужой client_id", legacy.realAccessJWT("u", "omr-ios", "foreign-app"), false},
	} {
		got, err := srv.accountFromRequest(bearerReq(tc.tok))
		if tc.ok && (err != nil || got == nil) {
			t.Errorf("%s: отклонён: %v", tc.name, err)
		}
		if !tc.ok && (err == nil || got != nil) {
			t.Errorf("%s: принят", tc.name)
		}
	}
}

type fakeAccountStore struct {
	mu         sync.Mutex
	byID       func(ctx context.Context, id int64) (*db.Account, error)
	byOIDC     func(ctx context.Context, subject, email string, verified bool, name string) (*db.Account, error)
	byAPIToken func(ctx context.Context, hash string) (*db.Account, error)
	oidcCalls  []oidcCall
}

type oidcCall struct {
	subject, email, name string
	verified             bool
}

func (f *fakeAccountStore) AccountByID(ctx context.Context, id int64) (*db.Account, error) {
	if f.byID != nil {
		return f.byID(ctx, id)
	}
	return nil, service.ErrNotFound
}

func (f *fakeAccountStore) AccountByOIDC(ctx context.Context, subject, email string, verified bool, name string) (*db.Account, error) {
	f.mu.Lock()
	f.oidcCalls = append(f.oidcCalls, oidcCall{subject: subject, email: email, verified: verified, name: name})
	f.mu.Unlock()
	if f.byOIDC != nil {
		return f.byOIDC(ctx, subject, email, verified, name)
	}
	return &db.Account{ID: 1}, nil
}

func (f *fakeAccountStore) AccountByAPIToken(ctx context.Context, hash string) (*db.Account, error) {
	if f.byAPIToken != nil {
		return f.byAPIToken(ctx, hash)
	}
	return nil, service.ErrNotFound
}

type realIdP struct {
	srv          *httptest.Server
	key          *rsa.PrivateKey
	userInfoHits atomic.Int32
	idToken      string
	accessToken  string
	userInfoFn   func(w http.ResponseWriter, r *http.Request)
}

func newRealIdP(t *testing.T) *realIdP {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &realIdP{key: k, accessToken: "at-secret-token-value"}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 p.srv.URL,
			"authorization_endpoint": p.srv.URL + "/authorize",
			"token_endpoint":         p.srv.URL + "/oauth/token",
			"jwks_uri":               p.srv.URL + "/jwks",
			"userinfo_endpoint":      p.srv.URL + "/userinfo",
			"end_session_endpoint":   p.srv.URL + "/end_session",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "k1",
				"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
			}},
		})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": p.accessToken,
			"id_token":     p.idToken,
			"token_type":   "bearer",
		})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		p.userInfoHits.Add(1)
		if p.userInfoFn != nil {
			p.userInfoFn(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	return p
}

func (p *realIdP) signTypJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signingInput := enc(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"}) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func captureDefaultSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func newTestOIDCServerWithoutDB(idp *realIdP, store accountLookup) *Server {
	cfg := &config.Config{
		SessionKey:     "0123456789abcdef0123456789abcdef",
		SSOMode:        "oidc",
		SSOIssuer:      idp.srv.URL,
		SSOClientID:    "omr-web",
		SSORedirectURL: "https://omr.example/auth/callback",
		SSOScopes:      "openid profile email",
	}
	srv := New(cfg, nil)
	srv.accountSvc = store
	return srv
}

func TestOIDCRealShapeGoauthAccessJWTAndNegativeMissingScope(t *testing.T) {
	logs := captureDefaultSlog(t)
	idp := newRealIdP(t)
	idp.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": "goauth-ios-1", "email": "ios@example.com", "email_verified": true})
	}
	store := &fakeAccountStore{
		byOIDC: func(_ context.Context, subject, email string, verified bool, _ string) (*db.Account, error) {
			return &db.Account{ID: 77}, nil
		},
	}
	srv := newTestOIDCServerWithoutDB(idp, store)

	// Реальная форма access JWT от goauth: typ=JWT, aud=[issuer], client_id="omr-ios", scope="openid profile email".
	validTok := idp.signTypJWT(t, map[string]any{
		"iss":       idp.srv.URL,
		"aud":       []string{idp.srv.URL},
		"sub":       "goauth-ios-1",
		"client_id": "omr-ios",
		"scope":     "openid profile email",
		"exp":       time.Now().Add(time.Hour).Unix(),
	})
	acc, err := srv.accountFromRequest(bearerReq(validTok))
	if err != nil || acc == nil || acc.ID != 77 {
		t.Fatalf("valid real-shape access JWT rejected: acc=%+v err=%v", acc, err)
	}

	// Негативный тест: отсутствие claim scope (и отсутствие openid) должно отклоняться 401 и логироваться без сырого JWT.
	for _, over := range []map[string]any{
		{"name": "no scope"},
		{"name": "profile email only", "scope": "profile email"},
	} {
		logs.Reset()
		claims := map[string]any{
			"iss":       idp.srv.URL,
			"aud":       []string{idp.srv.URL},
			"sub":       "goauth-ios-1",
			"client_id": "omr-ios",
			"exp":       time.Now().Add(time.Hour).Unix(),
		}
		if s, ok := over["scope"]; ok {
			claims["scope"] = s
		}
		badTok := idp.signTypJWT(t, claims)
		req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
		req.Header.Set("Authorization", "Bearer "+badTok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%v: HTTP %d, want 401", over["name"], rec.Code)
		}
		logOut := logs.String()
		if !strings.Contains(logOut, "request_id=") || !strings.Contains(logOut, "path=/api/jobs") || !strings.Contains(logOut, "openid") {
			t.Fatalf("%v: expected structured failure log, got: %s", over["name"], logOut)
		}
		if strings.Contains(logOut, badTok) || strings.Contains(logOut, "eyJ") {
			t.Fatalf("%v: raw JWT leaked into logs: %s", over["name"], logOut)
		}
	}
}

func TestOIDCCallbackUserInfoFallbackAndSubMismatch(t *testing.T) {
	logs := captureDefaultSlog(t)
	idp := newRealIdP(t)
	store := &fakeAccountStore{}
	srv := newTestOIDCServerWithoutDB(idp, store)

	runCallback := func(idClaims map[string]any) *httptest.ResponseRecorder {
		idp.idToken = idp.signTypJWT(t, idClaims)
		req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=good&state=st-1", nil)
		req.AddCookie(&http.Cookie{
			Name:  oidcStateCookie,
			Value: srv.sealState(oidcState{State: "st-1", Nonce: "n-1", Verifier: "ver-1", Next: "/", Exp: time.Now().Add(time.Hour).Unix()}),
		})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. id_token без email -> fallback /userinfo обогащает email, email_verified и name.
	idp.userInfoFn = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+idp.accessToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            "sub-enrich",
			"email":          "user@example.com",
			"email_verified": true,
			"name":           "Анна",
		})
	}
	rec := runCallback(map[string]any{
		"iss": idp.srv.URL, "aud": []string{"omr-web"}, "sub": "sub-enrich", "nonce": "n-1", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("callback enrich status = %d", rec.Code)
	}
	got := store.oidcCalls[len(store.oidcCalls)-1]
	if got.email != "user@example.com" || !got.verified || got.name != "Анна" {
		t.Fatalf("expected enriched claims in AccountByOIDC, got %+v", got)
	}

	// 2. Несовпадение sub в /userinfo не должно подменять claims.
	idp.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            "attacker-sub",
			"email":          "victim@example.com",
			"email_verified": true,
			"name":           "Evil",
		})
	}
	rec = runCallback(map[string]any{
		"iss": idp.srv.URL, "aud": []string{"omr-web"}, "sub": "sub-real", "nonce": "n-1", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("callback sub mismatch status = %d", rec.Code)
	}
	got = store.oidcCalls[len(store.oidcCalls)-1]
	if got.email != "" || got.verified || got.name != "" {
		t.Fatalf("claims must not be enriched on sub mismatch: %+v", got)
	}

	// 3. Ошибка /userinfo логируется slog.Warn без токена и не срывает вход по валидному id_token.
	logs.Reset()
	idp.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}
	rec = runCallback(map[string]any{
		"iss": idp.srv.URL, "aud": []string{"omr-web"}, "sub": "sub-fallback", "nonce": "n-1", "name": "Борис",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if rec.Code != http.StatusFound {
		t.Fatalf("callback userinfo error must still succeed: %d", rec.Code)
	}
	got = store.oidcCalls[len(store.oidcCalls)-1]
	if got.subject != "sub-fallback" || got.name != "Борис" || got.email != "" {
		t.Fatalf("unexpected fallback claims: %+v", got)
	}
	if logOut := logs.String(); !strings.Contains(logOut, "oidc userinfo failed") || strings.Contains(logOut, idp.accessToken) || strings.Contains(logOut, idp.idToken) {
		t.Fatalf("unexpected userinfo warning log: %s", logOut)
	}
}

func TestBearerFirstEncounterUserInfoAndBoundedCache(t *testing.T) {
	idp := newRealIdP(t)
	legacyIdP := newRealIdP(t)
	idp.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            "mobile-1",
			"email":          "linked@example.com",
			"email_verified": true,
			"name":           "Мобильный",
		})
	}
	legacyIdP.userInfoFn = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            "legacy-1",
			"email":          "legacy@example.com",
			"email_verified": true,
			"name":           "Legacy",
		})
	}
	store := &fakeAccountStore{}
	srv := newTestOIDCServerWithoutDB(idp, store)
	srv.oidcLegacy = &auth.Client{
		Issuer: legacyIdP.srv.URL, ClientID: oidcIOSClientID,
		AccessAudiences:  []string{"omr-web", oidcIOSClientID},
		AllowedClientIDs: []string{"omr-web", oidcIOSClientID},
	}

	tok1 := idp.signTypJWT(t, map[string]any{
		"iss": idp.srv.URL, "aud": []string{idp.srv.URL}, "sub": "mobile-1",
		"client_id": "omr-ios", "scope": "openid profile email", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := srv.accountFromRequest(bearerReq(tok1)); err != nil {
		t.Fatalf("first bearer: %v", err)
	}
	if _, err := srv.accountFromRequest(bearerReq(tok1)); err != nil {
		t.Fatalf("second bearer: %v", err)
	}
	if idp.userInfoHits.Load() != 1 {
		t.Fatalf("expected /userinfo called once for mobile-1, got %d", idp.userInfoHits.Load())
	}
	if len(store.oidcCalls) != 2 || store.oidcCalls[0].email != "linked@example.com" || !store.oidcCalls[0].verified || store.oidcCalls[1].email != "" {
		t.Fatalf("unexpected AccountByOIDC calls: %+v", store.oidcCalls)
	}

	// Legacy Bearer также один раз дочитывает /userinfo при отсутствии email.
	legacyTok := legacyIdP.signTypJWT(t, map[string]any{
		"iss": legacyIdP.srv.URL, "aud": []string{"omr-ios"}, "sub": "legacy-1",
		"scope": "openid", "exp": time.Now().Add(time.Hour).Unix(),
	})
	if _, err := srv.accountFromRequest(bearerReq(legacyTok)); err != nil {
		t.Fatalf("first legacy bearer: %v", err)
	}
	if _, err := srv.accountFromRequest(bearerReq(legacyTok)); err != nil {
		t.Fatalf("second legacy bearer: %v", err)
	}
	if legacyIdP.userInfoHits.Load() != 1 {
		t.Fatalf("expected legacy /userinfo called once, got %d", legacyIdP.userInfoHits.Load())
	}

	// Ограниченный кэш сбрасывается при достижении maxUserInfoSeen (4096) без утечки памяти.
	var bounded userInfoSeen
	for i := range maxUserInfoSeen {
		bounded.mark("k-" + url.QueryEscape(time.Duration(i).String()))
	}
	bounded.mark("overflow-key")
	bounded.mu.Lock()
	gotLen := len(bounded.subs)
	bounded.mu.Unlock()
	if gotLen != 1 || !bounded.has("overflow-key") {
		t.Fatalf("expected bounded cache reset to len=1 with overflow-key, got len=%d", gotLen)
	}
}

func TestHandleIndexAuthErrorsAndLogRedaction(t *testing.T) {
	logs := captureDefaultSlog(t)
	idp := newRealIdP(t)

	t.Run("absent_or_invalid_credentials_redirect_to_issuer", func(t *testing.T) {
		store := &fakeAccountStore{
			byID: func(_ context.Context, _ int64) (*db.Account, error) {
				return nil, service.ErrNotFound
			},
		}
		srv := newTestOIDCServerWithoutDB(idp, store)

		// 1. Нет cookie -> 302 редирект на issuer (своей страницы входа нет).
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp.srv.URL+"/authorize?") {
			t.Fatalf("no cookie: %d %s", rec.Code, rec.Body.String())
		}

		// 2. Невалидная cookie -> 302 редирект на issuer + Warn без сырого значения cookie.
		logs.Reset()
		badCookie := "999.9999999999.deadbeef-secret-cookie-val"
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: badCookie})
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp.srv.URL+"/authorize?") {
			t.Fatalf("invalid cookie: %d", rec.Code)
		}
		if out := logs.String(); !strings.Contains(out, "request_id=") || !strings.Contains(out, "path=/") || strings.Contains(out, badCookie) {
			t.Fatalf("bad cookie log check failed: %s", out)
		}

		// 3. Валидная cookie на удалённый аккаунт (ErrNotFound) -> 302 редирект на issuer.
		logs.Reset()
		validCookie := srv.cookieValue(42)
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: validCookie})
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp.srv.URL+"/authorize?") {
			t.Fatalf("missing account cookie: %d", rec.Code)
		}
		if out := logs.String(); strings.Contains(out, validCookie) {
			t.Fatalf("raw cookie leaked in logs: %s", out)
		}

		// 4. Невалидный Bearer JWT -> 302 редирект на issuer (не 503).
		badJWT := idp.signTypJWT(t, map[string]any{
			"iss": idp.srv.URL, "aud": []string{idp.srv.URL}, "sub": "u", "exp": time.Now().Add(time.Hour).Unix(),
		})
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+badJWT)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp.srv.URL+"/authorize?") {
			t.Fatalf("invalid JWT on index: %d", rec.Code)
		}

		// 5. Неизвестный непрозрачный API-токен (ErrNotFound) -> 302 редирект на issuer и Warn без сырого токена.
		logs.Reset()
		const opaqueTok = "opaque-secret-token-should-not-leak"
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+opaqueTok)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), idp.srv.URL+"/authorize?") {
			t.Fatalf("unknown opaque token on index: %d", rec.Code)
		}
		if out := logs.String(); !strings.Contains(out, "api token not found") || strings.Contains(out, opaqueTok) {
			t.Fatalf("unexpected opaque token warn log: %s", out)
		}
	})

	t.Run("infrastructure_db_error_returns_503", func(t *testing.T) {
		dbErr := errors.New("dial tcp 127.0.0.1:5432: connect: connection refused")
		store := &fakeAccountStore{
			byID: func(_ context.Context, _ int64) (*db.Account, error) {
				return nil, dbErr
			},
			byOIDC: func(_ context.Context, _, _ string, _ bool, _ string) (*db.Account, error) {
				return nil, dbErr
			},
			byAPIToken: func(_ context.Context, _ string) (*db.Account, error) {
				return nil, dbErr
			},
		}
		srv := newTestOIDCServerWithoutDB(idp, store)

		logs.Reset()
		cookieVal := srv.cookieValue(55)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: cookieVal})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("DB error on cookie index = %d, want 503", rec.Code)
		}
		out := logs.String()
		if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "request_id=") || !strings.Contains(out, "path=/") || !strings.Contains(out, "connection refused") {
			t.Fatalf("expected slog.Error with context, got: %s", out)
		}
		if strings.Contains(out, cookieVal) {
			t.Fatalf("raw cookie leaked into error log: %s", out)
		}

		logs.Reset()
		tok := idp.signTypJWT(t, map[string]any{
			"iss": idp.srv.URL, "aud": []string{idp.srv.URL}, "sub": "u-db-err", "email": "a@example.com",
			"scope": "openid", "exp": time.Now().Add(time.Hour).Unix(),
		})
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("DB error on bearer index = %d, want 503", rec.Code)
		}
		if out := logs.String(); !strings.Contains(out, "level=ERROR") || strings.Contains(out, tok) {
			t.Fatalf("unexpected error log on bearer DB failure: %s", out)
		}

		logs.Reset()
		const opaqueTok = "opaque-db-err-token"
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+opaqueTok)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("DB error on opaque token index = %d, want 503", rec.Code)
		}
		if out := logs.String(); !strings.Contains(out, "level=ERROR") || strings.Contains(out, opaqueTok) {
			t.Fatalf("unexpected error log on opaque token DB failure: %s", out)
		}
	})
}
