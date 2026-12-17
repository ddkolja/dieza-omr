package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
)

type fakeSSO struct {
	srv   *httptest.Server
	key   *rsa.PrivateKey
	nonce string // nonce из последнего authorize-запроса
	sub   string
	email string

	// публичный клиент: token endpoint требует отсутствия Basic и client_id=omr-web в теле;
	// lastAuth/lastClientID — что пришло в последнем запросе к token endpoint.
	public       bool
	lastAuth     string
	lastClientID string
}

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newFakeSSO(t *testing.T) *fakeSSO {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSSO{key: k, sub: "sso-user-1", email: "anna@example.com"}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/oauth2/auth",
			"token_endpoint": f.srv.URL + "/oauth2/token", "jwks_uri": f.srv.URL + "/keys", "end_session_endpoint": f.srv.URL + "/logout"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "n": b64u(k.N.Bytes()), "e": b64u(big.NewInt(int64(k.E)).Bytes())}}})
	})
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.lastAuth, f.lastClientID = r.Header.Get("Authorization"), r.PostForm.Get("client_id")
		if f.public && (f.lastAuth != "" || f.lastClientID != "omr-web") {
			w.WriteHeader(400)
			return
		}
		if r.Form.Get("code") != "good" || r.Form.Get("code_verifier") == "" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "refresh_token": "rt", "token_type": "bearer",
			"id_token": f.jwt(map[string]any{"iss": f.srv.URL, "aud": []string{"omr-web"}, "sub": f.sub, "nonce": f.nonce,
				"email": f.email, "email_verified": true, "name": "Анна", "exp": time.Now().Add(time.Hour).Unix()})})
	})
	return f
}

func (f *fakeSSO) jwt(claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
	c, _ := json.Marshal(claims)
	in := b64u(h) + "." + b64u(c)
	sum := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	return in + "." + b64u(sig)
}

func oidcServer(t *testing.T) (*Server, *fakeSSO, testStack) {
	return oidcServerCfg(t, nil)
}

// oidcServerCfg — oidcServer с правкой конфигурации до создания Server (публичный клиент, legacy issuer и т.п.).
func oidcServerCfg(t *testing.T, mutate func(*config.Config, *fakeSSO)) (*Server, *fakeSSO, testStack) {
	t.Helper()
	s := newTestStack(t)
	f := newFakeSSO(t)
	cfg := &config.Config{StoragePath: s.storage, SessionKey: s.secret, SSOMode: "oidc", SSOIssuer: f.srv.URL, SSOClientID: "omr-web",
		SSOClientSecret: "secret", SSORedirectURL: "https://omr.example/auth/callback", SSOScopes: "openid profile email"}
	if mutate != nil {
		mutate(cfg, f)
	}
	return New(cfg, s.database), f, s
}

