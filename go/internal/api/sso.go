package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"dieza-omr/internal/auth"
	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5/middleware"
)

const maxUserInfoSeen = 4096

var errInvalidSession = errors.New("invalid session")

type accountLookup interface {
	AccountByID(ctx context.Context, accountID int64) (*db.Account, error)
	AccountByOIDC(ctx context.Context, subject, email string, verified bool, name string) (*db.Account, error)
	AccountByAPIToken(ctx context.Context, tokenHashHex string) (*db.Account, error)
}

type userInfoSeen struct {
	mu   sync.Mutex
	subs map[string]struct{}
}

func (u *userInfoSeen) has(key string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, ok := u.subs[key]
	return ok
}

func (u *userInfoSeen) mark(key string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.subs == nil {
		u.subs = make(map[string]struct{})
	} else if len(u.subs) >= maxUserInfoSeen {
		clear(u.subs)
	}
	u.subs[key] = struct{}{}
}

func (s *Server) accounts() accountLookup {
	if s.accountSvc != nil {
		return s.accountSvc
	}
	if s.svc != nil {
		return s.svc
	}
	return nil
}

func requestPath(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.Path
}

func sanitizeCookieErr(err error) string {
	var numErr *strconv.NumError
	if errors.As(err, &numErr) {
		return "invalid cookie format"
	}
	return err.Error()
}

func isUnauthenticatedErr(err error) bool {
	return errors.Is(err, http.ErrNoCookie) ||
		errors.Is(err, errInvalidSession) ||
		errors.Is(err, service.ErrNotFound) ||
		errors.Is(err, auth.ErrInvalidToken)
}

func mergeUserInfoClaims(cl, ui *auth.Claims) {
	if cl == nil || ui == nil {
		return
	}
	if cl.Email == "" {
		cl.Email = ui.Email
		cl.EmailVerified = ui.EmailVerified
	} else if !cl.EmailVerified && ui.Email != "" && strings.EqualFold(ui.Email, cl.Email) && ui.EmailVerified {
		cl.EmailVerified = true
	}
	if cl.Name == "" {
		cl.Name = ui.Name
	}
}

func (s *Server) enrichClaimsFromUserInfo(ctx context.Context, r *http.Request, client *auth.Client, accessToken string, cl *auth.Claims) bool {
	ui, err := client.UserInfo(ctx, accessToken)
	if err != nil {
		if errors.Is(err, auth.ErrUserInfoUnsupported) {
			return true
		}
		slog.WarnContext(ctx, "oidc userinfo failed",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		return false
	}
	if ui.Subject != cl.Subject {
		slog.WarnContext(ctx, "oidc userinfo subject mismatch",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.String("path", requestPath(r)),
		)
		return false
	}
	mergeUserInfoClaims(cl, ui)
	return true
}

// accountFromRequest находит аккаунт: cookie omr_account; в режиме legacy — ещё сессии dieza.net (sid, dn_sso);
// токен приложения в Authorization: Bearer — access-JWT SSO (режим oidc) или прежний api_token.
// Один порядок для страниц и для API.
func (s *Server) accountFromRequest(r *http.Request) (*db.Account, error) {
	ctx := r.Context()
	reqID := middleware.GetReqID(ctx)
	path := requestPath(r)
	var cookieErr error

	if c, e := r.Cookie(CookieName); e == nil && c.Value != "" {
		id, e := s.fromCookie(c.Value)
		if e != nil {
			msg := sanitizeCookieErr(e)
			slog.WarnContext(ctx, "auth cookie verification failed",
				slog.String("request_id", reqID),
				slog.String("path", path),
				slog.String("err", msg),
			)
			cookieErr = fmt.Errorf("%w: %s", errInvalidSession, msg)
		} else {
			accounts := s.accounts()
			if accounts == nil {
				slog.ErrorContext(ctx, "auth account service unavailable",
					slog.String("request_id", reqID),
					slog.String("path", path),
				)
				return nil, errors.New("account service unavailable")
			}
			acc, e := accounts.AccountByID(ctx, id)
			if e == nil && acc != nil {
				return acc, nil
			}
			if errors.Is(e, service.ErrNotFound) {
				slog.WarnContext(ctx, "auth cookie account not found",
					slog.String("request_id", reqID),
					slog.String("path", path),
					slog.String("err", e.Error()),
				)
				cookieErr = fmt.Errorf("%w: %w", errInvalidSession, e)
			} else {
				if e == nil {
					e = errors.New("account lookup returned nil")
				}
				slog.ErrorContext(ctx, "auth cookie account lookup failed",
					slog.String("request_id", reqID),
					slog.String("path", path),
					slog.String("err", e.Error()),
				)
				return nil, e
			}
		}
	}
	if s.oidc == nil {
		if acc, err := s.legacyAccount(r); err != nil {
			slog.ErrorContext(ctx, "legacy account lookup failed",
				slog.String("request_id", reqID),
				slog.String("path", path),
				slog.String("err", err.Error()),
			)
			return nil, err
		} else if acc != nil {
			return acc, nil
		}
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		token := strings.TrimPrefix(h, "Bearer ")
		if s.oidc != nil && strings.HasPrefix(token, "eyJ") {
			client := s.oidc
			cl, err := s.oidc.VerifyAccessToken(ctx, token)
			if err != nil && s.oidcLegacy != nil {
				// iOS ещё может слать токен прежнего SSO; при двойном отказе возвращаем ошибку основного клиента
				if lcl, lerr := s.oidcLegacy.VerifyAccessToken(ctx, token); lerr == nil {
					cl, err, client = lcl, nil, s.oidcLegacy
				}
			}
			if err != nil {
				slog.WarnContext(ctx, "bearer oidc verification failed",
					slog.String("request_id", reqID),
					slog.String("path", path),
					slog.String("err", err.Error()),
				)
				return nil, err
			}
			accounts := s.accounts()
			if accounts == nil {
				slog.ErrorContext(ctx, "oidc account service unavailable",
					slog.String("request_id", reqID),
					slog.String("path", path),
				)
				return nil, errors.New("account service unavailable")
			}
			cacheKey := client.Issuer + "\x00" + cl.Subject
			shouldMark := false
			if cl.Email == "" && !s.userInfoSeen.has(cacheKey) {
				shouldMark = s.enrichClaimsFromUserInfo(ctx, r, client, token, cl)
			}
			acc, err := accounts.AccountByOIDC(ctx, cl.Subject, cl.Email, cl.EmailVerified, cl.Name)
			if err != nil {
				slog.ErrorContext(ctx, "oidc account lookup failed",
					slog.String("request_id", reqID),
					slog.String("path", path),
					slog.String("err", err.Error()),
				)
				return nil, err
			}
			if shouldMark {
				s.userInfoSeen.mark(cacheKey)
			}
			return acc, nil
		}
		return s.verifyToken(ctx, token)
	}
	if cookieErr != nil {
		return nil, cookieErr
	}
	return nil, http.ErrNoCookie
}
