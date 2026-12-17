package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type idp struct {
	srv     *httptest.Server
	key     *rsa.PrivateKey
	kid     string
	jwksHit atomic.Int32
	idToken string // что вернёт token endpoint
	public  bool   // token endpoint для публичного клиента: без Basic, client_id в теле

	// последний запрос к token endpoint (читать после возврата Exchange)
	gotAuth string
	gotForm url.Values
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newIdP(t *testing.T) *idp {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &idp{key: k, kid: "k1"}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/oauth2/auth", "token_endpoint": p.srv.URL + "/oauth2/token",
			"jwks_uri": p.srv.URL + "/oauth2/keys", "end_session_endpoint": p.srv.URL + "/logout", "userinfo_endpoint": p.srv.URL + "/userinfo",
		})
	})
	mux.HandleFunc("/oauth2/keys", func(w http.ResponseWriter, _ *http.Request) {
		p.jwksHit.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.kid,
			"n": b64(p.key.N.Bytes()), "e": b64(big.NewInt(int64(p.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		u, pw, _ := r.BasicAuth()
		_ = r.ParseForm()
		p.gotAuth, p.gotForm = r.Header.Get("Authorization"), r.PostForm
		credsOK := u == "omr-web" && pw == "secret" && (r.Form.Get("client_id") == "" || r.Form.Get("client_id") == u)
		if p.public {
			credsOK = p.gotAuth == "" && r.Form.Get("client_id") == "omr-web"
		}
		if !credsOK || r.Form.Get("code") != "good-code" || r.Form.Get("code_verifier") == "" ||
			r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("redirect_uri") != "https://omr.example/auth/callback" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "id_token": p.idToken, "refresh_token": "rt", "expires_in": 900, "token_type": "bearer"})
	})
	return p
}

func (p *idp) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	return p.signWith(t, p.key, p.kid, "RS256", claims)
}

func (p *idp) signWith(t *testing.T, key *rsa.PrivateKey, kid, alg string, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": alg, "typ": "JWT", "kid": kid})
	c, _ := json.Marshal(claims)
	in := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + b64(sig)
}

func (p *idp) client() *Client {
	return &Client{Issuer: p.srv.URL, ClientID: "omr-web", ClientSecret: "secret", RedirectURL: "https://omr.example/auth/callback",
		Scopes: "openid profile email offline_access", AccessAudiences: []string{"omr-web", "omr-ios"}}
}

func idClaims(p *idp, over map[string]any) map[string]any {
	c := map[string]any{"iss": p.srv.URL, "aud": []string{"omr-web"}, "sub": "u-1", "exp": time.Now().Add(time.Hour).Unix(),
		"iat": time.Now().Unix(), "nonce": "n-1", "email": "a@example.com", "email_verified": true, "name": "Анна"}
	for k, v := range over {
		c[k] = v
	}
	return c
}

func TestAuthCodeURLHasPKCE(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	u, err := c.AuthCodeURL(context.Background(), "st", "no", "verifier-123456789012345678901234567890123")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := pu.Query()
	if !strings.HasPrefix(u, p.srv.URL+"/oauth2/auth?") || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("state") != "st" || q.Get("nonce") != "no" || q.Get("client_id") != "omr-web" || q.Get("response_type") != "code" ||
		q.Get("redirect_uri") != "https://omr.example/auth/callback" || q.Get("scope") != "openid profile email offline_access" {
		t.Fatalf("auth url: %s", u)
	}
	if q.Get("code_challenge") == "verifier-123456789012345678901234567890123" {
		t.Fatal("challenge не должен совпадать с verifier")
	}
	if q.Has("idp_hint") {
		t.Fatalf("AuthCodeURL без hint не должен добавлять idp_hint: %s", u)
	}

	uHint, err := c.AuthCodeURLWithHint(context.Background(), "st", "no", "verifier-123456789012345678901234567890123", "google")
	if err != nil {
		t.Fatal(err)
	}
	puHint, _ := url.Parse(uHint)
	if got := puHint.Query().Get("idp_hint"); got != "google" {
		t.Fatalf("AuthCodeURLWithHint idp_hint = %q, want google (%s)", got, uHint)
	}
}

func TestPKCEVerifier(t *testing.T) {
	a, err := PKCEVerifier()
	b, _ := PKCEVerifier()
	if err != nil || len(a) < 43 || a == b {
		t.Fatalf("verifier: %q %q %v", a, b, err)
	}
}

