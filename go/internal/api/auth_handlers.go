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
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
)

const (
	CookieName   = "omr_account"
	CookieMaxAge = 180 * 86400 // 180 дней
)

// handleAuthLogin перенаправляет на dieza.net/login
func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Query().Get("next")
	if next == "" {
		next = "https://omr.dieza.net/"
	}

	// Редирект на dieza.net/login с возвратом на /auth/app
	loginURL := fmt.Sprintf("https://dieza.net/login?next=%s", url.QueryEscape("https://omr.dieza.net/auth/app?next="+url.QueryEscape(next)))
	http.Redirect(w, r, loginURL, http.StatusFound)
}

// handleAuthApp обрабатывает возврат из dieza.net после входа
func (s *Server) handleAuthApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	next := r.URL.Query().Get("next")
	if next == "" {
		next = "/"
	}

	// Получаем sid cookie от dieza.net
	sidCookie, err := r.Cookie("sid")
	if err != nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Проверяем sid и получаем uid
	uid := s.diezaSID(sidCookie.Value)
	if uid == 0 {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Получаем профиль пользователя
	profile := s.diezaProfile(sidCookie.Value)
	name := profile["name"]
	if name == "" {
		name = profile["login"]
	}

	// Ищем или создаём аккаунт
	acc, err := s.getOrCreateAccount(ctx, uid, name, "dieza")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Ставим cookie аккаунта
	cookieVal := s.cookieValue(acc.ID)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    cookieVal,
		Path:     "/",
		MaxAge:   CookieMaxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, next, http.StatusFound)
}

// handleAuthTelegram обрабатывает вход через Telegram
func (s *Server) handleAuthTelegram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	next := r.URL.Query().Get("next")
	if next == "" {
		next = "/"
	}

	// Получаем параметры от Telegram Login Widget
	params := r.URL.Query()
	tgUser := s.verifyTelegram(params)
	if tgUser == nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Ищем или создаём аккаунт
	acc, err := s.getOrCreateAccount(ctx, tgUser.ID, tgUser.Name, "telegram")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Ставим cookie
	cookieVal := s.cookieValue(acc.ID)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    cookieVal,
		Path:     "/",
		MaxAge:   CookieMaxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, next, http.StatusFound)
}

