package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"dieza-omr/internal/config"
)

// accessJWT — access-токен, подписанный ключом этого fakeSSO.
func (f *fakeSSO) accessJWT(sub, aud string) string {
	return f.jwt(map[string]any{"iss": f.srv.URL, "aud": []string{aud}, "sub": sub, "scope": "openid email",
		"email": sub + "@example.com", "exp": time.Now().Add(time.Hour).Unix()})
}

func bearerReq(token string) *http.Request {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// goauth выпускает access-токен с aud = свой issuer — основной клиент должен его принять.
func TestOIDCBearerGoauthAudienceIsIssuer(t *testing.T) {
	srv, f, _ := oidcServer(t)
	acc, err := srv.accountFromRequest(bearerReq(f.accessJWT("goauth-user", f.srv.URL)))
	if err != nil || acc == nil {
		t.Fatalf("access с aud=issuer: %v", err)
	}
	same, err := srv.svc.AccountByOIDC(t.Context(), "goauth-user", "", false, "")
	if err != nil || same.ID != acc.ID {
		t.Fatalf("аккаунт должен находиться по sub: %v %v", same, err)
	}
}

func TestOIDCLegacyIssuerBearer(t *testing.T) {
	var legacy *fakeSSO

	// без настроенного legacy issuer токен старого SSO отклоняется
	srv, _, _ := oidcServer(t)
	legacy = newFakeSSO(t)
	if srv.oidcLegacy != nil {
		t.Fatal("без SSOLegacyIssuer oidcLegacy должен быть nil")
	}
	if acc, err := srv.accountFromRequest(bearerReq(legacy.accessJWT("ios-user", "omr-ios"))); err == nil || acc != nil {
		t.Fatalf("токен чужого issuer без legacy принят: %+v", acc)
	}

	// с legacy issuer — принимается и даёт тот же аккаунт, что AccountByOIDC(sub)
	srv, primary, _ := oidcServerCfg(t, func(cfg *config.Config, _ *fakeSSO) {
		legacy = newFakeSSO(t)
		cfg.SSOLegacyIssuer = legacy.srv.URL
	})
	if srv.oidcLegacy == nil || srv.oidcLegacy.ClientSecret != "" {
		t.Fatalf("legacy-клиент: %+v", srv.oidcLegacy)
	}
	want, err := srv.svc.AccountByOIDC(t.Context(), "ios-user", "ios-user@example.com", true, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, aud := range []string{"omr-ios", "omr-web"} {
		got, err := srv.accountFromRequest(bearerReq(legacy.accessJWT("ios-user", aud)))
		if err != nil || got == nil || got.ID != want.ID {
			t.Fatalf("legacy aud=%s: %+v %v (want id %d)", aud, got, err, want.ID)
		}
	}
	// основной issuer продолжает работать
	if got, err := srv.accountFromRequest(bearerReq(primary.accessJWT("goauth-user", primary.srv.URL))); err != nil || got == nil {
		t.Fatalf("основной issuer при включённом legacy: %v", err)
	}

	// чужая aud не принимается ни одним клиентом; ошибка — основного клиента
	for name, tok := range map[string]string{
		"legacy, чужая aud":  legacy.accessJWT("ios-user", "games"),
		"primary, чужая aud": primary.accessJWT("x", "games"),
	} {
		got, err := srv.accountFromRequest(bearerReq(tok))
		if err == nil || got != nil {
			t.Errorf("%s: принят", name)
			continue
		}
		_, primaryErr := srv.oidc.VerifyAccessToken(t.Context(), tok)
		if primaryErr == nil || err.Error() != primaryErr.Error() {
			t.Errorf("%s: ожидалась ошибка основного клиента %v, получено %v", name, primaryErr, err)
		}
	}
	// просроченный legacy-токен отклоняется
	expired := legacy.jwt(map[string]any{"iss": legacy.srv.URL, "aud": []string{"omr-ios"}, "sub": "ios-user", "scope": "openid",
		"exp": time.Now().Add(-time.Hour).Unix()})
	if _, err := srv.accountFromRequest(bearerReq(expired)); err == nil {
		t.Error("просроченный legacy-токен принят")
	}
}

// legacy-режим входа: OIDC-клиенты не создаются, SSOLegacyIssuer ничего не меняет.
func TestLegacyModeHasNoOIDCClients(t *testing.T) {
	s := newTestStack(t)
	srv := New(&config.Config{StoragePath: s.storage, SSOLegacyIssuer: "https://sso.example.test"}, s.database)
	if srv.oidc != nil || srv.oidcLegacy != nil {
		t.Fatalf("режим legacy: oidc=%v oidcLegacy=%v", srv.oidc, srv.oidcLegacy)
	}
}

// Публичный клиент (goauth): секрета нет, token endpoint получает client_id без Basic; вход проходит целиком.
func TestOIDCPublicClientLoginCallbackFlow(t *testing.T) {
	srv, f, _ := oidcServerCfg(t, func(cfg *config.Config, f *fakeSSO) {
		cfg.SSOClientSecret = ""
		f.public = true
	})
	st, q := begin(t, srv, f, "/admin/access")
	rec := do(srv, "GET", "/auth/callback?code=good&state="+url.QueryEscape(q.Get("state")), st)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/access" {
		t.Fatalf("callback: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if acc := cookieByName(rec, CookieName); acc == nil || acc.Value == "" {
		t.Fatal("cookie аккаунта не выдана")
	}
	if f.lastAuth != "" || f.lastClientID != "omr-web" {
		t.Fatalf("token endpoint: Authorization=%q client_id=%q", f.lastAuth, f.lastClientID)
	}
}
