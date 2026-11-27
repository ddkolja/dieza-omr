package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
	if err != nil {
		// Создать нового
		account, err = s.db.CreateAccount(ctx, diezaUID, "")
		if err != nil {
			return nil, err
		}
	}

	return account, nil
}

// verifyToken проверяет API токен приложения.
func (s *Server) verifyToken(ctx context.Context, token string) (*db.Account, error) {
	// Хеш токена
	hash := sha256.Sum256([]byte(token))

	// Поиск в базе
	var account db.Account
	err := s.db.Pool().QueryRow(ctx,
		`SELECT a.id, a.dieza_uid, a.display_name, a.is_admin, a.created_at, a.deleted_at
		 FROM api_token t
		 JOIN account a ON a.id = t.account_id
		 WHERE t.token_hash = $1 AND a.deleted_at IS NULL`,
		hash[:]).Scan(&account.ID, &account.DiezaUID, &account.DisplayName, &account.IsAdmin, &account.CreatedAt, &account.DeletedAt)
	if err != nil {
		return nil, err
	}

	// Обновление last_used
	go func() {
		s.db.Pool().Exec(context.Background(),
			`UPDATE api_token SET last_used = now() WHERE token_hash = $1`,
			hash[:])
	}()

	return &account, nil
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