func TestExchangeAndVerifyIDToken(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	p.idToken = p.sign(t, idClaims(p, nil))
	ctx := context.Background()
	tok, err := c.Exchange(ctx, "good-code", "verifier-xyz")
	if err != nil || tok.AccessToken != "at" || tok.RefreshToken != "rt" {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	cl, err := c.VerifyIDToken(ctx, tok.IDToken, "n-1")
	if err != nil || cl.Subject != "u-1" || cl.Email != "a@example.com" || !cl.EmailVerified || cl.Name != "Анна" {
		t.Fatalf("verify: %+v %v", cl, err)
	}
	if _, err := c.Exchange(ctx, "bad-code", "v"); err == nil {
		t.Fatal("неверный code должен давать ошибку")
	}
}

func TestVerifyIDTokenRejects(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	ctx := context.Background()
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	good := strings.Split(p.sign(t, idClaims(p, nil)), ".")
	cases := map[string]string{
		"wrong nonce":   p.sign(t, idClaims(p, map[string]any{"nonce": "evil"})),
		"missing nonce": p.sign(t, idClaims(p, map[string]any{"nonce": ""})),
		"wrong aud":     p.sign(t, idClaims(p, map[string]any{"aud": []string{"someone-else"}})),
		"wrong iss":     p.sign(t, idClaims(p, map[string]any{"iss": "https://evil.example"})),
		"expired":       p.sign(t, idClaims(p, map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})),
		"no sub":        p.sign(t, idClaims(p, map[string]any{"sub": ""})),
		"foreign key":   p.signWith(t, other, p.kid, "RS256", idClaims(p, nil)),
		"alg none":      b64([]byte(`{"alg":"none","kid":"k1"}`)) + "." + b64([]byte(`{"iss":"x"}`)) + ".",
		"alg HS256":     p.signWith(t, p.key, p.kid, "HS256", idClaims(p, nil)),
		"garbage":       "not.a.jwt",
		"tampered payload": good[0] + "." +
			b64([]byte(`{"iss":"`+p.srv.URL+`","aud":"omr-web","sub":"admin","exp":99999999999,"nonce":"n-1"}`)) + "." + good[2],
	}
	for name, tok := range cases {
		if _, err := c.VerifyIDToken(ctx, tok, "n-1"); err == nil {
			t.Errorf("%s: токен принят", name)
		}
	}
	// aud строкой допустим
	if _, err := c.VerifyIDToken(ctx, p.sign(t, idClaims(p, map[string]any{"aud": "omr-web"})), "n-1"); err != nil {
		t.Errorf("aud строкой: %v", err)
	}
}

func TestJWKSCacheAndRotation(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	ctx := context.Background()
	if _, err := c.VerifyIDToken(ctx, p.sign(t, idClaims(p, nil)), "n-1"); err != nil {
		t.Fatal(err)
	}
	hits := p.jwksHit.Load()
	if _, err := c.VerifyIDToken(ctx, p.sign(t, idClaims(p, nil)), "n-1"); err != nil || p.jwksHit.Load() != hits {
		t.Fatalf("второй вызов должен идти из кэша: hits %d→%d err=%v", hits, p.jwksHit.Load(), err)
	}
	// ротация: новый ключ с новым kid; кэш свежий, но kid неизвестен → один перезапрос
	nk, _ := rsa.GenerateKey(rand.Reader, 2048)
	p.key, p.kid = nk, "k2"
	c.mu.Lock()
	c.lastRefetch = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	if _, err := c.VerifyIDToken(ctx, p.sign(t, idClaims(p, nil)), "n-1"); err != nil {
		t.Fatalf("после ротации ключа: %v", err)
	}
	// неизвестный kid не должен позволять долбить IdP: перезапросы не чаще раза в минуту
	hits = p.jwksHit.Load()
	for i := 0; i < 5; i++ {
		_, _ = c.VerifyIDToken(ctx, p.signWith(t, nk, "unknown", "RS256", idClaims(p, nil)), "n-1")
	}
	if p.jwksHit.Load() > hits+1 {
		t.Fatalf("JWKS перезапрошен %d раз за серию неизвестных kid", p.jwksHit.Load()-hits)
	}
}

func TestVerifyAccessToken(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	ctx := context.Background()
	acc := func(over map[string]any) map[string]any {
		m := map[string]any{"iss": p.srv.URL, "aud": []string{"omr-ios"}, "sub": "u-1", "exp": time.Now().Add(time.Hour).Unix(),
			"scope": "openid profile email", "email": "a@example.com"}
		for k, v := range over {
			m[k] = v
		}
		return m
	}
	cl, err := c.VerifyAccessToken(ctx, p.sign(t, acc(nil)))
	if err != nil || cl.Subject != "u-1" {
		t.Fatalf("валидный access: %+v %v", cl, err)
	}
	if _, err := c.VerifyAccessToken(ctx, p.sign(t, acc(map[string]any{"scp": []string{"openid"}, "scope": nil}))); err != nil {
		t.Errorf("scp массивом: %v", err)
	}
	for name, claims := range map[string]map[string]any{
		"aud чужой":  acc(map[string]any{"aud": []string{"games"}}),
		"без openid": acc(map[string]any{"scope": "profile"}),
		"просрочен":  acc(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}),
		"iss чужой":  acc(map[string]any{"iss": "https://evil.example"}),
	} {
		if _, err := c.VerifyAccessToken(ctx, p.sign(t, claims)); err == nil {
			t.Errorf("%s: принят", name)
		}
	}
}

