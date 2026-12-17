package api

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
)

func renderProviderButton(provider, next string) string {
	href := html.EscapeString("/auth/login?provider=" + url.QueryEscape(provider) + "&next=" + url.QueryEscape(next))
	switch provider {
	case "google":
		return `<a class="btn google" href="` + href + `"><svg viewBox="0 0 24 24" aria-hidden="true">` +
			`<path fill="#4285F4" d="M23.745 12.27c0-.7-.06-1.4-.19-2.07H12v4.51h6.6c-.29 1.52-1.14 2.82-2.4 3.68v3.05h3.88c2.27-2.09 3.665-5.17 3.665-9.17z"/>` +
			`<path fill="#34A853" d="M12 24c3.24 0 5.95-1.08 7.93-2.91l-3.88-3.05c-1.08.72-2.45 1.16-4.05 1.16-3.12 0-5.77-2.11-6.72-4.96H1.29v3.14C3.26 21.3 7.31 24 12 24z"/>` +
			`<path fill="#FBBC05" d="M5.28 14.24c-.24-.72-.38-1.49-.38-2.24s.14-1.52.38-2.24V6.62H1.29C.47 8.24 0 10.06 0 12s.47 3.76 1.29 5.38l3.99-3.14z"/>` +
			`<path fill="#EA4335" d="M12 4.75c1.77 0 3.35.61 4.6 1.8l3.42-3.42C17.95 1.19 15.24 0 12 0 7.31 0 3.26 2.7 1.29 6.62l3.99 3.14c.95-2.85 3.6-4.96 6.72-4.96z"/>` +
			`</svg>Войти через Google</a>`
	case "github":
		return `<a class="btn github" href="` + href + `"><svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">` +
			`<path d="M12 .5C5.37.5 0 5.87 0 12.5c0 5.31 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61-.546-1.387-1.333-1.756-1.333-1.756-1.089-.745.083-.729.083-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.295 24 17.8 24 12.5 24 5.87 18.627.5 12 .5z"/>` +
			`</svg>Войти через GitHub</a>`
	case "telegram":
		return `<a class="btn tgb" href="` + href + `"><svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">` +
			`<path d="M21.94 4.66c.29-1.23-.46-1.7-1.57-1.27L2.64 10.22c-1.21.47-1.2 1.15-.21 1.46l4.54 1.42 10.52-6.64c.5-.33.95-.15.58.18l-8.52 7.69-.33 4.86c.48 0 .69-.22.96-.48l2.3-2.23 4.78 3.53c.88.49 1.51.24 1.73-.81l3.65-14.54z"/>` +
			`</svg>Войти через Telegram</a>`
	default:
		return `<a class="btn mail" href="` + href + `">Войти через ` + html.EscapeString(provider) + `</a>`
	}
}

// renderLogin - страница входа как в оригинале (page() + login_page())
func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request) {
	body := "<h1>Вход</h1>"

	if s.oidc != nil {
		next := "/"
		if p := r.URL.Query().Get("next"); p != "" {
			if u, err := url.Parse(p); err == nil && (u.Host == "" || strings.EqualFold(u.Host, s.baseURLHost())) {
				next = safeNext(u.RequestURI())
			}
		}
		providers := s.ssoProviders()
		for _, p := range providers {
			body += renderProviderButton(p, next)
		}
		if len(providers) > 0 {
			body += `<div class="sep"><span>или</span></div>`
		}
		body += `<a class="btn dieza" href="` + html.EscapeString("/auth/login?next="+url.QueryEscape(next)) + `">Войти через DIEZA.NET</a>`
	} else {
		next := s.baseURL() + "/"
		if p := r.URL.Query().Get("next"); p != "" {
			if u, err := url.Parse(p); err == nil && (strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "http")) &&
				(strings.EqualFold(u.Host, s.baseURLHost()) || strings.HasSuffix(strings.ToLower(u.Host), ".dieza.net")) {
				next = p
			}
		}
		// три отдельных способа входа; все ведут на единый вход dieza.net и возвращают обратно
		base := s.diezaURL() + "/login?next=" + url.QueryEscape(next) + "&method="
		body += `<a class="btn apple" href="` + html.EscapeString(base+"apple") + `">Войти через Apple</a>` +
			`<a class="btn tgb" href="` + html.EscapeString(base+"telegram") + `">Войти через Telegram</a>` +
			`<a class="btn mail" href="` + html.EscapeString(base+"email") + `">Войти по почте</a>`
	}

	pageHTML := `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>DIEZA.NET OMR</title><link rel="icon" href="/static/favicon.svg" type="image/svg+xml">` +
		`<link rel="stylesheet" href="/static/fonts.css"><link rel="stylesheet" href="/static/paid.css"></head>` +
		`<body><div class="card"><a class="home-link" href="` + html.EscapeString(s.diezaURL()+"/") + `" title="DIEZA.NET — главный сайт"><i>♯</i><b>DIEZA<span>.NET</span></b></a><a class="svc-logo" href="/"><img src="/static/omr-logo.svg" alt=""><span><b>OMR</b><small>Распознавание нот</small></span></a>` + body +
		`<p class="small"><a href="/privacy">Конфиденциальность</a> · <a href="/support">Поддержка</a></p></div></body></html>`

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, pageHTML)
}
