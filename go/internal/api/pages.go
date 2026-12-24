package api

import (
	"context"
	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5/middleware"
	"html"
	"log"
	"log/slog"
	"net/http"
	"net/url"
)

// handlePrivacy и handleSupport отдают страницы без входа.
func (s *Server) handlePrivacy(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, s.staticDir()+"/privacy.html")
}

func (s *Server) handleSupport(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, s.staticDir()+"/support.html")
}

// handleSupportPost принимает обращение из формы поддержки.
func (s *Server) handleSupportPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Contact string `json:"contact"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil ||
		len(in.Contact) < 3 || len(in.Contact) > 200 || in.Message == "" || len(in.Message) > 5000 {
		http.Error(w, `{"detail":"Проверьте адрес и сообщение"}`, http.StatusBadRequest)
		return
	}
	if err := s.svc.AddSupportMessage(r.Context(), in.Contact, in.Message); err != nil {
		s.respondInternalError(w, r, "internal error", "support message failed", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"ok":true}`))
}

type accountMeReader interface {
	Entitled(ctx context.Context, accountID int64) (bool, error)
	IdentityProviders(ctx context.Context, accountID int64) ([]string, error)
}

// handleAPIMe — ответ для приложения.
func (s *Server) handleAPIMe(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	appStoreEntitled := s.syncAppStoreHeader(r.Context(), account.ID, r)
	s.writeAPIMeWithHeader(w, r, s.svc, appStoreEntitled)
}

func (s *Server) writeAPIMe(w http.ResponseWriter, r *http.Request, reader accountMeReader) {
	s.writeAPIMeWithHeader(w, r, reader, false)
}

func (s *Server) writeAPIMeWithHeader(w http.ResponseWriter, r *http.Request, reader accountMeReader, appStoreEntitled bool) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	entitled := appStoreEntitled
	if !entitled {
		var err error
		entitled, err = reader.Entitled(ctx, account.ID)
		if err != nil {
			s.respondInternalError(w, r, "internal error", "api/me entitlement check failed", err, slog.Int64("account_id", account.ID))
			return
		}
	}
	methods, err := reader.IdentityProviders(ctx, account.ID)
	if err != nil {
		slog.Warn("list identity providers", "account_id", account.ID, "err", err)
		methods = []string{}
	} else if methods == nil {
		methods = []string{}
	}

	name := "Аккаунт"
	if account.DisplayName != nil && *account.DisplayName != "" {
		name = *account.DisplayName
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"id":       fmt.Sprintf("%032x", account.ID),
		"name":     name,
		"methods":  methods,
		"entitled": entitled,
	}); err != nil {
		slog.Warn("encode /api/me response", "account_id", account.ID, "err", err)
	}
}

// handleDeleteMe мягко удаляет аккаунт и его проекты (DELETE /api/me для ScoreOMR).
func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	if err := s.deleteAccount(ctx, account.ID); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, `{"detail":"Аккаунт не найден"}`, http.StatusNotFound)
			return
		}
		slog.ErrorContext(ctx, "delete account failed",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.Int64("account_id", account.ID),
			slog.String("err", err.Error()),
		)
		http.Error(w, `{"detail":"Не удалось удалить аккаунт"}`, http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cookieSecure(), SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func simplePage(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>DIEZA.NET OMR</title><link rel="icon" href="/static/favicon.svg" type="image/svg+xml"><link rel="stylesheet" href="/static/fonts.css"><link rel="stylesheet" href="/static/paid.css"></head>
<body><div class="card"><a class="home-link" href="https://dieza.net/" title="DIEZA.NET — главный сайт"><i>♯</i><b>DIEZA<span>.NET</span></b></a><a class="svc-logo" href="/"><img src="/static/omr-logo.svg" alt=""><span><b>OMR</b><small>Распознавание нот</small></span></a>%s
<p class="small"><a href="/privacy">Конфиденциальность</a> · <a href="/support">Поддержка</a></p></div></body></html>`, body)
}

// handleSubscribe — страница подписки.
func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if ok, _ := s.svc.Entitled(r.Context(), account.ID); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	simplePage(w, `<h1>Распознавание — по подписке</h1>
<p><b>Первая неделя бесплатно, затем 5 € в месяц.</b> Оформить подписку можно в приложении Dieza ScoreOMR для iPhone, iPad и Mac; она действует и на сайте при входе тем же аккаунтом.</p>
<a class="link" href="/promo">Есть промокод</a><a class="link" href="/">← К моим нотам</a><a class="link" href="/auth/logout">Выйти</a>`)
}

// handlePromo показывает форму промокода, handlePromoPost применяет его.
func (s *Server) handlePromo(w http.ResponseWriter, r *http.Request) {
	note := ""
	if m := r.URL.Query().Get("msg"); m != "" {
		note = `<p class="note">` + html.EscapeString(m) + `</p>`
	}
	simplePage(w, `<h1>Промокод</h1><p>Введите код — распознавание откроется на указанный срок на сайте и в приложении.</p>`+note+
		`<form method="post" action="/promo"><input name="code" required maxlength="40" placeholder="Код" style="width:100%;box-sizing:border-box;height:44px;border:1px solid #d0d5dd;border-radius:11px;padding:0 12px;font:inherit;margin:0 0 12px;text-transform:uppercase"><button class="btn">Применить</button></form>
<a class="link" href="/">← К моим нотам</a>`)
}

func (s *Server) handlePromoPost(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	msg := ""
	until, err := s.svc.RedeemPromo(r.Context(), account.ID, r.PostFormValue("code"))
	switch err {
	case nil:
		msg = "Готово: распознавание открыто до " + until.Format("02.01.2006") + "."
	case db.ErrPromoUnknown, db.ErrPromoUsed, db.ErrPromoLimit:
		msg = err.Error()
	default:
		msg = "Не удалось применить код. Попробуйте позже."
	}
	http.Redirect(w, r, "/promo?msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleListJobs отдаёт список в виде, который ждёт страница.
// Данные берутся батчем: ListScores (с паспортом) + ListJobExtras (4 запроса на аккаунт),
// карточки собирает общий с jobResponse сборщик buildJobCard.
func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	scores, err := s.svc.ListScores(ctx, account.ID, 100, 0)
	if err != nil {
		s.respondInternalError(w, r, "internal error", "list jobs failed", err, slog.Int64("account_id", account.ID))
		return
	}
	extras, err := s.svc.ListJobExtras(ctx, account.ID)
	if err != nil {
		log.Printf("list job extras: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	jobs := make([]map[string]any, 0, len(scores))
	for _, sc := range scores {
		var run *db.RunCard
		var exports []db.RunExport
		var edits []db.EditBrief
		if rc := extras.Runs[sc.ID]; rc != nil {
			run = rc
			exports = extras.Exports[rc.ID]
			edits = extras.Edits[rc.ID]
		}
		jobs = append(jobs, s.buildJobCard(jobCardInput{
			id: sc.ID, title: sc.Title, composer: sc.Composer, lyricist: sc.Lyricist, tempo: sc.Tempo,
			createdAt: sc.CreatedAt, pageCount: sc.PageCount,
			run: run, exports: exports, edits: edits, saved: extras.Saved[sc.ID],
		}))
	}
	s.writeJSON(w, r, http.StatusOK, jobs)
}