// Реальная форма токенов goauth: access — scope без email, aud = issuer, client_id; email живёт в id_token.
func TestVerifyAccessTokenRealShapeAndClientAllowlist(t *testing.T) {
	p := newIdP(t)
	c := p.client()
	c.AccessAudiences = []string{p.srv.URL, "omr-web", "omr-ios"}
	c.AllowedClientIDs = []string{"omr-web", "omr-ios"}
	ctx := context.Background()
	acc := func(over map[string]any) string {
		m := map[string]any{"iss": p.srv.URL, "aud": []string{p.srv.URL}, "sub": "u-1", "exp": time.Now().Add(time.Hour).Unix(),
			"scope": "openid", "client_id": "omr-web"}
		for k, v := range over {
			if v == nil {
				delete(m, k)
				continue
			}
			m[k] = v
		}
		return p.sign(t, m)
	}

	cl, err := c.VerifyAccessToken(ctx, acc(nil))
	if err != nil || cl.Subject != "u-1" || cl.Email != "" || cl.EmailVerified || cl.ClientID != "omr-web" {
		t.Fatalf("access без email, scope=openid: %+v %v", cl, err)
	}
	// id_token той же сессии несёт email — Bearer-путь его не видит, вход по коду видит
	p.idToken = p.sign(t, idClaims(p, nil))
	tok, err := c.Exchange(ctx, "good-code", "verifier-xyz")
	if err != nil {
		t.Fatal(err)
	}
	if icl, err := c.VerifyIDToken(ctx, tok.IDToken, "n-1"); err != nil || icl.Email != "a@example.com" || !icl.EmailVerified {
		t.Fatalf("id_token с email: %+v %v", icl, err)
	}

	for _, ok := range []map[string]any{
		{"client_id": "omr-ios"},
		{"client_id": nil},                             // старый SSO: клейма нет
		{"client_id": nil, "aud": []string{"omr-ios"}}, // старый SSO: aud = client_id
		{"client_id": "omr-web", "aud": []string{"omr-web"}},
	} {
		if _, err := c.VerifyAccessToken(ctx, acc(ok)); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for name, over := range map[string]map[string]any{
		"чужой client_id, aud=issuer":  {"client_id": "foreign-app"},
		"чужой client_id, aud=omr-ios": {"client_id": "games", "aud": []string{"omr-ios"}},
	} {
		if _, err := c.VerifyAccessToken(ctx, acc(over)); err == nil {
			t.Errorf("%s: принят", name)
		}
	}
}

func TestEndSessionURL(t *testing.T) {
	p := newIdP(t)
	u, err := p.client().EndSessionURL(context.Background(), "", "https://omr.example/")
	if err != nil || !strings.HasPrefix(u, p.srv.URL+"/logout?") || !strings.Contains(u, "post_logout_redirect_uri=https%3A%2F%2Fomr.example%2F") {
		t.Fatalf("end session: %q %v", u, err)
	}
}

func TestUserInfo(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var userInfoHandler http.HandlerFunc
	var discHandler http.HandlerFunc
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p := &idp{srv: srv, key: k, kid: "k1"}
	discHandler = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/oauth2/auth",
			"token_endpoint":         srv.URL + "/oauth2/token",
			"jwks_uri":               srv.URL + "/oauth2/keys",
			"userinfo_endpoint":      srv.URL + "/userinfo",
		})
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		discHandler(w, r)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		userInfoHandler(w, r)
	})

	ctx := context.Background()
	c := p.client()

	// Пустой access_token отклоняется без HTTP-вызова.
	if _, err := c.UserInfo(ctx, ""); err == nil {
		t.Fatal("пустой accessToken должен отклоняться")
	}

	// Успешный ответ 200 с Authorization: Bearer и валидным sub.
	userInfoHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-at" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            "u-1",
			"email":          "anna@example.com",
			"email_verified": true,
			"name":           "Анна",
		})
	}
	cl, err := c.UserInfo(ctx, "good-at")
	if err != nil {
		t.Fatalf("UserInfo(valid): %v", err)
	}
	if cl.Subject != "u-1" || cl.Email != "anna@example.com" || !cl.EmailVerified || cl.Name != "Анна" {
		t.Fatalf("UserInfo claims: %+v", cl)
	}

	// HTTP 401 отклоняется.
	if _, err := c.UserInfo(ctx, "bad-at"); err == nil {
		t.Fatal("ожидалась ошибка при HTTP 401")
	}

	// Пустой sub отклоняется.
	userInfoHandler = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"email": "anna@example.com", "email_verified": true})
	}
	if _, err := c.UserInfo(ctx, "good-at"); err == nil {
		t.Fatal("ожидалась ошибка при пустом sub")
	}

	// Некорректный JSON отклоняется.
	userInfoHandler = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}
	if _, err := c.UserInfo(ctx, "good-at"); err == nil {
		t.Fatal("ожидалась ошибка при некорректном JSON")
	}

	// Отсутствующий userinfo_endpoint возвращает ErrUserInfoUnsupported.
	cNoUI := p.client()
	discHandler = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/oauth2/auth",
			"token_endpoint":         srv.URL + "/oauth2/token",
			"jwks_uri":               srv.URL + "/oauth2/keys",
		})
	}
	if _, err := cNoUI.UserInfo(ctx, "good-at"); !errors.Is(err, ErrUserInfoUnsupported) {
		t.Fatalf("ожидалась ErrUserInfoUnsupported, получено: %v", err)
	}
}
