package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"dieza-omr/internal/db"
)

type ctxKey int

const ctxKeyAccount ctxKey = 1

// withAuth проверяет аутентификацию через единый вход dieza.net.
// Поддерживает: cookie omr_account, cookie dn_sso (dieza.net session), или заголовок Authorization: Bearer <token>
func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.withAuth401(next, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

// withAuth401 проверяет вход; при неудаче вызывает onFail.
func (s *Server) withAuth401(next http.HandlerFunc, onFail http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// cookie omr_account, сессия единого входа (sid), сессия WordPress (dn_sso), токен приложения
		account, err := s.accountFromRequest(r)

		if account == nil || err != nil {
			onFail(w, r)
			return
		}

		ctx = context.WithValue(ctx, ctxKeyAccount, account)
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

// verifySession проверяет cookie сессии единого входа.
func (s *Server) verifySession(ctx context.Context, sessionValue string) (*db.Account, error) {
	// Cookie формат: <dieza_uid>.<signature>
	parts := strings.SplitN(sessionValue, ".", 2)
	if len(parts) != 2 {
		return nil, nil
	}

	uidHex := parts[0]
	sig := parts[1]

	// Проверка подписи
	expected := computeSessionSig(uidHex, s.cfg.SessionKey)
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return nil, nil
	}

	// Парсинг UID
	uidBytes, err := hex.DecodeString(uidHex)
	if err != nil {
		return nil, nil
	}
	var diezaUID int64
	for _, b := range uidBytes {
		diezaUID = (diezaUID << 8) | int64(b)
	}

	// Поиск или создание пользователя
	account, err := s.db.GetAccountByDiezaUID(ctx, diezaUID)
	if errors.Is(err, db.ErrNotFound) {
		// Создать нового
		account, err = s.db.CreateAccount(ctx, diezaUID, "")
	}
	if err != nil {
		return nil, err
	}

	return account, nil
}

// verifyToken проверяет API токен приложения.
func (s *Server) verifyToken(ctx context.Context, token string) (*db.Account, error) {
	// Хеш токена
	hash := sha256.Sum256([]byte(token))

	// Поиск в базе
	hashHex := hex.EncodeToString(hash[:])
	account, err := s.db.GetAccountByAPIToken(ctx, hashHex)
	if err != nil {
		return nil, err
	}

	// Обновление last_used
	go func() {
		if err := s.db.TouchAPIToken(context.Background(), hashHex); err != nil {
			log.Printf("touch api token: %v", err)
		}
	}()

	return account, nil
}

// computeSessionSig вычисляет HMAC-SHA256 для cookie.
func computeSessionSig(uidHex, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(uidHex))
	return hex.EncodeToString(mac.Sum(nil))
}

// withAuthPage — как withAuth, но человека без входа отправляет на единый вход dieza.net вместо ответа 401.
func (s *Server) withAuthPage(next http.HandlerFunc) http.HandlerFunc {
	return s.withAuth401(next, func(w http.ResponseWriter, r *http.Request) {
		back := "https://omr.dieza.net" + r.URL.RequestURI()
		http.Redirect(w, r, "https://dieza.net/login?next="+url.QueryEscape(back), http.StatusFound)
	})
}
