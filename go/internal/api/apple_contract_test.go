package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5"
)

type stubIdentityStore struct {
	account   *db.Account
	err       error
	deleteErr error
	deletedID int64
	lastProv  string
	lastSub   string
	lastName  string
}

func (s *stubIdentityStore) AccountByIdentity(_ context.Context, provider, subject, displayName string, _ *int64) (*db.Account, error) {
	s.lastProv = provider
	s.lastSub = subject
	s.lastName = displayName
	if s.err != nil {
		return nil, s.err
	}
	return s.account, nil
}

func (s *stubIdentityStore) DeleteAccount(_ context.Context, accountID int64) error {
	s.deletedID = accountID
	return s.deleteErr
}

func newAppleContractTestServer(t *testing.T) (*Server, *stubIdentityStore, *fakeAccountStore, *httptest.ResponseRecorder, func() string) {
	t.Helper()
	srv, key := appleTestServer(t)
	srv.cfg.SessionKey = "0123456789abcdef0123456789abcdef"
	srv.cfg.BaseURL = "https://omr.dieza.net"
	srv.cfg.AppleBundleID = "net.dieza.scoreomr"
	srv.cfg.AppleClientID = "net.dieza.omr.test"

	name := "Иван"
	acc := &db.Account{ID: 77, DisplayName: &name}
	idStub := &stubIdentityStore{account: acc}
	acctStub := &fakeAccountStore{
		byID: func(_ context.Context, id int64) (*db.Account, error) {
			if id == acc.ID && idStub.deletedID != acc.ID {
				return acc, nil
			}
			return nil, service.ErrNotFound
		},
	}
	srv.identitySvc = idStub
	srv.accountSvc = acctStub
	srv.router = chi.NewRouter()
	srv.setupRoutes()

	sign := func() string {
		return signAppleJWT(t, key, map[string]any{
			"sub":   "001234.native.0001",
			"aud":   "net.dieza.scoreomr",
			"iss":   "https://appleid.apple.com",
			"exp":   time.Now().Add(time.Hour).Unix(),
			"nonce": "n-ignored",
		})
	}
	_ = httptest.NewRecorder()
	return srv, idStub, acctStub, nil, sign
}

func TestAPIAuthAppleJSON(t *testing.T) {
	srv, idStub, _, _, signNative := newAppleContractTestServer(t)

	// 1. Валидный JSON запрос с aud = AppleBundleID возвращает Bearer token без cookie.
	body, _ := json.Marshal(map[string]any{
		"identity_token": signNative(),
		"name":           "Пётр",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/apple", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/apple status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("expected no cookies from JSON /api/auth/apple, got %v", rec.Result().Cookies())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("unexpected response: %s (%v)", rec.Body.String(), err)
	}
	if idStub.lastProv != "apple" || idStub.lastSub != "001234.native.0001" || idStub.lastName != "Пётр" {
		t.Fatalf("unexpected identity call: %+v", idStub)
	}

	// Выданный токен принимается через Authorization: Bearer на защищённом маршруте.
	acc, err := srv.verifyToken(context.Background(), out.Token)
	if err != nil || acc.ID != 77 {
		t.Fatalf("verifyToken(newToken) = (%+v, %v), want account 77", acc, err)
	}

	// 2. Некорректный или поддельный identity_token -> 400/401, без cookie и токена.
	for _, tc := range []struct {
		name string
		raw  string
		want int
	}{
		{"empty token", `{"identity_token":""}`, http.StatusBadRequest},
		{"bad json", `{`, http.StatusBadRequest},
		{"forged jwt", `{"identity_token":"bad.jwt.sig"}`, http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/apple", strings.NewReader(tc.raw))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status=%d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: must not set cookies", tc.name)
		}
	}
}

