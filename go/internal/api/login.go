package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// renderLogin - страница входа как в оригинале (page() + login_page())
func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request) {
	body := "<h1>Вход</h1>"

	if s.oidc != nil {
		// единый вход SSO: одна кнопка, способы входа выбираются уже на sso.dieza.net
		next := "/"
		if p := r.URL.Query().Get("next"); p != "" {
			if u, err := url.Parse(p); err == nil && (u.Host == "" || u.Host == "omr.dieza.net") {
				next = safeNext(u.RequestURI())
			}
		}
		body += `<a class="btn dieza" href="/auth/login?next=` + url.QueryEscape(next) + `">Войти через DIEZA.NET</a>`
	} else {
		next := "https://omr.dieza.net/"
		if p := r.URL.Query().Get("next"); p != "" && strings.HasPrefix(p, "https://") && strings.Contains(p, ".dieza.net") {
			next = p
		}
		// три отдельных способа входа; все ведут на единый вход dieza.net и возвращают обратно
		base := "https://dieza.net/login?next=" + url.QueryEscape(next) + "&method="
		body += `<a class="btn apple" href="` + base + `apple">Войти через Apple</a>` +
			`<a class="btn tgb" href="` + base + `telegram">Войти через Telegram</a>` +
			`<a class="btn mail" href="` + base + `email">Войти по почте</a>`

	}

	html := `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>DIEZA.NET OMR</title><link rel="icon" href="/static/favicon.svg" type="image/svg+xml">` +
		`<link rel="stylesheet" href="/static/fonts.css"><link rel="stylesheet" href="/static/paid.css"></head>` +
		`<body><div class="card"><a class="home-link" href="https://dieza.net/" title="DIEZA.NET — главный сайт"><i>♯</i><b>DIEZA<span>.NET</span></b></a><a class="svc-logo" href="/"><img src="/static/omr-logo.svg" alt=""><span><b>OMR</b><small>Распознавание нот</small></span></a>` + body +
		`<p class="small"><a href="/privacy">Конфиденциальность</a> · <a href="/support">Поддержка</a></p></div></body></html>`

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, html)
}
