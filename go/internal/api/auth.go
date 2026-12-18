package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5/middleware"
)

type ctxKey int

const ctxKeyAccount ctxKey = 1

// withAuth проверяет аутентификацию через единый вход dieza.net.
// Поддерживает: cookie omr_account, cookie dn_sso (dieza.net session), или заголовок Authorization: Bearer <token>
func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.withAuth401(next, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"unauthorized","code":"login"}`))
	})
}

// withAuth401 проверяет вход; при неудаче вызывает onFail.
func (s *Server) withAuth401(next http.HandlerFunc, onFail http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// cookie omr_account, сессия единого входа (sid), сессия WordPress (dn_sso), токен приложения
		account, err := s.accountFromRequest(r)

		if account == nil || err != nil {
			if err != nil && !errors.Is(err, http.ErrNoCookie) {
				slog.WarnContext(ctx, "auth request rejected",
					slog.String("request_id", middleware.GetReqID(ctx)),
					slog.String("path", requestPath(r)),
					slog.String("err", err.Error()),
				)
			}
			onFail(w, r)
			return
		}

		ctx = context.WithValue(ctx, ctxKeyAccount, account)
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

// verifyToken проверяет API токен приложения: подписанный HMAC-токен (newToken) или непрозрачный api_token в БД.
func (s *Server) verifyToken(ctx context.Context, token string) (*db.Account, error) {
	accounts := s.accounts()
	if accounts == nil {
		return nil, errors.New("account service unavailable")
	}
	if strings.Count(token, ".") == 2 {
		if accID, err := s.fromCookie(token); err == nil {
			acc, err := accounts.AccountByID(ctx, accID)
			if err != nil {
				if errors.Is(err, service.ErrNotFound) {
					slog.WarnContext(ctx, "app token account not found",
						slog.String("request_id", middleware.GetReqID(ctx)),
						slog.String("err", err.Error()),
					)
				} else {
					slog.ErrorContext(ctx, "app token account lookup failed",
						slog.String("request_id", middleware.GetReqID(ctx)),
						slog.String("err", err.Error()),
					)
				}
				return nil, err
			}
			return acc, nil
		} else if isSignedTokenShape(token) {
			slog.WarnContext(ctx, "app token verification failed",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.String("err", sanitizeCookieErr(err)),
			)
			return nil, errInvalidSession
		}
	}

	// Хеш непрозрачного токена
	hash := sha256.Sum256([]byte(token))

	// Поиск в базе (сервис сам отмечает last_used).
	hashHex := hex.EncodeToString(hash[:])
	account, err := accounts.AccountByAPIToken(ctx, hashHex)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			slog.WarnContext(ctx, "api token not found",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.String("err", err.Error()),
			)
		} else {
			slog.ErrorContext(ctx, "api token lookup failed",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.String("err", err.Error()),
			)
		}
		return nil, err
	}

	return account, nil
}

func isSignedTokenShape(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	if _, err := strconv.ParseInt(parts[0], 10, 64); err != nil {
		return false
	}
	_, err := strconv.ParseInt(parts[1], 10, 64)
	return err == nil
}

func (s *Server) sessionKey() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.SessionKey
}

func (s *Server) cookieSecure() bool {
	if s == nil || s.cfg == nil {
		return true
	}
	return !s.cfg.AllowInsecureCookies
}

func (s *Server) setAccountCookie(w http.ResponseWriter, accountID int64) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    s.cookieValue(accountID),
		Path:     "/",
		MaxAge:   CookieMaxAge,
		HttpOnly: true,
		Secure:   s.cookieSecure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) baseURL() string {
	if s != nil && s.cfg != nil && s.cfg.BaseURL != "" {
		return strings.TrimRight(s.cfg.BaseURL, "/")
	}
	return "https://omr.dieza.net"
}

func (s *Server) baseURLHost() string {
	u, err := url.Parse(s.baseURL())
	if err != nil {
		return ""
	}
	return u.Host
}

func (s *Server) postLogoutURL() string {
	if s != nil && s.cfg != nil && s.cfg.SSOPostLogoutURL != "" {
		return s.cfg.SSOPostLogoutURL
	}
	return s.baseURL() + "/"
}

func (s *Server) diezaURL() string {
	if s != nil && s.cfg != nil && s.cfg.DiezaURL != "" {
		return strings.TrimRight(s.cfg.DiezaURL, "/")
	}
	return "https://dieza.net"
}

func (s *Server) diezaProfileURL() string {
	if s != nil && s.cfg != nil && s.cfg.DiezaProfileURL != "" {
		return s.cfg.DiezaProfileURL
	}
	return "https://games.dieza.net/api/me"
}

func (s *Server) staticDir() string {
	if s != nil && s.cfg != nil && s.cfg.StaticDir != "" {
		return s.cfg.StaticDir
	}
	return "/home/ubuntu/dieza-omr/app/static"
}

func (s *Server) diezaSIDSecret() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.DiezaSIDSecret
}

func (s *Server) ssoSecret() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.SSOSecret
}

func (s *Server) telegramBotToken() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.TelegramBotToken
}

func (s *Server) appleBundleID() string {
	if s != nil && s.cfg != nil && s.cfg.AppleBundleID != "" {
		return s.cfg.AppleBundleID
	}
	return "net.dieza.scoreomr"
}

func (s *Server) stripeSecretKey() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.StripeSecretKey
}

func (s *Server) stripeWebhookSecret() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.StripeWebhookSecret
}

func (s *Server) appStoreSharedSecret() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return s.cfg.AppStoreSharedSecret
}

func (s *Server) allowedCORSOrigins() []string {
	if s != nil && s.cfg != nil && s.cfg.SSOEnabled() {
		return []string{s.baseURL()}
	}
	dieza := s.diezaURL()
	base := s.baseURL()
	if dieza == base {
		return []string{base}
	}
	return []string{dieza, base}
}

// withAuthPage — как withAuth, но человека без входа отправляет на единый вход dieza.net вместо ответа 401.
func (s *Server) withAuthPage(next http.HandlerFunc) http.HandlerFunc {
	return s.withAuth401(next, func(w http.ResponseWriter, r *http.Request) {
		if s.oidc != nil {
			http.Redirect(w, r, oidcLoginURL(r.URL.RequestURI()), http.StatusFound)
			return
		}
		back := s.baseURL() + r.URL.RequestURI()
		http.Redirect(w, r, s.diezaURL()+"/login?next="+url.QueryEscape(back), http.StatusFound)
	})
}
