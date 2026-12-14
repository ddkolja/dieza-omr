package api

import (
	"net/http"
	"strings"

	"dieza-omr/internal/db"
)

// accountFromRequest находит аккаунт: cookie omr_account; в режиме legacy — ещё сессии dieza.net (sid, dn_sso);
// токен приложения в Authorization: Bearer — access-JWT SSO (режим oidc) или прежний api_token.
// Один порядок для страниц и для API.
func (s *Server) accountFromRequest(r *http.Request) (*db.Account, error) {
	ctx := r.Context()

	if c, e := r.Cookie(CookieName); e == nil && c.Value != "" {
		if id, e := s.fromCookie(c.Value); e == nil {
			if acc, e := s.svc.AccountByID(ctx, id); e == nil && acc != nil {
				return acc, nil
			}
		}
	}
	if s.oidc == nil {
		if acc, err := s.legacyAccount(r); acc != nil || err != nil {
			return acc, err
		}
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		token := strings.TrimPrefix(h, "Bearer ")
		if s.oidc != nil && strings.HasPrefix(token, "eyJ") {
			cl, err := s.oidc.VerifyAccessToken(ctx, token)
			if err != nil && s.oidcLegacy != nil {
				// iOS ещё может слать токен прежнего SSO; при двойном отказе возвращаем ошибку основного клиента
				if lcl, lerr := s.oidcLegacy.VerifyAccessToken(ctx, token); lerr == nil {
					cl, err = lcl, nil
				}
			}
			if err != nil {
				return nil, err
			}
			return s.svc.AccountByOIDC(ctx, cl.Subject, cl.Email, cl.EmailVerified, cl.Name)
		}
		return s.verifyToken(ctx, token)
	}
	return nil, http.ErrNoCookie
}
