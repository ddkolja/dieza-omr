package api

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"github.com/go-chi/chi/v5/middleware"
)

const (
	CookieName       = "omr_account"
	CookieMaxAge     = 180 * 86400 // 180 дней
	appleStateCookie = "omr_apple_state"
	appleStateTTL    = 10 * time.Minute
)

type identityAccountLookup interface {
	AccountByIdentity(ctx context.Context, provider, subject, displayName string, diezaUID *int64) (*db.Account, error)
	DeleteAccount(ctx context.Context, accountID int64) error
}

// handleAuthLogin перенаправляет на dieza.net/login
func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc != nil {
		s.handleOIDCLogin(w, r)
		return
	}
	next := r.URL.Query().Get("next")
	if next == "" {
		next = s.baseURL() + "/"
	}
	appReturn := s.baseURL() + "/auth/app?next=" + url.QueryEscape(next)
	if r.URL.Query().Get("app") == "1" {
		appReturn = s.baseURL() + "/auth/app?app=1&next=" + url.QueryEscape(next)
	}

	// Редирект на dieza.net/login с возвратом на /auth/app
	loginURL := fmt.Sprintf("%s/login?next=%s", s.diezaURL(), url.QueryEscape(appReturn))
	http.Redirect(w, r, loginURL, http.StatusFound)
}

func (s *Server) safeLegacyNext(raw string) string {
	if raw == "" {
		return "/"
	}
	if strings.HasPrefix(raw, "/") {
		return safeNext(raw)
	}
	u, err := url.Parse(raw)
	if err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && strings.EqualFold(u.Host, s.baseURLHost()) {
		return safeNext(u.RequestURI())
	}
	return "/"
}

// handleAuthApp обрабатывает возврат из dieza.net после входа
func (s *Server) handleAuthApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	isApp := r.URL.Query().Get("app") == "1"
	next := s.safeLegacyNext(r.URL.Query().Get("next"))

	loginBack := "/auth/login?next=" + url.QueryEscape(next)
	if isApp {
		loginBack = "/auth/login?app=1&next=" + url.QueryEscape(next)
	}

	// Получаем sid cookie от dieza.net
	sidCookie, err := r.Cookie("sid")
	if err != nil {
		http.Redirect(w, r, loginBack, http.StatusFound)
		return
	}

	// Проверяем sid и получаем uid
	uid := s.diezaSID(sidCookie.Value)
	if uid == 0 {
		http.Redirect(w, r, loginBack, http.StatusFound)
		return
	}

	// Получаем профиль пользователя
	profile := s.diezaProfile(sidCookie.Value)
	name := profile["name"]
	if name == "" {
		name = profile["login"]
	}

	// Ищем или создаём аккаунт
	sub := strconv.FormatInt(uid, 10)
	acc, err := s.getOrCreateAccount(ctx, "dieza", sub, name, &uid)
	if err != nil {
		slog.ErrorContext(ctx, "auth app account failed",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.String("provider", "dieza"),
			slog.String("subject", sub),
			slog.String("err", err.Error()),
		)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if isApp {
		tok := s.newToken(acc)
		if tok == "" {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "scoreomr://auth?token="+url.QueryEscape(tok), http.StatusFound)
		return
	}

	// Ставим cookie аккаунта
	s.setAccountCookie(w, acc.ID)

	http.Redirect(w, r, next, http.StatusFound)
}

// handleAuthTelegram обрабатывает вход через Telegram
func (s *Server) handleAuthTelegram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	isApp := r.URL.Query().Get("app") == "1"
	next := s.safeLegacyNext(r.URL.Query().Get("next"))

	// Получаем параметры от Telegram Login Widget
	params := r.URL.Query()
	tgUser := s.verifyTelegram(params)
	if tgUser == nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Ищем или создаём аккаунт
	sub := strconv.FormatInt(tgUser.ID, 10)
	acc, err := s.getOrCreateAccount(ctx, "telegram", sub, tgUser.Name, nil)
	if err != nil {
		slog.ErrorContext(ctx, "auth telegram account failed",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.String("provider", "telegram"),
			slog.String("subject", sub),
			slog.String("err", err.Error()),
		)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if isApp {
		tok := s.newToken(acc)
		if tok == "" {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "scoreomr://auth?token="+url.QueryEscape(tok), http.StatusFound)
		return
	}

	// Ставим cookie
	s.setAccountCookie(w, acc.ID)

	http.Redirect(w, r, next, http.StatusFound)
}