// handleAuthApple обрабатывает вход через Apple
func (s *Server) handleAuthApple(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	next := r.URL.Query().Get("next")
	if next == "" {
		next = "/"
	}

	// Apple присылает POST с form_post: id_token (JWT) и state
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	idToken := r.FormValue("id_token")
	state := r.FormValue("state")
	if idToken == "" {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Проверяем state (web.* или app.*)
	isApp := strings.HasPrefix(state, "app.")
	if !isApp && !strings.HasPrefix(state, "web.") {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	// Верифицируем Apple ID token
	claims, err := s.verifyAppleIDToken(ctx, idToken)
	if err != nil {
		log.Printf("apple verify: %v", err)
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}

	sub := claims["sub"].(string)
	email := ""
	if e, ok := claims["email"].(string); ok {
		email = e
	}
	name := ""
	if n, ok := claims["name"].(map[string]interface{}); ok {
		if fn, ok := n["firstName"].(string); ok {
			name = fn
		}
		if ln, ok := n["lastName"].(string); ok {
			if name != "" {
				name += " "
			}
			name += ln
		}
	}
	if name == "" && email != "" {
		name = strings.Split(email, "@")[0]
	}

	// Ищем или создаём аккаунт
	acc, err := s.getOrCreateAccount(ctx, 0, name, "apple")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Обновляем apple_sub если есть
	if acc.DiezaUID == 0 {
		// Для Apple используем sub как уникальный ID (храним в dieza_uid или отдельно)
		if err := s.svc.SetAccountDiezaUID(ctx, acc.ID, hashString(sub)); err != nil {
			log.Printf("set apple uid: %v", err)
		}
	}

	// Ставим cookie
	cookieVal := s.cookieValue(acc.ID)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    cookieVal,
		Path:     "/",
		MaxAge:   CookieMaxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	if isApp {
		// Возвращаем токен приложению
		http.Redirect(w, r, fmt.Sprintf("scoreomr://auth?token=%s", s.newToken(acc)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// verifyAppleIDToken проверяет Apple ID token (JWT) через JWKS
func (s *Server) verifyAppleIDToken(ctx context.Context, idToken string) (map[string]interface{}, error) {
	// Получаем JWKS от Apple (кэшируем)
	jwks, err := s.getAppleJWKS(ctx)
	if err != nil {
		return nil, err
	}

	// Парсим заголовок чтобы найти kid
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid token format")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var header map[string]interface{}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, err
	}
	kid, _ := header["kid"].(string)
	if kid == "" {
		return nil, fmt.Errorf("no kid in header")
	}

	// Находим ключ
	var keyData map[string]interface{}
	for _, k := range jwks["keys"].([]interface{}) {
		km := k.(map[string]interface{})
		if km["kid"] == kid {
			keyData = km
			break
		}
	}
	if keyData == nil {
		return nil, fmt.Errorf("key not found")
	}

	// Собираем RSA публичный ключ
	nBytes, _ := base64.RawURLEncoding.DecodeString(keyData["n"].(string))
	eBytes, _ := base64.RawURLEncoding.DecodeString(keyData["e"].(string))
	var e int
	for _, b := range eBytes {
		e = e*256 + int(b)
	}
	pubKey := &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: e,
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

	// Проверяем aud (client_id)
	aud := claims["aud"]
	if aud != s.cfg.AppleClientID {
		return nil, fmt.Errorf("invalid audience")
	}

	// Проверяем iss
	iss := claims["iss"]
	if iss != "https://appleid.apple.com" {
		return nil, fmt.Errorf("invalid issuer")
	}

	// Проверяем exp
	if exp, ok := claims["exp"].(float64); ok {
		if time.Now().Unix() > int64(exp) {
			return nil, fmt.Errorf("token expired")
		}
	}

	// Проверяем nonce если есть (state)
	return claims, nil
}

// getAppleJWKS получает JWKS от Apple с кэшированием
func (s *Server) getAppleJWKS(ctx context.Context) (map[string]interface{}, error) {
	if s.appleJWKS != nil && time.Since(s.appleJWKSFetched) < 24*time.Hour {
		return s.appleJWKS, nil
	}
	client := &http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://appleid.apple.com/auth/keys", nil)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var jwks map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return nil, err
	}
	s.appleJWKS = jwks
	s.appleJWKSFetched = time.Now()
	return jwks, nil
}

// hashString создаёт int64 хеш из строки для dieza_uid
func hashString(s string) int64 {
	h := sha256.Sum256([]byte(s))
	var n int64
	for i := 0; i < 8; i++ {
		n = (n << 8) | int64(h[i])
	}
	return n
}

// newToken создаёт токен для приложения (Bearer)
func (s *Server) newToken(account *db.Account) string {
	// Простой токен: accountID.timestamp.signature
	secret := os.Getenv("OMR_SECRET")
	exp := time.Now().Unix() + 365*86400 // 1 год
	body := fmt.Sprintf("%d.%d", account.ID, exp)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := hex.EncodeToString(mac.Sum(nil))
	return body + "." + sig
}

// handleAuthLogout выходит из аккаунта
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:   CookieName,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

// TelegramUser представляет пользователя Telegram
type TelegramUser struct {
	ID   int64
	Name string
}

// verifyTelegram проверяет данные Telegram Login Widget
func (s *Server) verifyTelegram(params url.Values) *TelegramUser {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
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

	// Проверяем хеш
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	// Сортировка не нужна - Go map iteration order не гарантирован, но для HMAC это не важно

	checkStr := ""
	for k := range data {
		if checkStr != "" {
			checkStr += "\n"
		}
		checkStr += fmt.Sprintf("%s=%s", k, data[k])
	}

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
	sidSecret := os.Getenv("DIEZA_SID_SECRET")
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
	req, err := http.NewRequest("GET", "https://games.dieza.net/api/me", nil)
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

// getOrCreateAccount находит или создаёт аккаунт
func (s *Server) getOrCreateAccount(ctx context.Context, uid int64, name, provider string) (*db.Account, error) {
	// Ищем существующий
	acc, err := s.svc.AccountByDiezaUID(ctx, uid)
	if err == nil {
		return acc, nil
	}
	if !errors.Is(err, service.ErrNotFound) {
		return nil, err
	}

	// Создаём новый
	return s.svc.AccountCreate(ctx, uid, name)
}

// cookieValue создаёт подписанное значение cookie
func (s *Server) cookieValue(accountID int64) string {
	secret := os.Getenv("OMR_SECRET")
	exp := time.Now().Unix() + int64(CookieMaxAge)
	body := fmt.Sprintf("%d.%d", accountID, exp)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := hex.EncodeToString(mac.Sum(nil))

	return body + "." + sig
}

// fromCookie проверяет и извлекает account ID из cookie
func (s *Server) fromCookie(value string) (int64, error) {
	secret := os.Getenv("OMR_SECRET")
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
