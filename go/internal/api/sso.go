package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
)

// dnSSO — сессия WordPress dieza.net (cookie dn_sso на .dieza.net): человек, который вошёл на сайте dieza.net,
// входит и в omr без второго входа. Подпись: hex(HMAC-SHA256(payload, OMR_SSO_SECRET)).
type dnSSO struct {
	UID   int64  `json:"uid"`
	Login string `json:"login"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	Exp   int64  `json:"exp"`
}

func verifyDnSSO(value string) *dnSSO {
	secret := os.Getenv("OMR_SSO_SECRET")
	i := strings.LastIndex(value, ".")
	if secret == "" || i <= 0 {
		return nil
	}
	payload, sig := value[:i], value[i+1:]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	if !hmac.Equal([]byte(sig), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	if err != nil {
		return nil
	}
	var p dnSSO
	if json.Unmarshal(raw, &p) != nil || p.UID <= 0 || p.Exp < time.Now().Unix() {
		return nil
	}
	return &p
}

// accountFromRequest находит аккаунт по любому из способов: cookie omr_account, сессия единого входа (sid),
// сессия WordPress (dn_sso), токен приложения. Один порядок для страниц и для API.
func (s *Server) accountFromRequest(r *http.Request) (*db.Account, error) {
	ctx := r.Context()

	if c, e := r.Cookie(CookieName); e == nil && c.Value != "" {
		if id, e := s.fromCookie(c.Value); e == nil {
			if acc, e := s.svc.AccountByID(ctx, id); e == nil && acc != nil {
				return acc, nil
			}
		}
	}
	if c, e := r.Cookie("sid"); e == nil && c.Value != "" {
		if uid := s.diezaSID(c.Value); uid > 0 {
			return s.getOrCreateAccount(ctx, "dieza", strconv.FormatInt(uid, 10), "", &uid)
		}
	}
	if c, e := r.Cookie("dn_sso"); e == nil && c.Value != "" {
		if p := verifyDnSSO(c.Value); p != nil {
			name := p.Name
			if name == "" {
				name = p.Login
			}
			acc, err := s.getOrCreateAccount(ctx, "dieza", strconv.FormatInt(p.UID, 10), name, &p.UID)
			if err != nil {
				return nil, err
			}
			// администратор WordPress остаётся администратором и в omr
			if p.Admin != acc.IsAdmin {
				if err := s.svc.SetAdmin(ctx, acc.ID, p.Admin); err == nil {
					acc.IsAdmin = p.Admin
				}
			}
			return acc, nil
		}
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return s.verifyToken(ctx, strings.TrimPrefix(h, "Bearer "))
	}
	return nil, http.ErrNoCookie
}