type appleState struct {
	App   bool   `json:"a"`
	Nonce string `json:"n"`
	Next  string `json:"x"`
	Exp   int64  `json:"e"`
}

func (s *Server) appleStateMAC(kind, body string) string {
	mac := hmac.New(sha256.New, []byte(s.sessionKey()))
	mac.Write([]byte("apple-state." + kind + "." + body))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) sealAppleState(st appleState) string {
	if s.sessionKey() == "" {
		return ""
	}
	kind := "web"
	if st.App {
		kind = "app"
	}
	raw, _ := json.Marshal(st)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return kind + "." + body + "." + s.appleStateMAC(kind, body)
}

func (s *Server) openAppleState(value string) (*appleState, error) {
	if s.sessionKey() == "" {
		return nil, errors.New("session key not configured")
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid state format")
	}
	kind, body, sig := parts[0], parts[1], parts[2]
	if kind != "web" && kind != "app" {
		return nil, errors.New("invalid state kind")
	}
	if !hmac.Equal([]byte(sig), []byte(s.appleStateMAC(kind, body))) {
		return nil, errors.New("invalid state signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, err
	}
	var st appleState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.App != (kind == "app") || st.Nonce == "" {
		return nil, errors.New("invalid state payload")
	}
	if st.Exp < time.Now().Unix() {
		return nil, errors.New("state expired")
	}
	return &st, nil
}

func (s *Server) appleStateSameSite() http.SameSite {
	if s.cookieSecure() {
		// Apple отправляет cross-site form_post с appleid.apple.com.
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

func (s *Server) clearAppleStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     appleStateCookie,
		Value:    "",
		Path:     "/auth/apple",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cookieSecure(),
		SameSite: s.appleStateSameSite(),
	})
}

// handleAuthAppleLogin начинает вход через Apple (подписанный state, nonce и binding cookie).
func (s *Server) handleAuthAppleLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg == nil || s.cfg.AppleClientID == "" {
		http.NotFound(w, r)
		return
	}
	nonce, err := randomString(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	isApp := r.URL.Query().Get("app") == "1"
	st := appleState{
		App:   isApp,
		Nonce: nonce,
		Next:  safeNext(r.URL.Query().Get("next")),
		Exp:   time.Now().Add(appleStateTTL).Unix(),
	}
	sealed := s.sealAppleState(st)
	if sealed == "" {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     appleStateCookie,
		Value:    sealed,
		Path:     "/auth/apple",
		MaxAge:   int(appleStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.cookieSecure(),
		SameSite: s.appleStateSameSite(),
	})

	q := url.Values{
		"client_id":     {s.cfg.AppleClientID},
		"redirect_uri":  {s.baseURL() + "/auth/apple"},
		"response_type": {"code id_token"},
		"response_mode": {"form_post"},
		"scope":         {"name email"},
		"state":         {sealed},
		"nonce":         {nonce},
	}
	http.Redirect(w, r, "https://appleid.apple.com/auth/authorize?"+q.Encode(), http.StatusFound)
}

func appleDisplayName(explicit string, claims map[string]any) string {
	name := strings.TrimSpace(explicit)
	if name == "" {
		if n, ok := claims["name"].(map[string]any); ok {
			if fn, ok := n["firstName"].(string); ok {
				name = strings.TrimSpace(fn)
			}
			if ln, ok := n["lastName"].(string); ok && strings.TrimSpace(ln) != "" {
				if name != "" {
					name += " "
				}
				name += strings.TrimSpace(ln)
			}
		}
	}
	if name == "" {
		if email, _ := claims["email"].(string); email != "" {
			name = strings.Split(email, "@")[0]
		}
	}
	return name
}

