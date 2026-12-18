package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"dieza-omr/internal/auth"
	"dieza-omr/internal/config"
	"github.com/go-chi/chi/v5/middleware"
)

const (
	oidcStateCookie       = "omr_oidc_state"
	oidcIDTokenHintCookie = "omr_id_token_hint"
	oidcStateTTL          = 10 * time.Minute
	// accessAudiences — клиенты SSO, чьи access-токены принимает API (веб и iOS).
	oidcIOSClientID = "omr-ios"
)

// newOIDCClient возвращает OIDC-клиента SSO или nil, если режим legacy.
// Секрет необязателен: без него клиент публичный (goauth, PKCE). goauth выпускает access-токены с
// aud = свой issuer, старый SSO — с aud = client_id.
func newOIDCClient(cfg *config.Config) *auth.Client {
	if !cfg.SSOEnabled() {
		return nil
	}
	return &auth.Client{
		Issuer: cfg.SSOIssuer, ClientID: cfg.SSOClientID, ClientSecret: cfg.SSOClientSecret,
		RedirectURL: cfg.SSORedirectURL, Scopes: cfg.SSOScopes,
		AccessAudiences:  []string{cfg.SSOIssuer, cfg.SSOClientID, oidcIOSClientID},
		AllowedClientIDs: []string{cfg.SSOClientID, oidcIOSClientID},
	}
}

// newLegacyOIDCClient — проверяющий Bearer-токены прежнего SSO (iOS на время миграции): без секрета,
// только VerifyAccessToken. nil, если режим legacy или OMR_SSO_LEGACY_ISSUER не задан.
func newLegacyOIDCClient(cfg *config.Config) *auth.Client {
	if !cfg.SSOEnabled() || cfg.SSOLegacyIssuer == "" {
		return nil
	}
	return &auth.Client{
		Issuer: cfg.SSOLegacyIssuer, ClientID: oidcIOSClientID,
		RedirectURL: cfg.SSORedirectURL, Scopes: cfg.SSOScopes,
		AccessAudiences:  []string{cfg.SSOClientID, oidcIOSClientID},
		AllowedClientIDs: []string{cfg.SSOClientID, oidcIOSClientID},
	}
}

// oidcState — содержимое подписанного cookie между /auth/login и /auth/callback.
type oidcState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	App      bool   `json:"a,omitempty"`
	Exp      int64  `json:"e"`
}

func (s *Server) stateMAC(body string) string {
	mac := hmac.New(sha256.New, []byte(s.sessionKey()))
	mac.Write([]byte("oidc-state." + body))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) sealState(st oidcState) string {
	if s.sessionKey() == "" {
		return ""
	}
	raw, _ := json.Marshal(st)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + s.stateMAC(body)
}

func (s *Server) openState(value string) (*oidcState, error) {
	if s.sessionKey() == "" {
		return nil, errors.New("ключ сессии не настроен")
	}
	i := strings.LastIndex(value, ".")
	if i <= 0 {
		return nil, errors.New("формат")
	}
	body, sig := value[:i], value[i+1:]
	if !hmac.Equal([]byte(sig), []byte(s.stateMAC(body))) {
		return nil, errors.New("подпись")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, err
	}
	var st oidcState
	if json.Unmarshal(raw, &st) != nil || st.Exp < time.Now().Unix() {
		return nil, errors.New("срок")
	}
	return &st, nil
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// safeNext допускает только путь внутри omr: «/…», не «//…» и не «/\…».
func safeNext(next string) string {
	if next == "" || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/"
	}
	return next
}

func (s *Server) clearStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: "", Path: "/auth", MaxAge: -1, HttpOnly: true, Secure: s.cookieSecure(), SameSite: http.SameSiteLaxMode})
}

func (s *Server) ssoProviders() []string {
	if s != nil && s.cfg != nil && s.cfg.SSOProviders != nil {
		return s.cfg.SSOProviders
	}
	return []string{"google", "github", "telegram"}
}

