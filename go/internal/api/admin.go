package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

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

	// Grants
	rows, _ := s.db.Pool().Query(r.Context(), `
		SELECT e.account_id, a.dieza_uid, a.display_name, e.valid_until, e.note
		FROM entitlement e
		JOIN account a ON a.id = e.account_id
		WHERE e.source IN ('grant','admin') AND e.valid_until > now()
		ORDER BY e.valid_until DESC`)

	type GrantRow struct {
		AccountID   int64
		DiezaUID    int64
		DisplayName *string
		ValidUntil  time.Time
		Note        *string
	}
	var grants []GrantRow
	for rows.Next() {
		var g GrantRow
		rows.Scan(&g.AccountID, &g.DiezaUID, &g.DisplayName, &g.ValidUntil, &g.Note)
		grants = append(grants, g)
	}
	rows.Close()

	// Promos
	promoRows, _ := s.db.Pool().Query(r.Context(), `
		SELECT code, days, used, max_uses, active, note FROM promo_code ORDER BY created_at DESC`)

	type PromoRow struct {
		Code      string
		Days      int
		Used      int
		MaxUses   *int
		Active    bool
		Note      *string
	}
	var promos []PromoRow
	for promoRows.Next() {
		var p PromoRow
		promoRows.Scan(&p.Code, &p.Days, &p.Used, &p.MaxUses, &p.Active, &p.Note)
		promos = append(promos, p)
	}
	promoRows.Close()

	// Found users
	var found []map[string]any
	if q != "" {
		foundRows, _ := s.db.Pool().Query(r.Context(), `
			SELECT id, dieza_uid, display_name, email
			FROM account
			WHERE dieza_uid::text ILIKE $1 OR display_name ILIKE $1 OR email ILIKE $1
			LIMIT 20`, "%"+q+"%")
		for foundRows.Next() {
			var id, diezaUID int64
			var name, email *string
			foundRows.Scan(&id, &diezaUID, &name, &email)
			found = append(found, map[string]any{
				"id": id, "dieza_uid": diezaUID, "name": name, "email": email,
			})
		}
		foundRows.Close()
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
		fmt.Fprintf(w, `<p class="note">%s</p>`, msg)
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
			g.DiezaUID, name, g.ValidUntil.Format("02.01.2006"), note)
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
			p.Code, p.Days, p.Used, maxUse, note, p.Active, p.Code, !p.Active, statusBtn)
	}
	fmt.Fprint(w, `</table></section>`)

	// Search users
	fmt.Fprintf(w, `<section><h2>Выдать человеку</h2>
<form method="get"><input name="q" value="%s" placeholder="почта, логин, имя или UID" size="40"> <button>Найти</button></form>`, q)
	if q != "" {
		if len(found) == 0 {
			fmt.Fprint(w, `<p>Никого не найдено. Человек должен хотя бы раз войти на dieza.net/login.</p>`)
		} else {
			fmt.Fprint(w, `<ul>`)
			for _, u := range found {
				name := ""
				if u["name"] != nil {
					name = u["name"].(string)
				}
				email := ""
				if u["email"] != nil {
					email = u["email"].(string)
				}
				diezaUID := u["dieza_uid"].(int64)
				uid := u["id"].(int64)
				fmt.Fprintf(w, `<li>#%d %s · %s · UID:%d
<form method="post" action="/admin/access/grant" style="display:inline">
<input type="hidden" name="uid" value="%d">
<input name="days" value="30" size="3"> дн.
<input name="note" placeholder="кто это"><button class="btn">Дать доступ</button>
</form></li>`, uid, name, email, diezaUID, uid)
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
	if days == 0 {
		// Снять доступ
		_, _ = s.db.Pool().Exec(ctx, `
			DELETE FROM entitlement WHERE account_id = $1 AND source IN ('grant','admin')`, uid)
	} else {
		_, _ = s.db.Pool().Exec(ctx, `
			INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
			VALUES ($1, 'grant', 'admin_grant', now(), now() + make_interval(days => $2), $3)
			ON CONFLICT (account_id, source, external_id) DO UPDATE SET
				valid_until = EXCLUDED.valid_until, note = EXCLUDED.note`, uid, days, note)
	}
	msg := "Доступ обновлён"
	if days > 0 {
		msg = fmt.Sprintf("Пользователю #%d открыто на %d дн.", uid, days)
	} else {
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
	_, err := s.db.Pool().Exec(ctx, `
		INSERT INTO promo_code (code, days, max_uses, used, active, note, created_at)
		VALUES ($1, $2, $3, 0, true, $4, now())`, code, days, maxUses, note)
	msg := "Код создан"
	if err != nil {
		msg = "Ошибка: " + err.Error()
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
	active := r.FormValue("active") == "1"

	ctx := r.Context()
	_, _ = s.db.Pool().Exec(ctx, `UPDATE promo_code SET active = $1 WHERE code = $2`, active, code)
	http.Redirect(w, r, "/admin/access", http.StatusSeeOther)
}