// handleAuthApple обрабатывает вход через Apple (form_post).
func (s *Server) handleAuthApple(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reqID := middleware.GetReqID(ctx)
	s.clearAppleStateCookie(w)

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	idToken := r.FormValue("id_token")
	state := r.FormValue("state")
	if idToken == "" || state == "" {
		http.Error(w, "invalid or expired state", http.StatusBadRequest)
		return
	}

	// Защита от login CSRF: сверяем cookie состояния и HMAC-подпись state.
	stateCookie, err := r.Cookie(appleStateCookie)
	if err != nil || !hmac.Equal([]byte(stateCookie.Value), []byte(state)) {
		slog.WarnContext(ctx, "apple state cookie mismatch", slog.String("request_id", reqID))
		http.Error(w, "invalid or expired state", http.StatusBadRequest)
		return
	}
	st, err := s.openAppleState(state)
	if err != nil {
		slog.WarnContext(ctx, "apple state verification failed",
			slog.String("request_id", reqID),
			slog.String("err", err.Error()),
		)
		http.Error(w, "invalid or expired state", http.StatusBadRequest)
		return
	}

	// Верифицируем Apple ID token.
	claims, err := s.verifyAppleIDToken(ctx, idToken)
	if err != nil {
		slog.WarnContext(ctx, "apple id_token verification failed",
			slog.String("request_id", reqID),
			slog.String("err", err.Error()),
		)
		http.Error(w, "invalid apple token", http.StatusUnauthorized)
		return
	}

	// Проверяем совпадение nonce из подписанного state и claims id_token.
	claimNonce, _ := claims["nonce"].(string)
	if claimNonce == "" || !hmac.Equal([]byte(claimNonce), []byte(st.Nonce)) {
		slog.WarnContext(ctx, "apple id_token nonce mismatch", slog.String("request_id", reqID))
		http.Error(w, "invalid token nonce", http.StatusUnauthorized)
		return
	}

	sub := claims["sub"].(string)
	name := appleDisplayName("", claims)

	// Ключ входа Apple — sub из id_token; dieza_uid не занимаем.
	acc, err := s.getOrCreateAccount(ctx, "apple", sub, name, nil)
	if err != nil {
		slog.ErrorContext(ctx, "apple identity failed",
			slog.String("request_id", reqID),
			slog.String("provider", "apple"),
			slog.String("subject", sub),
			slog.String("err", err.Error()),
		)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if st.App {
		tok := s.newToken(acc)
		if tok == "" {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "scoreomr://auth?token="+url.QueryEscape(tok), http.StatusSeeOther)
		return
	}

	// Ставим cookie
	s.setAccountCookie(w, acc.ID)
	http.Redirect(w, r, safeNext(st.Next), http.StatusSeeOther)
}

func (s *Server) appleAPIAudiences() []string {
	var auds []string
	if bundleID := s.appleBundleID(); bundleID != "" {
		auds = append(auds, bundleID)
	}
	if s != nil && s.cfg != nil && s.cfg.AppleClientID != "" && s.cfg.AppleClientID != s.appleBundleID() {
		auds = append(auds, s.cfg.AppleClientID)
	}
	return auds
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"detail": detail})
}