// handleOIDCLogin начинает код-флоу: state/nonce/verifier в подписанном cookie, редирект на SSO.
func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	idpHint := ""
	if raw := r.URL.Query().Get("provider"); raw != "" {
		p := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(s.ssoProviders(), p) {
			http.Error(w, "неизвестный способ входа", http.StatusBadRequest)
			return
		}
		idpHint = p
	}
	state, e1 := randomString(24)
	nonce, e2 := randomString(24)
	verifier, e3 := auth.PKCEVerifier()
	if e1 != nil || e2 != nil || e3 != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	u, err := s.oidc.AuthCodeURLWithHint(r.Context(), state, nonce, verifier, idpHint)
	if err != nil {
		slog.WarnContext(r.Context(), "oidc login auth url failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		http.Error(w, "Единый вход временно недоступен", http.StatusBadGateway)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: oidcStateCookie, Path: "/auth", MaxAge: int(oidcStateTTL.Seconds()), HttpOnly: true, Secure: s.cookieSecure(), SameSite: http.SameSiteLaxMode,
		Value: s.sealState(oidcState{State: state, Nonce: nonce, Verifier: verifier, Next: safeNext(r.URL.Query().Get("next")), App: r.URL.Query().Get("app") == "1", Exp: time.Now().Add(oidcStateTTL).Unix()}),
	})
	http.Redirect(w, r, u, http.StatusFound)
}

// handleAuthCallback — возврат с SSO: проверяет state, меняет code на токены, проверяет id_token, ставит cookie аккаунта.
func (s *Server) handleAuthCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	c, err := r.Cookie(oidcStateCookie)
	s.clearStateCookie(w)
	if err != nil {
		http.Redirect(w, r, "/auth/login", http.StatusFound)
		return
	}
	st, err := s.openState(c.Value)
	q := r.URL.Query()
	if err != nil || q.Get("state") == "" || !hmac.Equal([]byte(q.Get("state")), []byte(st.State)) {
		http.Error(w, "Сессия входа устарела, попробуйте ещё раз", http.StatusBadRequest)
		return
	}
	if e := q.Get("error"); e != "" {
		slog.WarnContext(r.Context(), "oidc callback sso error",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("sso_error", e),
		)
		http.Redirect(w, r, "/auth/login", http.StatusFound)
		return
	}
	code := q.Get("code")
	if code == "" {
		http.Error(w, "нет кода авторизации", http.StatusBadRequest)
		return
	}
	tok, err := s.oidc.Exchange(r.Context(), code, st.Verifier)
	if err != nil {
		slog.WarnContext(r.Context(), "oidc callback token exchange failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		http.Error(w, "Не удалось войти", http.StatusBadGateway)
		return
	}
	cl, err := s.oidc.VerifyIDToken(r.Context(), tok.IDToken, st.Nonce)
	if err != nil {
		slog.WarnContext(r.Context(), "oidc callback id_token verify failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		http.Error(w, "Не удалось войти", http.StatusUnauthorized)
		return
	}
	if cl.Email == "" || !cl.EmailVerified {
		s.enrichClaimsFromUserInfo(r.Context(), r, s.oidc, tok.AccessToken, cl)
	}
	accounts := s.accounts()
	if accounts == nil {
		slog.ErrorContext(r.Context(), "oidc callback: account service unavailable",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
		)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	acc, err := accounts.AccountByOIDC(r.Context(), cl.Subject, cl.Email, cl.EmailVerified, cl.Name)
	if err != nil {
		slog.ErrorContext(r.Context(), "oidc callback account lookup failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("provider", "sso"),
			slog.String("subject", cl.Subject),
			slog.String("err", err.Error()),
		)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if st.App {
		tok := s.newToken(acc)
		if tok == "" {
			slog.ErrorContext(r.Context(), "oidc callback sign app token failed",
				slog.String("request_id", middleware.GetReqID(r.Context())),
				slog.Int64("account_id", acc.ID),
			)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "scoreomr://auth?token="+url.QueryEscape(tok), http.StatusFound)
		return
	}
	s.setAccountCookie(w, acc.ID)
	if tok.IDToken != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     oidcIDTokenHintCookie,
			Value:    tok.IDToken,
			Path:     "/auth/logout",
			MaxAge:   CookieMaxAge,
			HttpOnly: true,
			Secure:   s.cookieSecure(),
			SameSite: http.SameSiteLaxMode,
		})
	}
	http.Redirect(w, r, safeNext(st.Next), http.StatusFound)
}

// handleOIDCLogout очищает cookie аккаунта и завершает сессию в SSO.
func (s *Server) handleOIDCLogout(w http.ResponseWriter, r *http.Request) {
	idTokenHint := ""
	if c, err := r.Cookie(oidcIDTokenHintCookie); err == nil {
		idTokenHint = c.Value
	}
	secure := s.cookieSecure()
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: oidcIDTokenHintCookie, Value: "", Path: "/auth/logout", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	u, err := s.oidc.EndSessionURL(r.Context(), idTokenHint, s.postLogoutURL())
	if err != nil {
		slog.WarnContext(r.Context(), "oidc logout end_session failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

// oidcLoginURL — куда отправлять человека без входа.
func oidcLoginURL(next string) string { return "/auth/login?next=" + url.QueryEscape(next) }
