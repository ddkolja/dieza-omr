package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
)

func signWithRawSecret(body, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + hex.EncodeToString(mac.Sum(nil))
}

func sealStateWithRawSecret(st oidcState, secret string) string {
	raw, _ := json.Marshal(st)
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("oidc-state." + body))
	return body + "." + hex.EncodeToString(mac.Sum(nil))
}

func TestSessionKeySigningAndRejectsForgedSecrets(t *testing.T) {
	const sessionKey = "0123456789abcdef0123456789abcdef"
	const legacyEnvSecret = "legacy-omr-secret-should-be-ignored"
	t.Setenv("OMR_SECRET", legacyEnvSecret)

	srv := New(&config.Config{SessionKey: sessionKey}, nil)

	// Валидная cookie аккаунта подписывается строго SessionKey.
	val := srv.cookieValue(42)
	if id, err := srv.fromCookie(val); err != nil || id != 42 {
		t.Fatalf("fromCookie(valid) = (%d, %v), want (42, nil)", id, err)
	}

	// Подделка пустым ключом (эксплоит SEC при пустом OMR_SECRET) и старым OMR_SECRET должна отклоняться.
	exp := time.Now().Add(time.Hour).Unix()
	body := fmt.Sprintf("1.%d", exp)
	for name, secret := range map[string]string{
		"empty secret":      "",
		"legacy OMR_SECRET": legacyEnvSecret,
	} {
		forged := signWithRawSecret(body, secret)
		if _, err := srv.fromCookie(forged); err == nil {
			t.Errorf("fromCookie accepted cookie signed with %s", name)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: forged})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/me with %s cookie = %d, want 401", name, rec.Code)
		}
	}

	// OIDC state также подписывается только SessionKey.
	st := oidcState{State: "st-1", Nonce: "n-1", Verifier: "v-1", Next: "/", Exp: exp}
	sealed := srv.sealState(st)
	opened, err := srv.openState(sealed)
	if err != nil || opened.State != "st-1" || opened.Nonce != "n-1" {
		t.Fatalf("openState(valid) = (%+v, %v)", opened, err)
	}
	for name, secret := range map[string]string{
		"empty secret":      "",
		"legacy OMR_SECRET": legacyEnvSecret,
	} {
		if _, err := srv.openState(sealStateWithRawSecret(st, secret)); err == nil {
			t.Errorf("openState accepted state signed with %s", name)
		}
	}

	// Сервер без SessionKey не подписывает и не принимает подписи пустым ключом.
	emptySrv := &Server{cfg: &config.Config{}}
	if got := emptySrv.cookieValue(1); got != "" {
		t.Errorf("empty SessionKey produced cookie %q", got)
	}
	if got := emptySrv.sealState(st); got != "" {
		t.Errorf("empty SessionKey produced state %q", got)
	}
	if got := emptySrv.newToken(&db.Account{ID: 1}); got != "" {
		t.Errorf("empty SessionKey produced token %q", got)
	}
	if _, err := emptySrv.fromCookie(signWithRawSecret(body, "")); err == nil {
		t.Error("empty SessionKey accepted empty-key cookie")
	}
	if _, err := emptySrv.openState(sealStateWithRawSecret(st, "")); err == nil {
		t.Error("empty SessionKey accepted empty-key state")
	}

	// newToken подписывает исключительно SessionKey.
	tok := srv.newToken(&db.Account{ID: 7})
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected token format: %q", tok)
	}
	wantTok := signWithRawSecret(parts[0]+"."+parts[1], sessionKey)
	if tok != wantTok {
		t.Fatalf("newToken signed with unexpected key: got %q, want %q", tok, wantTok)
	}
}

