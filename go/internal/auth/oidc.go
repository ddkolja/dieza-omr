// Package auth — клиент единого входа SSO (OIDC): authorization code + PKCE, проверка ID/access JWT по JWKS.
package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	discoveryTTL    = time.Hour
	jwksTTL         = 10 * time.Minute
	jwksMinRefetch  = time.Minute // перезапрос JWKS по неизвестному kid — не чаще
	clockLeeway     = 30 * time.Second
	maxResponseBody = 1 << 20
)

var (
	// ErrInvalidToken помечает ошибки отклонения невалидного или просроченного JWT
	// (в отличие от сетевых/инфраструктурных сбоев discovery/JWKS).
	ErrInvalidToken = errors.New("oidc: invalid token")
	// ErrUserInfoUnsupported возвращается, если discovery не объявил userinfo_endpoint.
	ErrUserInfoUnsupported = errors.New("oidc userinfo: endpoint не объявлен")
)

type tokenError struct{ msg string }

func (e tokenError) Error() string        { return e.msg }
func (e tokenError) Is(target error) bool { return target == ErrInvalidToken }

// Client — OIDC-клиент OMR для sso.dieza.net.
type Client struct {
	Issuer, ClientID, ClientSecret, RedirectURL, Scopes string
	// AccessAudiences — допустимые aud access-токена; по умолчанию только ClientID. goauth выпускает access с
	// aud = свой issuer, старый SSO — с aud = client_id (omr-web, omr-ios).
	AccessAudiences []string
	// AllowedClientIDs — допустимые значения клейма client_id access-токена (goauth его выставляет). Сужает
	// расширение aud=issuer: токен чужого клиента того же issuer не проходит. Токен без client_id (старый SSO)
	// проверяется только по aud. Пустой список — проверка выключена.
	AllowedClientIDs []string
	HTTP             *http.Client

	mu          sync.Mutex
	disc        *Discovery
	discAt      time.Time
	keys        map[string]*rsa.PublicKey
	keysAt      time.Time
	lastRefetch time.Time
}

type Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
}

// Claims — проверенные поля токена.
type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Issuer        string
	Audiences     []string
	ExpiresAt     int64
	Nonce         string
	Scopes        []string
	ClientID      string // клейм client_id (есть у access-токена goauth/Hydra; у id_token обычно нет)
}

type rawClaims struct {
	Subject       string          `json:"sub"`
	Email         string          `json:"email"`
	EmailVerified bool            `json:"email_verified"`
	Name          string          `json:"name"`
	Issuer        string          `json:"iss"`
	Audience      json.RawMessage `json:"aud"`
	ExpiresAt     float64         `json:"exp"`
	Nonce         string          `json:"nonce"`
	Scope         json.RawMessage `json:"scope"`
	Scp           json.RawMessage `json:"scp"`
	ClientID      string          `json:"client_id"`
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *Client) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: статус %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponseBody)).Decode(out)
}