func TestAPIAuthAppleAndReviewInfoIntegration(t *testing.T) {
	s := newTestStack(t)
	srv, key := appleTestServer(t)
	srv.cfg.StoragePath = s.storage
	srv.cfg.SessionKey = s.secret
	srv.cfg.AppleBundleID = "net.dieza.scoreomr"
	srv.svc = service.New(s.database)
	srv.router = chi.NewRouter()
	srv.setupRoutes()

	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	h := testHTTP{ts.URL, ts.Client()}

	jwt := signAppleJWT(t, key, map[string]any{
		"sub": "001234.integ.0001",
		"aud": "net.dieza.scoreomr",
		"iss": "https://appleid.apple.com",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	payload, _ := json.Marshal(map[string]any{"identity_token": jwt, "name": "Ольга"})
	var authOut struct {
		Token string `json:"token"`
	}
	h.request(t, http.MethodPost, "/api/auth/apple", nil, "application/json", bytes.NewReader(payload)).
		want(t, http.StatusOK).decode(t, &authOut)
	if authOut.Token == "" {
		t.Fatal("empty token from /api/auth/apple")
	}

	// GET /api/me с Bearer токеном
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+authOut.Token)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var me struct {
		Name    string   `json:"name"`
		Methods []string `json:"methods"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || me.Name != "Ольга" || len(me.Methods) != 1 || me.Methods[0] != "apple" {
		t.Fatalf("GET /api/me with Bearer = %d %+v", resp.StatusCode, me)
	}

	// Подготовим score -> run -> export для GET /api/jobs/{id}/review/{index}
	acc, err := s.database.GetAccountByIdentity(context.Background(), "apple", "001234.integ.0001")
	if err != nil {
		t.Fatal(err)
	}
	scoreID := scalar[string](t, s, `INSERT INTO score (account_id, title, source_path, source_sha256, page_count, train_consent) VALUES (#{a}, 'Test', '/tmp/src.pdf', decode('00', 'hex'), 1, false) RETURNING id AS v`, db.P("a", acc.ID))
	runID := scalar[int64](t, s, `INSERT INTO run (score_id, status, pages, engine_version, engine) VALUES (#{s}, 'done', '{1}', 'v3', 'go') RETURNING id AS v`, db.P("s", scoreID))
	xmlPath := filepath.Join(s.storage, "out.musicxml")
	if err := os.WriteFile(xmlPath, []byte(`<?xml version="1.0" encoding="UTF-8"?><score-partwise version="3.1"><part-list><score-part id="P1"><part-name>P1</part-name></score-part></part-list><part id="P1"><measure number="1"><note><pitch><step>C</step><octave>4</octave></pitch><duration>4</duration><type>whole</type></note></measure></part></score-partwise>`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{r}, 'musicxml', #{p}, decode('00', 'hex'))`, db.P("r", runID), db.P("p", xmlPath))

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/jobs/"+scoreID+"/review/0", nil)
	req.Header.Set("Authorization", "Bearer "+authOut.Token)
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var rev struct {
		Key       string `json:"key"`
		PageCount int    `json:"page_count"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&rev)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || rev.Key != "export:0" || rev.PageCount < 1 {
		t.Fatalf("GET /api/jobs/%s/review/0 = %d %+v", scoreID, resp.StatusCode, rev)
	}

	// DELETE /api/me мягко удаляет аккаунт; повторный запрос с тем же токеном -> 401
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+authOut.Token)
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/me = %d, want 200", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+authOut.Token)
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/me after DELETE /api/me = %d, want 401", resp.StatusCode)
	}
}

func TestAppleLoginCSRFAndNonce(t *testing.T) {
	srv, key := appleTestServer(t)
	srv.cfg.SessionKey = "0123456789abcdef0123456789abcdef"
	srv.cfg.BaseURL = "https://omr.dieza.net"
	srv.cfg.AppleClientID = "net.dieza.omr.test"
	acc := &db.Account{ID: 42}
	srv.identitySvc = &stubIdentityStore{account: acc}
	srv.router = chi.NewRouter()
	srv.setupRoutes()

	// Шаг 1: GET /auth/apple ставит cookie omr_apple_state и редиректит на Apple с подписанным state и nonce.
	getRec := httptest.NewRecorder()
	srv.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/auth/apple?next=/scores", nil))
	if getRec.Code != http.StatusFound {
		t.Fatalf("GET /auth/apple = %d, want 302", getRec.Code)
	}
	loc, err := url.Parse(getRec.Header().Get("Location"))
	if err != nil || loc.Host != "appleid.apple.com" {
		t.Fatalf("unexpected Apple redirect: %v %v", loc, err)
	}
	validState := loc.Query().Get("state")
	validNonce := loc.Query().Get("nonce")
	var stateCookie *http.Cookie
	for _, c := range getRec.Result().Cookies() {
		if c.Name == appleStateCookie {
			stateCookie = c
		}
	}
	if stateCookie == nil || stateCookie.Value != validState || validNonce == "" {
		t.Fatalf("missing apple state cookie or nonce: cookie=%v state=%q nonce=%q", stateCookie, validState, validNonce)
	}

	makeToken := func(nonce string) string {
		claims := map[string]any{
			"sub": "001234.web.0001",
			"aud": "net.dieza.omr.test",
			"iss": "https://appleid.apple.com",
			"exp": time.Now().Add(time.Hour).Unix(),
		}
		if nonce != "" {
			claims["nonce"] = nonce
		}
		return signAppleJWT(t, key, claims)
	}

	postApple := func(stateVal string, cookie *http.Cookie, idToken string) *httptest.ResponseRecorder {
		form := url.Values{"state": {stateVal}, "id_token": {idToken}}
		req := httptest.NewRequest(http.MethodPost, "/auth/apple", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	assertNoAccountCookie := func(t *testing.T, name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		for _, c := range rec.Result().Cookies() {
			if c.Name == CookieName && c.MaxAge >= 0 && c.Value != "" {
				t.Fatalf("%s: unexpected %s cookie set: %+v", name, CookieName, c)
			}
		}
	}

	// Валидный flow: ставит omr_account cookie и редиректит на /scores.
	okRec := postApple(validState, stateCookie, makeToken(validNonce))
	if okRec.Code != http.StatusSeeOther || okRec.Header().Get("Location") != "/scores" {
		t.Fatalf("valid POST /auth/apple = %d loc=%q", okRec.Code, okRec.Header().Get("Location"))
	}
	hasAccCookie := false
	for _, c := range okRec.Result().Cookies() {
		if c.Name == CookieName && c.Value != "" {
			hasAccCookie = true
		}
	}
	if !hasAccCookie {
		t.Fatal("valid POST /auth/apple did not set omr_account cookie")
	}

	// Чужой/поддельный state -> отказ без cookie.
	forgedRec := postApple("web.Zm9yZ2Vk.0000", &http.Cookie{Name: appleStateCookie, Value: "web.Zm9yZ2Vk.0000"}, makeToken(validNonce))
	if forgedRec.Code != http.StatusBadRequest {
		t.Fatalf("forged state = %d, want 400", forgedRec.Code)
	}
	assertNoAccountCookie(t, "forged state", forgedRec)

	// Просроченный state -> отказ без cookie.
	expiredState := srv.sealAppleState(appleState{
		App:   false,
		Nonce: validNonce,
		Next:  "/scores",
		Exp:   time.Now().Add(-time.Minute).Unix(),
	})
	expRec := postApple(expiredState, &http.Cookie{Name: appleStateCookie, Value: expiredState}, makeToken(validNonce))
	if expRec.Code != http.StatusBadRequest {
		t.Fatalf("expired state = %d, want 400", expRec.Code)
	}
	assertNoAccountCookie(t, "expired state", expRec)

	// Отсутствующий/несовпадающий cookie (login CSRF) -> отказ без cookie.
	noCookieRec := postApple(validState, nil, makeToken(validNonce))
	if noCookieRec.Code != http.StatusBadRequest {
		t.Fatalf("missing state cookie = %d, want 400", noCookieRec.Code)
	}
	assertNoAccountCookie(t, "missing cookie", noCookieRec)

	// Несовпадающий или пустой nonce в id_token -> отказ без cookie.
	badNonceRec := postApple(validState, stateCookie, makeToken("wrong-nonce"))
	if badNonceRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong nonce = %d, want 401", badNonceRec.Code)
	}
	assertNoAccountCookie(t, "wrong nonce", badNonceRec)

	emptyNonceRec := postApple(validState, stateCookie, makeToken(""))
	if emptyNonceRec.Code != http.StatusUnauthorized {
		t.Fatalf("missing nonce = %d, want 401", emptyNonceRec.Code)
	}
	assertNoAccountCookie(t, "missing nonce", emptyNonceRec)
}

func TestAppLoginRedirectScoreOMR(t *testing.T) {
	// Legacy /auth/login?app=1 -> /auth/app?app=1 -> scoreomr://auth?token=...
	profileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user": map[string]any{"name": "Илья", "login": "ilya"},
		})
	}))
	t.Cleanup(profileSrv.Close)

	const sidSecret = "sid-secret-for-test"
	srv := New(&config.Config{
		SessionKey:      "0123456789abcdef0123456789abcdef",
		BaseURL:         "https://omr.dieza.net",
		DiezaURL:        "https://dieza.net",
		DiezaProfileURL: profileSrv.URL,
		DiezaSIDSecret:  sidSecret,
	}, nil)
	acc := &db.Account{ID: 88}
	idStub := &stubIdentityStore{account: acc}
	srv.identitySvc = idStub
	srv.accountSvc = &fakeAccountStore{
		byID: func(_ context.Context, id int64) (*db.Account, error) {
			return acc, nil
		},
	}

	// 1. /auth/login?app=1 включает app=1 в return URL.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login?app=1", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /auth/login?app=1 = %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	nextParam := loc.Query().Get("next")
	if !strings.Contains(nextParam, "/auth/app?app=1") {
		t.Fatalf("expected /auth/app?app=1 in login redirect next=%q", nextParam)
	}

	// 2. /auth/app?app=1 с валидным sid редиректит на scoreomr://auth?token=...
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"uid":15}`))
	mac := hmac.New(sha256.New, []byte(sidSecret))
	mac.Write([]byte(payload))
	sig := strings.TrimRight(base64.URLEncoding.EncodeToString(mac.Sum(nil)), "=")
	sid := payload + "." + sig

	req := httptest.NewRequest(http.MethodGet, "/auth/app?app=1", nil)
	req.AddCookie(&http.Cookie{Name: "sid", Value: sid})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /auth/app?app=1 = %d body=%s", rec.Code, rec.Body.String())
	}
	appLoc := rec.Header().Get("Location")
	if !strings.HasPrefix(appLoc, "scoreomr://auth?token=") {
		t.Fatalf("expected scoreomr://auth?token=..., got %q", appLoc)
	}
	tok := strings.TrimPrefix(appLoc, "scoreomr://auth?token=")
	tok, _ = url.QueryUnescape(tok)
	verified, err := srv.verifyToken(context.Background(), tok)
	if err != nil || verified.ID != 88 {
		t.Fatalf("verifyToken from scoreomr redirect = (%+v, %v)", verified, err)
	}
	if idStub.lastName != "Илья" {
		t.Fatalf("expected DiezaProfileURL name 'Илья', got %q", idStub.lastName)
	}
}

type stubReviewInfoReader struct {
	sourcePath string
	sourceErr  error
	runID      int64
	runErr     error
	exportPath string
	exportErr  error
}

func (s stubReviewInfoReader) ScoreSourcePath(_ context.Context, _ int64, _ string) (string, error) {
	return s.sourcePath, s.sourceErr
}
func (s stubReviewInfoReader) LatestRunID(_ context.Context, _ string) (int64, error) {
	return s.runID, s.runErr
}
func (s stubReviewInfoReader) RunExportPathByIndex(_ context.Context, _ int64, _ int) (string, error) {
	return s.exportPath, s.exportErr
}

func TestReviewInfoAndDeleteMeUnit(t *testing.T) {
	xmlFile := filepath.Join(t.TempDir(), "score.musicxml")
	if err := os.WriteFile(xmlFile, []byte("<score-partwise/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := &Server{cfg: &config.Config{SessionKey: "0123456789abcdef0123456789abcdef"}}

	makeReq := func(idx string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/jobs/job-1/review/"+idx, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", "job-1")
		rctx.URLParams.Add("index", idx)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		return req.WithContext(context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 1}))
	}

	rec := httptest.NewRecorder()
	srv.writeReviewInfo(rec, makeReq("0"), stubReviewInfoReader{sourcePath: "/src.pdf", runID: 10, exportPath: xmlFile})
	if rec.Code != http.StatusOK {
		t.Fatalf("writeReviewInfo = %d %s", rec.Code, rec.Body.String())
	}
	var rev struct {
		Key       string `json:"key"`
		PageCount int    `json:"page_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rev); err != nil || rev.Key != "export:0" || rev.PageCount != 1 {
		t.Fatalf("unexpected review info: %+v (%v)", rev, err)
	}

	// Отрицательный или нечисловой индекс -> 400
	for _, bad := range []string{"-1", "abc"} {
		rec = httptest.NewRecorder()
		srv.writeReviewInfo(rec, makeReq(bad), stubReviewInfoReader{})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("index %q: status=%d, want 400", bad, rec.Code)
		}
	}

	// Отсутствующий экспорт -> 404
	rec = httptest.NewRecorder()
	srv.writeReviewInfo(rec, makeReq("0"), stubReviewInfoReader{sourcePath: "/src.pdf", runID: 10, exportErr: service.ErrNotFound})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing export = %d, want 404", rec.Code)
	}

	// DELETE /api/me через unit-заглушку
	idStub := &stubIdentityStore{account: &db.Account{ID: 12}}
	srv.identitySvc = idStub
	delReq := httptest.NewRequest(http.MethodDelete, "/api/me", nil)
	delReq = delReq.WithContext(context.WithValue(delReq.Context(), ctxKeyAccount, &db.Account{ID: 12}))
	delRec := httptest.NewRecorder()
	srv.handleDeleteMe(delRec, delReq)
	if delRec.Code != http.StatusOK || idStub.deletedID != 12 {
		t.Fatalf("handleDeleteMe = %d deletedID=%d", delRec.Code, idStub.deletedID)
	}
	if !strings.Contains(delRec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected DELETE /api/me body: %s", delRec.Body.String())
	}

	// verifyDnSSO читает SSOSecret из Config, а не os.Getenv
	t.Setenv("OMR_SSO_SECRET", "env-secret-ignored")
	srv.cfg.SSOSecret = "cfg-sso-secret"
	dnJSON, _ := json.Marshal(dnSSO{UID: 9, Login: "u", Name: "U", Exp: time.Now().Add(time.Hour).Unix()})
	dnEnc := base64.RawURLEncoding.EncodeToString(dnJSON)
	dnMac := hmac.New(sha256.New, []byte("cfg-sso-secret"))
	dnMac.Write([]byte(dnEnc))
	dnVal := dnEnc + "." + hex.EncodeToString(dnMac.Sum(nil))
	if p := srv.verifyDnSSO(dnVal); p == nil || p.UID != 9 {
		t.Fatalf("verifyDnSSO failed with cfg.SSOSecret: %+v", p)
	}
}

func TestOIDCAppLoginRedirectScoreOMR(t *testing.T) {
	idp := newRealIdP(t)
	acc := &db.Account{ID: 91}
	store := &fakeAccountStore{
		byID: func(_ context.Context, id int64) (*db.Account, error) {
			if id == 91 {
				return acc, nil
			}
			return nil, service.ErrNotFound
		},
		byOIDC: func(_ context.Context, _, _ string, _ bool, _ string) (*db.Account, error) {
			return acc, nil
		},
	}
	srv := New(&config.Config{
		SessionKey:     "0123456789abcdef0123456789abcdef",
		BaseURL:        "https://stage.omr.example",
		SSOMode:        "oidc",
		SSOIssuer:      idp.srv.URL,
		SSOClientID:    "omr-web",
		SSORedirectURL: "https://stage.omr.example/auth/callback",
		SSOScopes:      "openid profile email",
	}, nil)
	srv.accountSvc = store

	// 1. GET /auth/login?app=1 в OIDC-режиме сохраняет app=true в omr_oidc_state
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login?app=1", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("OIDC /auth/login?app=1 = %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	state := loc.Query().Get("state")
	nonce := loc.Query().Get("nonce")
	var stateCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcStateCookie {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatal("missing oidc state cookie")
	}

	// 2. Callback с этим state редиректит на scoreomr://auth?token=...
	idp.idToken = idp.signTypJWT(t, map[string]any{
		"iss": idp.srv.URL, "aud": []string{"omr-web"}, "sub": "u-app", "nonce": nonce,
		"email": "u@example.com", "email_verified": true, "exp": time.Now().Add(time.Hour).Unix(),
	})
	cbReq := httptest.NewRequest(http.MethodGet, "/auth/callback?code=ok&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(stateCookie)
	cbRec := httptest.NewRecorder()
	srv.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("OIDC /auth/callback = %d %s", cbRec.Code, cbRec.Body.String())
	}
	appLoc := cbRec.Header().Get("Location")
	if !strings.HasPrefix(appLoc, "scoreomr://auth?token=") {
		t.Fatalf("expected scoreomr://auth?token=..., got %q", appLoc)
	}
	tok, _ := url.QueryUnescape(strings.TrimPrefix(appLoc, "scoreomr://auth?token="))
	got, err := srv.verifyToken(context.Background(), tok)
	if err != nil || got.ID != 91 {
		t.Fatalf("verifyToken(oidc app token) = (%+v, %v)", got, err)
	}
}
