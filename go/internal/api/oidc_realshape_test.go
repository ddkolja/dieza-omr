package api

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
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