func (c *Client) discovery(ctx context.Context) (*Discovery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disc != nil && time.Since(c.discAt) < discoveryTTL {
		return c.disc, nil
	}
	var d Discovery
	if err := c.getJSON(ctx, strings.TrimRight(c.Issuer, "/")+"/.well-known/openid-configuration", &d); err != nil {
		if c.disc != nil { // SSO временно недоступен — работаем на прежнем кэше
			return c.disc, nil
		}
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	if d.Issuer != strings.TrimRight(c.Issuer, "/") {
		return nil, fmt.Errorf("oidc discovery: issuer %q не совпадает с настроенным", d.Issuer)
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "" {
		return nil, errors.New("oidc discovery: неполный документ")
	}
	c.disc, c.discAt = &d, time.Now()
	return c.disc, nil
}

// PKCEVerifier — случайный code_verifier (32 байта, base64url).
func PKCEVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// AuthCodeURL — адрес /oauth2/auth с PKCE (S256), state и nonce.
func (c *Client) AuthCodeURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	return c.AuthCodeURLWithHint(ctx, state, nonce, verifier, "")
}

// AuthCodeURLWithHint — адрес /oauth2/auth с PKCE (S256), state, nonce и опциональным idp_hint.
func (c *Client) AuthCodeURLWithHint(ctx context.Context, state, nonce, verifier, idpHint string) (string, error) {
	d, err := c.discovery(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{
		"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {c.RedirectURL}, "scope": {c.Scopes},
		"state": {state}, "nonce": {nonce},
		"code_challenge": {pkceChallenge(verifier)}, "code_challenge_method": {"S256"},
	}
	if idpHint != "" {
		q.Set("idp_hint", idpHint)
	}
	return d.AuthorizationEndpoint + "?" + q.Encode(), nil
}

// Exchange меняет code на токены. Конфиденциальный клиент (ClientSecret задан) — client_secret_basic;
// публичный (goauth, секрета нет) — без Authorization, защита — PKCE. client_id всегда в теле формы.
func (c *Client) Exchange(ctx context.Context, code, verifier string) (*TokenResponse, error) {
	d, err := c.discovery(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {c.RedirectURL}, "code_verifier": {verifier}, "client_id": {c.ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(c.ClientSecret))
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc exchange: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc exchange: статус %d", resp.StatusCode)
	}
	var tr TokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("oidc exchange: %w", err)
	}
	if tr.IDToken == "" || tr.AccessToken == "" {
		return nil, errors.New("oidc exchange: в ответе нет id_token/access_token")
	}
	return &tr, nil
}

// VerifyIDToken проверяет подпись, iss, aud (= ClientID), exp и nonce.
func (c *Client) VerifyIDToken(ctx context.Context, raw, nonce string) (*Claims, error) {
	cl, err := c.verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	if !contains(cl.Audiences, c.ClientID) {
		return nil, tokenError{"id_token: aud не содержит client_id"}
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(cl.Nonce), []byte(nonce)) != 1 {
		return nil, tokenError{"id_token: nonce не совпал"}
	}
	return cl, nil
}

// VerifyAccessToken проверяет access-JWT SSO (Bearer приложения): подпись, iss, aud из AccessAudiences, exp, scope openid,
// client_id (если клейм есть) из AllowedClientIDs.
func (c *Client) VerifyAccessToken(ctx context.Context, raw string) (*Claims, error) {
	cl, err := c.verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	auds := c.AccessAudiences
	if len(auds) == 0 {
		auds = []string{c.ClientID}
	}
	ok := false
	for _, a := range auds {
		if contains(cl.Audiences, a) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, tokenError{"access_token: aud не допускается"}
	}
	if !contains(cl.Scopes, "openid") {
		return nil, tokenError{"access_token: нет scope openid"}
	}
	if cl.ClientID != "" && len(c.AllowedClientIDs) > 0 && !contains(c.AllowedClientIDs, cl.ClientID) {
		return nil, tokenError{"access_token: client_id не допускается"}
	}
	return cl, nil
}

// UserInfo запрашивает userinfo_endpoint с Bearer accessToken и проверяет HTTP 200 и непустой sub.
func (c *Client) UserInfo(ctx context.Context, accessToken string) (*Claims, error) {
	if accessToken == "" {
		return nil, errors.New("oidc userinfo: пустой access_token")
	}
	d, err := c.discovery(ctx)
	if err != nil {
		return nil, err
	}
	if d.UserInfoEndpoint == "" {
		return nil, ErrUserInfoUnsupported
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.UserInfoEndpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("oidc userinfo: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc userinfo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc userinfo: статус %d", resp.StatusCode)
	}
	var ui struct {
		Subject       string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBody)).Decode(&ui); err != nil {
		return nil, fmt.Errorf("oidc userinfo: %w", err)
	}
	if ui.Subject == "" {
		return nil, errors.New("oidc userinfo: нет sub")
	}
	return &Claims{
		Subject:       ui.Subject,
		Email:         ui.Email,
		EmailVerified: ui.EmailVerified,
		Name:          ui.Name,
	}, nil
}

