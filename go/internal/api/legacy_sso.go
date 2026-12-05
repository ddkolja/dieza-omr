package api

// Прежний единый вход dieza.net (cookie sid и dn_sso). Работает только в режиме OMR_SSO_MODE=legacy;
// после перехода на SSO и двух недель без откатов файл удаляется целиком.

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

// legacyAccount — аккаунт по сессии единого входа (sid) или WordPress (dn_sso); (nil, nil), если сессий нет.
func (s *Server) legacyAccount(r *http.Request) (*db.Account, error) {
	ctx := r.Context()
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
	return nil, nil
}