func telegramSign(botToken, checkStr string) string {
	secretKey := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(checkStr))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyTelegramSortedCheckString(t *testing.T) {
	// Эталонный порядок полей из документации Telegram Login Widget (алфавитный порядок ключей).
	sample := map[string]string{
		"username":   "durov",
		"id":         "123456",
		"first_name": "Pavel",
		"auth_date":  "1519820000",
	}
	const wantOfficial = "auth_date=1519820000\nfirst_name=Pavel\nid=123456\nusername=durov"
	if got := telegramCheckString(sample); got != wantOfficial {
		t.Fatalf("telegramCheckString(official sample) = %q, want %q", got, wantOfficial)
	}

	const botToken = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
	t.Setenv("TELEGRAM_BOT_TOKEN", botToken)
	srv := &Server{cfg: &config.Config{SessionKey: "0123456789abcdef0123456789abcdef"}}

	now := strconv.FormatInt(time.Now().Unix(), 10)
	fields := map[string]string{
		"id":         "123456",
		"first_name": "Pavel",
		"last_name":  "Durov",
		"username":   "durov",
		"photo_url":  "https://t.me/i/userpic/320/durov.jpg",
		"auth_date":  now,
	}
	checkStr := telegramCheckString(fields)
	wantFull := fmt.Sprintf("auth_date=%s\nfirst_name=Pavel\nid=123456\nlast_name=Durov\nphoto_url=https://t.me/i/userpic/320/durov.jpg\nusername=durov", now)
	if checkStr != wantFull {
		t.Fatalf("telegramCheckString(full) = %q, want %q", checkStr, wantFull)
	}

	params := url.Values{}
	for k, v := range fields {
		params.Set(k, v)
	}
	params.Set("hash", telegramSign(botToken, checkStr))

	// Повторные вызовы исключают случайный успех при обходе map.
	for i := range 50 {
		u := srv.verifyTelegram(params)
		if u == nil || u.ID != 123456 || u.Name != "Pavel Durov" {
			t.Fatalf("iteration %d: verifyTelegram = %+v", i, u)
		}
	}

	badHash := url.Values{}
	for k, v := range params {
		badHash[k] = v
	}
	badHash.Set("hash", strings.Repeat("0", 64))
	if u := srv.verifyTelegram(badHash); u != nil {
		t.Fatalf("expected nil on invalid hash, got %+v", u)
	}

	expiredFields := map[string]string{
		"id":         "123456",
		"first_name": "Pavel",
		"auth_date":  "1519820000",
	}
	expiredParams := url.Values{}
	for k, v := range expiredFields {
		expiredParams.Set(k, v)
	}
	expiredParams.Set("hash", telegramSign(botToken, telegramCheckString(expiredFields)))
	if u := srv.verifyTelegram(expiredParams); u != nil {
		t.Fatalf("expected nil on expired auth_date, got %+v", u)
	}

	t.Setenv("TELEGRAM_BOT_TOKEN", "")
	if u := srv.verifyTelegram(params); u != nil {
		t.Fatalf("expected nil without TELEGRAM_BOT_TOKEN, got %+v", u)
	}
}

func TestCookieSecureFlag(t *testing.T) {
	if !(&Server{}).cookieSecure() {
		t.Fatal("nil Server/cfg cookieSecure() must default to true")
	}

	var discSrv *httptest.Server
	discSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 discSrv.URL,
			"authorization_endpoint": discSrv.URL + "/auth",
			"token_endpoint":         discSrv.URL + "/token",
			"jwks_uri":               discSrv.URL + "/jwks",
			"end_session_endpoint":   discSrv.URL + "/logout",
		})
	}))
	t.Cleanup(discSrv.Close)

	const sessionKey = "0123456789abcdef0123456789abcdef"
	for _, allowInsecure := range []bool{false, true} {
		wantSecure := !allowInsecure
		t.Run(fmt.Sprintf("AllowInsecureCookies=%v", allowInsecure), func(t *testing.T) {
			oidcSrv := New(&config.Config{
				SessionKey:           sessionKey,
				SSOMode:              "oidc",
				SSOIssuer:            discSrv.URL,
				SSOClientID:          "omr-web",
				SSORedirectURL:       "http://localhost:8142/auth/callback",
				SSOScopes:            "openid profile email",
				AllowInsecureCookies: allowInsecure,
			}, nil)
			if oidcSrv.cookieSecure() != wantSecure {
				t.Fatalf("cookieSecure() = %v, want %v", oidcSrv.cookieSecure(), wantSecure)
			}

			assertAllSecure := func(name string, cookies []*http.Cookie) {
				t.Helper()
				if len(cookies) == 0 {
					t.Fatalf("%s: expected Set-Cookie headers", name)
				}
				for _, c := range cookies {
					if c.Secure != wantSecure {
						t.Errorf("%s cookie %s Secure=%v, want %v", name, c.Name, c.Secure, wantSecure)
					}
				}
			}

			// handleOIDCLogin -> omr_oidc_state
			rec := httptest.NewRecorder()
			oidcSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
			assertAllSecure("OIDC login", rec.Result().Cookies())

			// handleAuthCallback -> clearStateCookie
			rec = httptest.NewRecorder()
			oidcSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/callback", nil))
			assertAllSecure("OIDC callback clear state", rec.Result().Cookies())

			// handleOIDCLogout -> clear omr_account
			rec = httptest.NewRecorder()
			oidcSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
			assertAllSecure("OIDC logout", rec.Result().Cookies())

			// setAccountCookie -> omr_account
			rec = httptest.NewRecorder()
			oidcSrv.setAccountCookie(rec, 10)
			assertAllSecure("setAccountCookie", rec.Result().Cookies())

			// Legacy logout -> clear omr_account, sid, dn_sso
			legacySrv := New(&config.Config{
				SessionKey:           sessionKey,
				AllowInsecureCookies: allowInsecure,
			}, nil)
			rec = httptest.NewRecorder()
			legacySrv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
			assertAllSecure("legacy logout", rec.Result().Cookies())
		})
	}
}