// handleAPIAuthApple обрабатывает нативный вход Sign in with Apple из iOS/macOS приложения (POST /api/auth/apple).
func (s *Server) handleAPIAuthApple(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reqID := middleware.GetReqID(ctx)

	var in struct {
		IdentityToken string  `json:"identity_token"`
		Name          *string `json:"name"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&in); err != nil || strings.TrimSpace(in.IdentityToken) == "" {
		writeJSONError(w, http.StatusBadRequest, "Некорректный запрос")
		return
	}

	claims, err := s.verifyAppleIDTokenForAudiences(ctx, in.IdentityToken, s.appleAPIAudiences()...)
	if err != nil {
		slog.WarnContext(ctx, "api apple id_token verification failed",
			slog.String("request_id", reqID),
			slog.String("err", err.Error()),
		)
		writeJSONError(w, http.StatusUnauthorized, "Недействительный токен Apple")
		return
	}

	sub := claims["sub"].(string)
	explicitName := ""
	if in.Name != nil {
		explicitName = *in.Name
	}
	name := appleDisplayName(explicitName, claims)

	acc, err := s.getOrCreateAccount(ctx, "apple", sub, name, nil)
	if err != nil {
		slog.ErrorContext(ctx, "api apple identity failed",
			slog.String("request_id", reqID),
			slog.String("provider", "apple"),
			slog.String("subject", sub),
			slog.String("err", err.Error()),
		)
		writeJSONError(w, http.StatusInternalServerError, "Внутренняя ошибка сервера")
		return
	}

	tok := s.newToken(acc)
	if tok == "" {
		slog.ErrorContext(ctx, "api apple mint token failed",
			slog.String("request_id", reqID),
			slog.Int64("account_id", acc.ID),
		)
		writeJSONError(w, http.StatusInternalServerError, "Внутренняя ошибка сервера")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": tok})
}

// verifyAppleIDToken проверяет Apple ID token (JWT) через JWKS для web AppleClientID.
func (s *Server) verifyAppleIDToken(ctx context.Context, idToken string) (map[string]interface{}, error) {
	clientID := ""
	if s != nil && s.cfg != nil {
		clientID = s.cfg.AppleClientID
	}
	if clientID == "" {
		return nil, fmt.Errorf("apple client id not configured")
	}
	return s.verifyAppleIDTokenForAudiences(ctx, idToken, clientID)
}

// verifyAppleIDTokenForAudiences проверяет Apple ID token (JWT) через JWKS для разрешённых aud.
// Все значения из токена берутся с проверкой типа: битый токен даёт отказ, а не панику.
func (s *Server) verifyAppleIDTokenForAudiences(ctx context.Context, idToken string, allowedAudiences ...string) (map[string]interface{}, error) {
	// Парсим заголовок чтобы найти kid
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid token format")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode token header: %w", err)
	}
	var header map[string]interface{}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, fmt.Errorf("decode token header: %w", err)
	}
	kid, _ := header["kid"].(string)
	if kid == "" {
		return nil, fmt.Errorf("no kid in header")
	}

	keys, err := s.appleKeysCached(ctx)
	if err != nil {
		return nil, err
	}
	var pubKey *rsa.PublicKey
	for _, k := range keys {
		if k.kid == kid {
			pubKey = &rsa.PublicKey{N: k.n, E: k.e}
			break
		}
	}
	if pubKey == nil {
		return nil, fmt.Errorf("apple key %s not found", kid)
	}

	// Верифицируем подпись
	signingInput := parts[0] + "." + parts[1]
	sigBytes, _ := base64.RawURLEncoding.DecodeString(parts[2])
	hasher := sha256.New()
	hasher.Write([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, hasher.Sum(nil), sigBytes); err != nil {
		return nil, fmt.Errorf("signature verification failed: %w", err)
	}

	// Декодируем claims
	claimsBytes, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]interface{}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return nil, err
	}

	// Проверяем aud (client_id): Apple может прислать строку или массив.
	audMatch := func(v string) bool {
		if v == "" {
			return false
		}
		for _, want := range allowedAudiences {
			if want != "" && v == want {
				return true
			}
		}
		return false
	}
	audOK := false
	switch aud := claims["aud"].(type) {
	case string:
		audOK = audMatch(aud)
	case []interface{}:
		for _, a := range aud {
			if v, ok := a.(string); ok && audMatch(v) {
				audOK = true
				break
			}
		}
	}
	if !audOK {
		return nil, fmt.Errorf("invalid audience")
	}

	// Проверяем iss
	if iss, _ := claims["iss"].(string); iss != "https://appleid.apple.com" {
		return nil, fmt.Errorf("invalid issuer")
	}

	// Проверяем exp
	exp, ok := claims["exp"].(float64)
	if !ok {
		return nil, fmt.Errorf("no exp in claims")
	}
	if time.Now().Unix() > int64(exp) {
		return nil, fmt.Errorf("token expired")
	}

	// sub — ключ входа Apple; без него аутентифицировать некого.
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, fmt.Errorf("no sub in claims")
	}

	return claims, nil
}

// appleKey — разобранный публичный ключ Apple (kid + RSA-компоненты).
type appleKey struct {
	kid string
	n   *big.Int
	e   int
}

// appleKeysCached отдаёт ключи Apple из кэша (24 часа) или скачивает JWKS.
// Мьютекс держится на всё время загрузки и на копирование среза: параллельные
// первые входы получают консистентные ключи и не портят состояние гонкой.
func (s *Server) appleKeysCached(ctx context.Context) ([]appleKey, error) {
	s.appleJWKSMu.Lock()
	defer s.appleJWKSMu.Unlock()

	if len(s.appleKeys) > 0 && time.Since(s.appleKeysFetched) < 24*time.Hour {
		return append([]appleKey(nil), s.appleKeys...), nil
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://appleid.apple.com/auth/keys", nil)
	if err != nil {
		return nil, fmt.Errorf("apple jwks request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("apple jwks: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("apple jwks: HTTP %d", resp.StatusCode)
	}

	var body struct {
		Keys []struct {
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("apple jwks: %w", err)
	}

	keys := make([]appleKey, 0, len(body.Keys))
	for _, k := range body.Keys {
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, fmt.Errorf("apple jwks: key %q: %w", k.Kid, err)
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, fmt.Errorf("apple jwks: key %q: %w", k.Kid, err)
		}
		var e int
		for _, b := range eBytes {
			e = e<<8 | int(b)
		}
		if len(nBytes) == 0 || e == 0 {
			return nil, fmt.Errorf("apple jwks: key %q пустой", k.Kid)
		}
		keys = append(keys, appleKey{kid: k.Kid, n: new(big.Int).SetBytes(nBytes), e: e})
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("apple jwks: нет ключей")
	}

	s.appleKeys = keys
	s.appleKeysFetched = time.Now()
	return append([]appleKey(nil), keys...), nil
}

// newToken создаёт токен для приложения (Bearer)
func (s *Server) newToken(account *db.Account) string {
	// Простой токен: accountID.timestamp.signature
	secret := s.sessionKey()
	if secret == "" {
		return ""
	}
	exp := time.Now().Unix() + 365*86400 // 1 год
	body := fmt.Sprintf("%d.%d", account.ID, exp)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := hex.EncodeToString(mac.Sum(nil))
	return body + "." + sig
}

// handleAuthLogout выходит из аккаунта
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if s.oidc != nil {
		s.handleOIDCLogout(w, r)
		return
	}
	secure := s.cookieSecure()
	w.Header().Set("Cache-Control", "no-store")
	// Свой cookie сервиса.
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
	// Единый вход dieza.net: sid (сервис входа) и dn_sso (WordPress) общие на .dieza.net;
	// без их очистки человек остаётся вошедшим и «Выйти» не работает.
	for _, name := range []string{"sid", "dn_sso"} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", Domain: ".dieza.net", MaxAge: -1, HttpOnly: true, Secure: secure})
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// TelegramUser представляет пользователя Telegram
type TelegramUser struct {
	ID   int64
	Name string
}

func telegramCheckString(data map[string]string) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(data[k])
	}
	return b.String()
}

// verifyTelegram проверяет данные Telegram Login Widget
func (s *Server) verifyTelegram(params url.Values) *TelegramUser {
	token := s.telegramBotToken()
	if token == "" {
		return nil
	}

	hash := params.Get("hash")
	data := make(map[string]string)
	for k, v := range params {
		if k != "hash" && len(v) > 0 {
			data[k] = v[0]
		}
	}

	checkStr := telegramCheckString(data)

	secretKey := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(checkStr))
	expectedHash := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(hash), []byte(expectedHash)) {
		return nil
	}

	// Проверяем время
	authDate, err := strconv.ParseInt(data["auth_date"], 10, 64)
	if err != nil || time.Now().Unix()-authDate > 86400 {
		return nil
	}

	id, err := strconv.ParseInt(data["id"], 10, 64)
	if err != nil {
		return nil
	}

	name := data["first_name"]
	if data["last_name"] != "" {
		name += " " + data["last_name"]
	}
	if name == "" {
		name = data["username"]
	}

	return &TelegramUser{ID: id, Name: name}
}

// diezaSID извлекает uid из cookie sid
func (s *Server) diezaSID(sidValue string) int64 {
	sidSecret := s.diezaSIDSecret()
	if sidSecret == "" || sidValue == "" {
		return 0
	}

	parts := strings.SplitN(sidValue, ".", 2)
	if len(parts) != 2 {
		return 0
	}

	body, sig := parts[0], parts[1]

	mac := hmac.New(sha256.New, []byte(sidSecret))
	mac.Write([]byte(body))
	expected := base64.URLEncoding.EncodeToString(mac.Sum(nil))
	expected = strings.TrimRight(expected, "=")

	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return 0
	}

	// Декодируем body
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(body, "="))
	if err != nil {
		return 0
	}

	var data map[string]interface{}
	if err := json.Unmarshal(decoded, &data); err != nil {
		return 0
	}

	uidFloat, ok := data["uid"].(float64)
	if !ok {
		return 0
	}

	return int64(uidFloat)
}

// diezaProfile получает профиль пользователя с dieza.net
func (s *Server) diezaProfile(sidValue string) map[string]string {
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest("GET", s.diezaProfileURL(), nil)
	if err != nil {
		return map[string]string{}
	}
	req.Header.Set("Cookie", "sid="+sidValue)
	req.Header.Set("User-Agent", "dieza-omr")

	resp, err := client.Do(req)
	if err != nil {
		return map[string]string{}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return map[string]string{}
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return map[string]string{}
	}

	user, ok := result["user"].(map[string]interface{})
	if !ok {
		return map[string]string{}
	}

	profile := map[string]string{}
	if name, ok := user["name"].(string); ok {
		profile["name"] = name
	}
	if login, ok := user["login"].(string); ok {
		profile["login"] = login
	}

	return profile
}

// getOrCreateAccount находит или создаёт аккаунт по ключу входа (provider, subject).
// diezaUID заполняется только для единого входа dieza.net.
func (s *Server) getOrCreateAccount(ctx context.Context, provider, subject, name string, diezaUID *int64) (*db.Account, error) {
	if s.identitySvc != nil {
		return s.identitySvc.AccountByIdentity(ctx, provider, subject, name, diezaUID)
	}
	if s.svc == nil {
		return nil, errors.New("account service unavailable")
	}
	return s.svc.AccountByIdentity(ctx, provider, subject, name, diezaUID)
}

func (s *Server) deleteAccount(ctx context.Context, accountID int64) error {
	if s.identitySvc != nil {
		return s.identitySvc.DeleteAccount(ctx, accountID)
	}
	if s.svc == nil {
		return errors.New("account service unavailable")
	}
	return s.svc.DeleteAccount(ctx, accountID)
}

// cookieValue создаёт подписанное значение cookie
func (s *Server) cookieValue(accountID int64) string {
	secret := s.sessionKey()
	if secret == "" {
		return ""
	}
	exp := time.Now().Unix() + int64(CookieMaxAge)
	body := fmt.Sprintf("%d.%d", accountID, exp)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := hex.EncodeToString(mac.Sum(nil))

	return body + "." + sig
}

// fromCookie проверяет и извлекает account ID из cookie
func (s *Server) fromCookie(value string) (int64, error) {
	secret := s.sessionKey()
	if secret == "" {
		return 0, fmt.Errorf("session key not configured")
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return 0, fmt.Errorf("invalid cookie format")
	}

	accID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}

	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, err
	}

	body := parts[0] + "." + parts[1]
	sig := parts[2]

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	expected := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return 0, fmt.Errorf("invalid signature")
	}

	if exp < time.Now().Unix() {
		return 0, fmt.Errorf("expired")
	}

	return accID, nil
}