func do(srv *Server, method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func cookieByName(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// begin выполняет /auth/login и возвращает cookie состояния и параметры запроса к SSO.
func begin(t *testing.T, srv *Server, f *fakeSSO, next string) (*http.Cookie, url.Values) {
	t.Helper()
	rec := do(srv, "GET", "/auth/login?next="+url.QueryEscape(next))
	if rec.Code != http.StatusFound {
		t.Fatalf("login: %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if !strings.HasPrefix(loc.String(), f.srv.URL+"/oauth2/auth?") {
		t.Fatalf("redirect: %s", loc)
	}
	st := cookieByName(rec, oidcStateCookie)
	if st == nil || !st.HttpOnly || !st.Secure {
		t.Fatalf("cookie состояния: %+v", st)
	}
	q := loc.Query()
	if q.Get("code_challenge_method") != "S256" {
		t.Fatal("нет PKCE")
	}
	f.nonce = q.Get("nonce")
	return st, q
}

func TestOIDCLoginCallbackFlow(t *testing.T) {
	srv, f, s := oidcServer(t)
	st, q := begin(t, srv, f, "/admin/access?x=1")

	rec := do(srv, "GET", "/auth/callback?code=good&state="+url.QueryEscape(q.Get("state")), st)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/access?x=1" {
		t.Fatalf("callback: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	acc := cookieByName(rec, CookieName)
	if acc == nil || acc.Value == "" || !acc.HttpOnly || !acc.Secure {
		t.Fatalf("cookie аккаунта: %+v", acc)
	}
	if c := cookieByName(rec, oidcStateCookie); c == nil || c.MaxAge >= 0 {
		t.Fatal("cookie состояния должна гаситься")
	}
	if f.lastAuth == "" || f.lastClientID != "omr-web" {
		t.Fatalf("конфиденциальный клиент: Basic=%q client_id=%q", f.lastAuth, f.lastClientID)
	}
	// с этим cookie человек вошёл
	if got, err := srv.accountFromRequest(httptest.NewRequest("GET", "/", nil).WithContext(t.Context())); err == nil {
		t.Fatalf("без cookie не должно быть входа: %+v", got)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(acc)
	if got, err := srv.accountFromRequest(req); err != nil || got == nil {
		t.Fatalf("вход по cookie: %v", err)
	}
	_ = s
}

func TestOIDCCallbackRejects(t *testing.T) {
	srv, f, _ := oidcServer(t)
	st, q := begin(t, srv, f, "/")
	state := url.QueryEscape(q.Get("state"))

	if rec := do(srv, "GET", "/auth/callback?code=good&state=other", st); rec.Code != http.StatusBadRequest || cookieByName(rec, CookieName) != nil {
		t.Errorf("чужой state: %d", rec.Code)
	}
	if rec := do(srv, "GET", "/auth/callback?code=good&state="+state); rec.Code != http.StatusFound || cookieByName(rec, CookieName) != nil {
		t.Errorf("без cookie состояния: %d", rec.Code)
	}
	forged := &http.Cookie{Name: oidcStateCookie, Value: srv.sealState(oidcState{State: q.Get("state"), Exp: time.Now().Add(time.Hour).Unix()}) + "0"}
	if rec := do(srv, "GET", "/auth/callback?code=good&state="+state, forged); rec.Code != http.StatusBadRequest {
		t.Errorf("подделанная подпись: %d", rec.Code)
	}
	expired := &http.Cookie{Name: oidcStateCookie, Value: srv.sealState(oidcState{State: q.Get("state"), Exp: time.Now().Add(-time.Minute).Unix()})}
	if rec := do(srv, "GET", "/auth/callback?code=good&state="+state, expired); rec.Code != http.StatusBadRequest {
		t.Errorf("просроченное состояние: %d", rec.Code)
	}
	if rec := do(srv, "GET", "/auth/callback?code=bad&state="+state, st); rec.Code < 400 || cookieByName(rec, CookieName) != nil {
		t.Errorf("неверный code: %d", rec.Code)
	}
	f.nonce = "evil" // IdP вернул id_token с чужим nonce
	if rec := do(srv, "GET", "/auth/callback?code=good&state="+state, st); rec.Code != http.StatusUnauthorized || cookieByName(rec, CookieName) != nil {
		t.Errorf("чужой nonce: %d", rec.Code)
	}
}

func TestOIDCNextIsLocalOnly(t *testing.T) {
	srv, f, _ := oidcServer(t)
	for _, evil := range []string{"https://evil.example/", "//evil.example", "/\\evil.example", ""} {
		st, q := begin(t, srv, f, evil)
		rec := do(srv, "GET", "/auth/callback?code=good&state="+url.QueryEscape(q.Get("state")), st)
		if rec.Header().Get("Location") != "/" {
			t.Errorf("next=%q: редирект на %q", evil, rec.Header().Get("Location"))
		}
	}
}

func TestOIDCBearerAccessToken(t *testing.T) {
	srv, f, _ := oidcServer(t)
	mk := func(over map[string]any) string {
		c := map[string]any{"iss": f.srv.URL, "aud": []string{"omr-ios"}, "sub": "ios-user", "scope": "openid email",
			"email": "ios@example.com", "exp": time.Now().Add(time.Hour).Unix()}
		for k, v := range over {
			c[k] = v
		}
		return f.jwt(c)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+mk(nil))
	if acc, err := srv.accountFromRequest(req); err != nil || acc == nil {
		t.Fatalf("валидный access-токен: %v", err)
	}
	for name, tok := range map[string]string{"чужой aud": mk(map[string]any{"aud": []string{"games"}}), "просрочен": mk(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		if _, err := srv.accountFromRequest(req); err == nil {
			t.Errorf("%s: принят", name)
		}
	}
}

func TestOIDCModeIgnoresLegacyCookiesAndRedirects(t *testing.T) {
	srv, _, _ := oidcServer(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "sid", Value: "anything"})
	req.AddCookie(&http.Cookie{Name: "dn_sso", Value: "anything"})
	if acc, err := srv.accountFromRequest(req); err == nil || acc != nil {
		t.Fatalf("legacy-cookie в режиме oidc не должны давать вход")
	}
	rec := do(srv, "GET", "/admin/access")
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || loc != "/auth/login?next=%2Fadmin%2Faccess" {
		t.Fatalf("withAuthPage: %d %q", rec.Code, loc)
	}
	rec = do(srv, "GET", "/auth/logout")
	if !strings.Contains(rec.Header().Get("Location"), "/logout?") || !strings.Contains(rec.Header().Get("Location"), "post_logout_redirect_uri") {
		t.Fatalf("logout: %q", rec.Header().Get("Location"))
	}
}

func TestLegacyModeCallbackIsNotFound(t *testing.T) {
	s := newTestStack(t)
	srv := New(&config.Config{StoragePath: s.storage}, s.database)
	if rec := do(srv, "GET", "/auth/callback?code=x&state=y"); rec.Code != http.StatusNotFound {
		t.Fatalf("legacy: %d", rec.Code)
	}
}

func TestOIDCLoginPageSingleButton(t *testing.T) {
	srv, f, _ := oidcServer(t)
	// Своей страницы входа в OIDC-режиме нет: сразу редирект на issuer.
	rec := do(srv, "GET", "/?next="+url.QueryEscape("https://omr.dieza.net/admin/access"))
	if rec.Code != http.StatusFound {
		t.Fatalf("страница входа осталась: %d %s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, f.srv.URL+"/oauth2/auth?") {
		t.Fatalf("редирект на issuer: %q", loc)
	}
	if st := cookieByName(rec, oidcStateCookie); st == nil {
		t.Fatal("нет cookie состояния oidc")
	}
	rec = do(srv, "GET", "/?next="+url.QueryEscape("https://evil.example/x"))
	if rec.Code != http.StatusFound {
		t.Fatalf("чужой next: %d", rec.Code)
	}
	if strings.Contains(rec.Header().Get("Location"), "evil.example") {
		t.Fatalf("чужой next утёк в Location: %s", rec.Header().Get("Location"))
	}
}
