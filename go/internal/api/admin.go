package api

import (
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"dieza-omr/internal/db"
)

// handleAdminAccess — админка выдачи доступа и промокодов.
func (s *Server) handleAdminAccess(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if !account.IsAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	q := r.URL.Query().Get("q")
	msg := r.URL.Query().Get("msg")

	ctx := r.Context()
	grants, err := s.db.ListActiveGrants(ctx)
	if err != nil {
		log.Printf("admin access: grants: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	promos, err := s.db.ListPromoCodes(ctx)
	if err != nil {
		log.Printf("admin access: promos: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var found []db.AccountMatch
	if q != "" {
		found, err = s.db.SearchAccounts(ctx, q, 20)
		if err != nil {
			log.Printf("admin access: search: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}

	// Render HTML (simplified - use template in production)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Админка доступа</title><style>
body{font:15px/1.5 system-ui,sans-serif;max-width:900px;margin:auto;padding:20px}
table{border-collapse:collapse;width:100%}td,th{border-bottom:1px solid #ddd;padding:6px;text-align:left}
input,button,select{font:inherit;padding:6px 10px;margin:2px}
.btn{background:#e8473f;color:#fff;border:0;border-radius:8px;cursor:pointer}
.note{color:#b42318}section{margin:26px 0}
</style></head><body>
<h1>Бесплатный доступ</h1>`)
	if msg != "" {
		fmt.Fprintf(w, `<p class="note">%s</p>`, html.EscapeString(msg))
	}

	// Grants table
	fmt.Fprint(w, `<section><h2>Выдачи</h2><table><tr><th>UID</th><th>Имя</th><th>До</th><th>Комментарий</th></tr>`)
	for _, g := range grants {
		name := ""
		if g.DisplayName != nil {
			name = *g.DisplayName
		}
		note := ""
		if g.Note != nil {
			note = *g.Note
		}
		fmt.Fprintf(w, `<tr><td>%d</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
			g.DiezaUID, html.EscapeString(name), g.ValidUntil.Format("02.01.2006"), html.EscapeString(note))
	}
	fmt.Fprint(w, `</table></section>`)

	// Promos table
	fmt.Fprint(w, `<section><h2>Промокоды</h2>
<form method="post" action="/admin/access/promo">
Код <input name="code" required size="14">
Дней <input name="days" value="30" size="3">
Макс. использований <input name="max_uses" value="10" size="3">
<input name="note" placeholder="для кого"> <button class="btn">Создать</button></form>
<table><tr><th>Код</th><th>Срок</th><th>Использовано</th><th>Для кого</th><th>Статус</th><th></th></tr>`)
	for _, p := range promos {
		maxUse := "∞"
		if p.MaxUses != nil {
			maxUse = strconv.Itoa(*p.MaxUses)
		}
		note := ""
		if p.Note != nil {
			note = *p.Note
		}
		statusBtn := "Отключить"
		if !p.Active {
			statusBtn = "Включить"
		}
		fmt.Fprintf(w, `<tr><td><b>%s</b></td><td>%d дн.</td><td>%d / %s</td><td>%s</td><td>%v</td><td>
<form method="post" action="/admin/access/promo-toggle" style="display:inline">
<input type="hidden" name="code" value="%s"><input type="hidden" name="active" value="%v">
<button class="btn">%s</button></form></td></tr>`,
			html.EscapeString(p.Code), p.Days, p.Used, maxUse, html.EscapeString(note), p.Active, html.EscapeString(p.Code), !p.Active, statusBtn)
	}
	fmt.Fprint(w, `</table></section>`)

	// Search users
	fmt.Fprintf(w, `<section><h2>Выдать человеку</h2>
<form method="get"><input name="q" value="%s" placeholder="почта, логин, имя или UID" size="40"> <button>Найти</button></form>`, html.EscapeString(q))
	if q != "" {
		if len(found) == 0 {
			fmt.Fprint(w, `<p>Никого не найдено. Человек должен хотя бы раз войти на dieza.net/login.</p>`)
		} else {
			fmt.Fprint(w, `<ul>`)
			for _, u := range found {
				name := ""
				if u.DisplayName != nil {
					name = *u.DisplayName
				}
				fmt.Fprintf(w, `<li>#%d %s · UID:%d
<form method="post" action="/admin/access/grant" style="display:inline">
<input type="hidden" name="uid" value="%d">
<input name="days" value="30" size="3"> дн.
<input name="note" placeholder="кто это"><button class="btn">Дать доступ</button>
</form></li>`, u.ID, html.EscapeString(name), u.DiezaUID, u.ID)
			}
			fmt.Fprint(w, `</ul>`)
		}
	}
	fmt.Fprint(w, `</section><p><a href="/">← К нотам</a></p></body></html>`)
}

// handleAdminGrant выдаёт/снимает доступ.
func (s *Server) handleAdminGrant(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if !account.IsAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin/access", http.StatusSeeOther)
		return
	}
	uid, _ := strconv.ParseInt(r.FormValue("uid"), 10, 64)
	days, _ := strconv.Atoi(r.FormValue("days"))
	note := r.FormValue("note")

	ctx := r.Context()
	var err error
	if days == 0 {
		// Снять доступ
		err = s.db.RevokeGrants(ctx, uid)
	} else {
		err = s.db.GrantAccess(ctx, uid, days, note)
	}
	var msg string
	switch {
	case err != nil:
		log.Printf("admin grant: account %d: %v", uid, err)
		msg = fmt.Sprintf("Ошибка: не удалось обновить доступ #%d", uid)
	case days > 0:
		msg = fmt.Sprintf("Пользователю #%d открыто на %d дн.", uid, days)
	default:
		msg = fmt.Sprintf("Доступ #%d снят", uid)
	}
	http.Redirect(w, r, "/admin/access?msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleAdminPromo создаёт промокод.
func (s *Server) handleAdminPromo(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if !account.IsAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin/access", http.StatusSeeOther)
		return
	}
	code := r.FormValue("code")
	days, _ := strconv.Atoi(r.FormValue("days"))
	maxUses, _ := strconv.Atoi(r.FormValue("max_uses"))
	note := r.FormValue("note")

	ctx := r.Context()
	msg := "Код создан"
	if err := s.db.CreatePromoCode(ctx, code, days, maxUses, note); err != nil {
		log.Printf("admin promo: %v", err)
		msg = "Ошибка: не удалось создать код (возможно, такой уже есть)"
	}
	http.Redirect(w, r, "/admin/access?msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleAdminPromoToggle переключает статус промокода.
func (s *Server) handleAdminPromoToggle(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if !account.IsAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin/access", http.StatusSeeOther)
		return
	}
	code := r.FormValue("code")
	v := r.FormValue("active")
	active := v == "true" || v == "1" // форма шлёт %v от bool

	ctx := r.Context()
	if err := s.db.SetPromoActive(ctx, code, active); err != nil {
		log.Printf("admin promo toggle: %v", err)
	}
	http.Redirect(w, r, "/admin/access", http.StatusSeeOther)
}