// EndSessionURL — адрес выхода из SSO (RP-initiated logout).
func (c *Client) EndSessionURL(ctx context.Context, idTokenHint, postLogout string) (string, error) {
	d, err := c.discovery(ctx)
	if err != nil {
		return "", err
	}
	if d.EndSessionEndpoint == "" {
		return "", errors.New("SSO не объявил end_session_endpoint")
	}
	q := url.Values{"post_logout_redirect_uri": {postLogout}}
	if idTokenHint != "" {
		q.Set("id_token_hint", idTokenHint)
	}
	return d.EndSessionEndpoint + "?" + q.Encode(), nil
}

func (c *Client) verify(ctx context.Context, raw string) (*Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[2] == "" {
		return nil, tokenError{"jwt: неверный формат"}
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, tokenError{"jwt: заголовок"}
	}
	var h struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(hb, &h) != nil || h.Alg != "RS256" || h.Kid == "" {
		return nil, tokenError{"jwt: допускается только RS256 с kid"}
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, tokenError{"jwt: подпись"}
	}
	key, err := c.key(ctx, h.Kid)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return nil, tokenError{"jwt: подпись неверна"}
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, tokenError{"jwt: payload"}
	}
	var rc rawClaims
	if err := json.Unmarshal(pb, &rc); err != nil {
		return nil, tokenError{"jwt: payload"}
	}
	if rc.Issuer != strings.TrimRight(c.Issuer, "/") {
		return nil, tokenError{"jwt: iss не совпал"}
	}
	if rc.Subject == "" {
		return nil, tokenError{"jwt: нет sub"}
	}
	if time.Unix(int64(rc.ExpiresAt), 0).Add(clockLeeway).Before(time.Now()) {
		return nil, tokenError{"jwt: срок действия истёк"}
	}
	return &Claims{
		Subject: rc.Subject, Email: rc.Email, EmailVerified: rc.EmailVerified, Name: rc.Name, Issuer: rc.Issuer,
		Audiences: stringsOrString(rc.Audience), ExpiresAt: int64(rc.ExpiresAt), Nonce: rc.Nonce,
		Scopes: append(strings.Fields(firstString(rc.Scope)), stringsOrString(rc.Scp)...), ClientID: rc.ClientID,
	}, nil
}

// key возвращает ключ по kid; по неизвестному kid перезапрашивает JWKS (не чаще раза в минуту).
func (c *Client) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys != nil && time.Since(c.keysAt) < jwksTTL {
		if k, ok := c.keys[kid]; ok {
			return k, nil
		}
		if time.Since(c.lastRefetch) < jwksMinRefetch {
			return nil, tokenError{"jwt: неизвестный kid"}
		}
	}
	d := c.disc
	if d == nil || time.Since(c.discAt) >= discoveryTTL {
		c.mu.Unlock()
		nd, err := c.discovery(ctx)
		c.mu.Lock()
		if err != nil {
			return nil, err
		}
		d = nd
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	c.lastRefetch = time.Now()
	if err := c.getJSON(ctx, d.JWKSURI, &set); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		nb, e1 := base64.RawURLEncoding.DecodeString(k.N)
		eb, e2 := base64.RawURLEncoding.DecodeString(k.E)
		if e1 != nil || e2 != nil || len(nb) == 0 || len(eb) == 0 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(new(big.Int).SetBytes(eb).Int64())}
	}
	c.keys, c.keysAt = keys, time.Now()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, tokenError{"jwt: неизвестный kid"}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// stringsOrString разбирает JSON-значение «строка или массив строк» (aud, scp).
func stringsOrString(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

func firstString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}
