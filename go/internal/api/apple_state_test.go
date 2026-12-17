package api

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
)

const testAppleSessionKey = "0123456789abcdef0123456789abcdef"

func newAppleStateServer(t *testing.T, cfg *config.Config) (*Server, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(cfg, nil)
	srv.appleKeys = []appleKey{{kid: "test-key", n: key.N, e: key.E}}
	srv.appleKeysFetched = time.Now()
	return srv, key
}

func appleStartServer(t *testing.T) (*Server, *rsa.PrivateKey) {
	t.Helper()
	return newAppleStateServer(t, &config.Config{
		AppleClientID: "net.dieza.omr.test",
		SessionKey:    testAppleSessionKey,
	})
}

func validAppleIDClaims(nonce any) map[string]any {
	c := map[string]any{
		"sub": "001234.abcdef.0001",
		"aud": "net.dieza.omr.test",
		"iss": "https://appleid.apple.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	if nonce != nil {
		c["nonce"] = nonce
	}
	return c
}

func appleCallbackPost(srv *Server, idToken, state string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	form := url.Values{"id_token": {idToken}, "state": {state}}
	req := httptest.NewRequest(http.MethodPost, "/auth/apple", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// startAppleFlow вызывает /auth/apple/start и возвращает state и cookie привязки.
func startAppleFlow(t *testing.T, srv *Server, target string) (string, *http.Cookie) {
	t.Helper()
	rec := do(srv, http.MethodGet, target)
	if rec.Code != http.StatusFound {
		t.Fatalf("start: status %d, want 302", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("start: location: %v", err)
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatal("start: пустой state")
	}
	c := cookieByName(rec, appleStateCookie)
	if c == nil {
		t.Fatal("start: нет cookie " + appleStateCookie)
	}
	return state, c
}

func assertNoAccountCookie(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if c := cookieByName(rec, CookieName); c != nil {
		t.Fatalf("выдан %s=%q при отказе", CookieName, c.Value)
	}
}

func TestAppleStartRedirectsWithSignedStateAndNonce(t *testing.T) {
	srv, _ := appleStartServer(t)
	rec := do(srv, http.MethodGet, "/auth/apple/start?next=/jobs/7&app=1")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if loc.Host != "appleid.apple.com" || loc.Path != "/auth/authorize" {
		t.Fatalf("redirect = %s", loc)
	}
	q := loc.Query()
	if q.Get("response_mode") != "form_post" || q.Get("response_type") != "code id_token" ||
		q.Get("client_id") != "net.dieza.omr.test" || q.Get("redirect_uri") != "https://omr.dieza.net/auth/apple" {
		t.Fatalf("неверные параметры authorize: %v", q)
	}
	if q.Get("state") == "" || q.Get("nonce") == "" {
		t.Fatalf("пустые state/nonce: %v", q)
	}
	st, err := srv.openAppleState(q.Get("state"))
	if err != nil {
		t.Fatalf("openAppleState: %v", err)
	}
	if st.Next != "/jobs/7" || !st.App || st.Nonce != q.Get("nonce") {
		t.Fatalf("state = %+v, query nonce = %q", st, q.Get("nonce"))
	}
	now := time.Now().Unix()
	if st.Exp <= now || st.Exp > now+int64(oidcStateTTL/time.Second)+5 {
		t.Fatalf("Exp = %d, now = %d", st.Exp, now)
	}
	c := cookieByName(rec, appleStateCookie)
	if c == nil {
		t.Fatal("нет cookie " + appleStateCookie)
	}
	if c.Value != q.Get("state") || !c.HttpOnly || c.Path != "/auth/apple" || c.MaxAge != 600 {
		t.Fatalf("cookie привязки = %+v", c)
	}
	if !c.Secure || c.SameSite != http.SameSiteNoneMode {
		t.Fatalf("https должен давать Secure, SameSite=None: %+v", c)
	}

	// На http-стенде SameSite=None без Secure браузеры отвергают — нужен Lax.
	dev, _ := newAppleStateServer(t, &config.Config{
		AppleClientID:        "net.dieza.omr.test",
		SessionKey:           testAppleSessionKey,
		AllowInsecureCookies: true,
	})
	devRec := do(dev, http.MethodGet, "/auth/apple/start")
	devCookie := cookieByName(devRec, appleStateCookie)
	if devCookie == nil || devCookie.Secure || devCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("http-стенд: cookie = %+v", devCookie)
	}
}

func TestAppleStartRejectsUnsafeNextAndEmptyClientID(t *testing.T) {
	srv, _ := appleStartServer(t)
	state, _ := startAppleFlow(t, srv, "/auth/apple/start?next=//evil.example")
	st, err := srv.openAppleState(state)
	if err != nil {
		t.Fatalf("openAppleState: %v", err)
	}
	if st.Next != "/" {
		t.Fatalf("Next = %q, want \"/\"", st.Next)
	}

	noClient, _ := newAppleStateServer(t, &config.Config{SessionKey: testAppleSessionKey})
	rec := do(noClient, http.MethodGet, "/auth/apple/start")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("без AppleClientID: status = %d, want 404", rec.Code)
	}
	if rec.Header().Get("Location") != "" {
		t.Fatalf("без AppleClientID не должно быть редиректа: %q", rec.Header().Get("Location"))
	}
}

func TestAppleStartStateCannotBeForgedOrReusedAcrossKeys(t *testing.T) {
	srvA, _ := appleStartServer(t)
	srvB, _ := newAppleStateServer(t, &config.Config{
		AppleClientID: "net.dieza.omr.test",
		SessionKey:    "fedcba9876543210fedcba9876543210",
	})
	empty, _ := newAppleStateServer(t, &config.Config{AppleClientID: "net.dieza.omr.test"})

	sealed := srvA.sealAppleState(appleState{
		State: "s1", Nonce: "n1", Next: "/", Exp: time.Now().Add(time.Minute).Unix(),
	})
	if sealed == "" {
		t.Fatal("sealAppleState вернул пустое значение")
	}
	if _, err := srvA.openAppleState(sealed); err != nil {
		t.Fatalf("свой state не открылся: %v", err)
	}
	if _, err := srvB.openAppleState(sealed); err == nil {
		t.Fatal("state принят чужим SessionKey")
	}
	if _, err := empty.openAppleState(sealed); err == nil {
		t.Fatal("state принят при пустом SessionKey")
	}

	tampered := sealed[:len(sealed)-1]
	if strings.HasSuffix(sealed, "a") {
		tampered += "b"
	} else {
		tampered += "a"
	}
	if _, err := srvA.openAppleState(tampered); err == nil {
		t.Fatal("подделанный state принят")
	}

	if got := empty.sealAppleState(appleState{State: "s", Exp: time.Now().Unix() + 60}); got != "" {
		t.Fatalf("sealAppleState при пустом ключе = %q, want \"\"", got)
	}
	if _, err := empty.openAppleState(""); err == nil {
		t.Fatal("openAppleState(\"\") при пустом ключе не дал ошибку")
	}
	if _, err := srvA.openAppleState(""); err == nil {
		t.Fatal("openAppleState(\"\") не дал ошибку")
	}
}

func TestAppleCallbackRejectsForeignStateWithoutCookie(t *testing.T) {
	srv, key := appleStartServer(t)
	other, _ := newAppleStateServer(t, &config.Config{
		AppleClientID: "net.dieza.omr.test",
		SessionKey:    "fedcba9876543210fedcba9876543210",
	})
	idToken := signAppleJWT(t, key, validAppleIDClaims("nonce-1"))
	foreign := other.sealAppleState(appleState{
		State: "s", Nonce: "nonce-1", Next: "/", Exp: time.Now().Add(time.Minute).Unix(),
	})

	cases := map[string]string{
		"префикс web.":     "web.abc",
		"префикс app.":     "app.abc",
		"мусор":            "not-a-state",
		"чужой SessionKey": foreign,
	}
	for name, state := range cases {
		t.Run(name, func(t *testing.T) {
			rec := appleCallbackPost(srv, idToken, state)
			assertNoAccountCookie(t, rec)
			if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/auth/login") {
				t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestAppleCallbackRejectsExpiredStateWithoutCookie(t *testing.T) {
	srv, key := appleStartServer(t)
	state := srv.sealAppleState(appleState{
		State: "s-exp", Nonce: "nonce-exp", Next: "/", Exp: time.Now().Add(-time.Minute).Unix(),
	})
	idToken := signAppleJWT(t, key, validAppleIDClaims("nonce-exp"))
	rec := appleCallbackPost(srv, idToken, state, &http.Cookie{Name: appleStateCookie, Value: state})
	assertNoAccountCookie(t, rec)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/auth/login") {
		t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAppleCallbackRejectsNonceMismatchWithoutCookie(t *testing.T) {
	srv, key := appleStartServer(t)
	state := srv.sealAppleState(appleState{
		State: "s-nonce", Nonce: "nonce-A", Next: "/", Exp: time.Now().Add(time.Minute).Unix(),
	})
	binding := &http.Cookie{Name: appleStateCookie, Value: state}

	cases := map[string]any{
		"другой nonce":    "nonce-B",
		"нет nonce":       nil,
		"nonce не строка": 12345,
	}
	for name, nonce := range cases {
		t.Run(name, func(t *testing.T) {
			idToken := signAppleJWT(t, key, validAppleIDClaims(nonce))
			rec := appleCallbackPost(srv, idToken, state, binding)
			assertNoAccountCookie(t, rec)
			if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/auth/login") {
				t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestAppleCallbackAcceptsMatchingStateAndNonce(t *testing.T) {
	s := newTestStack(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&config.Config{
		StoragePath:   s.storage,
		SessionKey:    s.secret,
		AppleClientID: "net.dieza.omr.test",
	}, s.database)
	srv.appleKeys = []appleKey{{kid: "test-key", n: key.N, e: key.E}}
	srv.appleKeysFetched = time.Now()

	state, binding := startAppleFlow(t, srv, "/auth/apple/start?next=/jobs/7")
	st, err := srv.openAppleState(state)
	if err != nil {
		t.Fatalf("openAppleState: %v", err)
	}
	idToken := signAppleJWT(t, key, validAppleIDClaims(st.Nonce))

	form := url.Values{"id_token": {idToken}, "state": {state}}
	req := httptest.NewRequest(http.MethodPost, "/auth/apple?next=/evil", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(binding)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/jobs/7" {
		t.Fatalf("callback: status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
	acc := cookieByName(rec, CookieName)
	if acc == nil || acc.Value == "" {
		t.Fatal("нет cookie аккаунта после успешного входа")
	}
	if c := cookieByName(rec, appleStateCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie привязки должна гаситься: %+v", c)
	}
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM account_identity WHERE provider = 'apple' AND subject = #{sub}`,
		db.P("sub", "001234.abcdef.0001")); n != 1 {
		t.Fatalf("account_identity apple: %d", n)
	}
}

func TestAppleCallbackRejectsStateWithoutBindingCookie(t *testing.T) {
	srv, key := appleStartServer(t)
	state, _ := startAppleFlow(t, srv, "/auth/apple/start?next=/jobs/7")
	st, err := srv.openAppleState(state)
	if err != nil {
		t.Fatalf("openAppleState: %v", err)
	}
	idToken := signAppleJWT(t, key, validAppleIDClaims(st.Nonce))
	rec := appleCallbackPost(srv, idToken, state)
	assertNoAccountCookie(t, rec)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/auth/login") {
		t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAppleCallbackRejectsMismatchedBindingCookie(t *testing.T) {
	srv, key := appleStartServer(t)
	stateA, _ := startAppleFlow(t, srv, "/auth/apple/start?next=/jobs/7")
	stateB, _ := startAppleFlow(t, srv, "/auth/apple/start?next=/jobs/8")
	if stateA == stateB {
		t.Fatal("два /start выдали одинаковый state")
	}
	st, err := srv.openAppleState(stateA)
	if err != nil {
		t.Fatalf("openAppleState: %v", err)
	}
	idToken := signAppleJWT(t, key, validAppleIDClaims(st.Nonce))
	rec := appleCallbackPost(srv, idToken, stateA, &http.Cookie{Name: appleStateCookie, Value: stateB})
	assertNoAccountCookie(t, rec)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/auth/login") {
		t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
	}
}
