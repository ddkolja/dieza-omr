package api

// Прежний единый вход dieza.net (cookie sid и dn_sso). Работает только в режиме OMR_SSO_MODE=legacy;
// после перехода на SSO и двух недель без откатов файл удаляется целиком.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"github.com/go-chi/chi/v5/middleware"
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

func (s *Server) verifyDnSSO(value string) *dnSSO {
	secret := s.ssoSecret()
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
			sub := strconv.FormatInt(uid, 10)
			acc, err := s.getOrCreateAccount(ctx, "dieza", sub, "", &uid)
			if err != nil {
				slog.ErrorContext(ctx, "legacy sid account lookup failed",
					slog.String("request_id", middleware.GetReqID(ctx)),
					slog.String("provider", "dieza"),
					slog.String("subject", sub),
					slog.String("err", err.Error()),
				)
				return nil, err
			}
			return acc, nil
		}
	}
	if c, e := r.Cookie("dn_sso"); e == nil && c.Value != "" {
		if p := s.verifyDnSSO(c.Value); p != nil {
			name := p.Name
			if name == "" {
				name = p.Login
			}
			sub := strconv.FormatInt(p.UID, 10)
			acc, err := s.getOrCreateAccount(ctx, "dieza", sub, name, &p.UID)
			if err != nil {
				slog.ErrorContext(ctx, "legacy dn_sso account lookup failed",
					slog.String("request_id", middleware.GetReqID(ctx)),
					slog.String("provider", "dieza"),
					slog.String("subject", sub),
					slog.String("err", err.Error()),
				)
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
