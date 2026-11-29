package api

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dieza-omr/internal/db"
)

// flowStack — владелец с правом на распознавание, чужой аккаунт и загруженная партитура.
type flowStack struct {
	testStack
	h            testHTTP
	owner, other *http.Cookie
	job          jobCard
	path         string
}

func newFlow(t *testing.T) flowStack {
	t.Helper()
	s := newTestStack(t)
	f := flowStack{testStack: s, h: s.serve(t)}
	ownerAcc := s.account(t, 1)
	s.grant(t, ownerAcc)
	f.owner = s.cookie(ownerAcc)
	f.other = s.cookie(s.account(t, 2))
	f.job = f.h.uploadPDF(t, f.owner)
	f.path = "/api/jobs/" + f.job.ID
	return f
}

func (f flowStack) runID(t *testing.T) int64 {
	t.Helper()
	return scalar[int64](t, f.testStack, `SELECT id AS v FROM run WHERE score_id = #{id} ORDER BY id DESC LIMIT 1`, db.P("id", f.job.ID))
}

func (f flowStack) setRun(t *testing.T, runID int64, status string) {
	t.Helper()
	f.exec(t, `UPDATE run SET status = #{s} WHERE id = #{id}`, db.P("s", status), db.P("id", runID))
}

func (f flowStack) card(t *testing.T, c *http.Cookie) map[string]any {
	t.Helper()
	var card map[string]any
	f.h.request(t, "GET", f.path, c, "", nil).want(t, 200).decode(t, &card)
	return card
}

func TestRunLifecycleCancelResumeConfirm(t *testing.T) {
	f := newFlow(t)
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	if st := f.card(t, f.owner)["status"]; st != "queued" {
		t.Fatalf("status after start = %v", st)
	}

	// Чужой аккаунт не может ни остановить, ни возобновить, ни подтвердить чужой запуск.
	runID := f.runID(t)
	runPath := func(action string) string { return "/api/jobs/" + f.job.ID + "/" + action }
	f.h.request(t, "POST", "/api/jobs/"+itoa(runID)+"/cancel", f.other, "application/json", nil).want(t, 404)
	if st := f.card(t, f.owner)["status"]; st != "queued" {
		t.Fatalf("foreign cancel changed the run: %v", st)
	}

	// Остановка по id партитуры.
	f.h.request(t, "POST", runPath("cancel"), f.owner, "application/json", nil).want(t, 200)
	if st := f.card(t, f.owner)["status"]; st != "interrupted" {
		t.Fatalf("status after cancel = %v", st)
	}
	// Повторная остановка: нечего останавливать — просто карточка.
	f.h.request(t, "POST", runPath("cancel"), f.owner, "application/json", nil).want(t, 200)

	// Регрессия: возобновление раньше не проверяло владельца партитуры.
	f.h.request(t, "POST", runPath("resume"), f.other, "application/json", nil).want(t, 404)
	if st := f.card(t, f.owner)["status"]; st != "interrupted" {
		t.Fatalf("a stranger resumed the owner's run: %v", st)
	}
	f.h.request(t, "POST", "/api/jobs/"+itoa(runID)+"/resume", f.other, "application/json", nil).want(t, 404)
	f.h.request(t, "POST", runPath("resume"), f.owner, "application/json", nil).want(t, 200)
	if st := f.card(t, f.owner)["status"]; st != "queued" {
		t.Fatalf("status after resume = %v", st)
	}
	f.h.request(t, "POST", runPath("resume"), f.owner, "application/json", nil).want(t, 404) // прерванных больше нет

	// Подтверждение паспорта возможно только в статусе confirm.
	f.h.request(t, "POST", runPath("confirm"), f.owner, "application/json", strings.NewReader(`{}`)).want(t, 409)
	f.setRun(t, runID, "confirm")
	f.h.request(t, "POST", runPath("confirm"), f.other, "application/json", strings.NewReader(`{}`)).want(t, 409)
	f.h.request(t, "POST", "/api/jobs/"+itoa(runID)+"/confirm", f.other, "application/json", strings.NewReader(`{}`)).want(t, 404)
	f.h.request(t, "POST", runPath("confirm"), f.owner, "application/json", strings.NewReader(`{bad json`)).want(t, 400)
	body := `{"title":"It's a \"test\"","meter":"3/4","fifths":-2}`
	f.h.request(t, "POST", runPath("confirm"), f.owner, "application/json", strings.NewReader(body)).want(t, 200)
	card := f.card(t, f.owner)
	if card["status"] != "queued" {
		t.Fatalf("status after confirm = %v", card["status"])
	}
	passport, _ := card["passport"].(map[string]any)
	if passport["title"] != `It's a "test"` || passport["meter"] != "3/4" {
		t.Fatalf("confirmed passport not in card: %+v", card["passport"])
	}
	f.h.request(t, "POST", runPath("confirm"), f.owner, "application/json", strings.NewReader(body)).want(t, 409) // двойное подтверждение
}

func itoa(n int64) string { return strings.TrimSpace(strings.Join([]string{formatInt(n)}, "")) }

func formatInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func TestSavedResultFlow(t *testing.T) {
	f := newFlow(t)
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	runID := f.runID(t)
	f.setRun(t, runID, "done")
	f.exec(t, `UPDATE run SET finished_at = now() WHERE id = #{id}`, db.P("id", runID))

	// До сохранения.
	var saved struct{ Saved any }
	f.h.request(t, "GET", f.path+"/saved", f.owner, "", nil).want(t, 200).decode(t, &saved)
	if saved.Saved != false {
		t.Fatalf("nothing saved yet: %+v", saved)
	}
	f.h.request(t, "POST", f.path+"/save", f.owner, "application/json", nil).want(t, 404) // нет файлов результата

	file := filepath.Join(f.storage, "result.musicxml")
	if err := os.WriteFile(file, []byte("<score-partwise/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'musicxml', #{path}, decode('00', 'hex'))`, db.P("run", runID), db.P("path", file))

	f.h.request(t, "POST", f.path+"/save", f.other, "application/json", nil).want(t, 404)
	f.h.request(t, "POST", f.path+"/save", f.owner, "application/json", nil).want(t, 200)
	if f.card(t, f.owner)["saved"] == nil {
		t.Fatal("saved result must be in the job card")
	}
	f.h.request(t, "POST", f.path+"/save", f.owner, "application/json", nil).want(t, 200) // повторное сохранение — обновление

	var detail struct {
		Saved struct {
			At         float64
			FinishedAt float64 `json:"finished_at"`
		}
	}
	f.h.request(t, "GET", f.path+"/saved", f.owner, "", nil).want(t, 200).decode(t, &detail)
	if detail.Saved.At == 0 || detail.Saved.FinishedAt == 0 {
		t.Fatalf("saved timestamps (finished_at comes from the run that owns the export): %+v", detail.Saved)
	}
	f.h.request(t, "GET", f.path+"/saved", f.other, "", nil).want(t, 200).decode(t, &saved)
	if saved.Saved != false {
		t.Fatalf("a stranger must not see the saved result: %+v", saved)
	}

	dl := f.h.request(t, "GET", f.path+"/saved/download/musicxml", f.owner, "", nil).want(t, 200)
	if string(dl.body) != "<score-partwise/>" {
		t.Fatalf("saved download = %q", dl.body)
	}
	f.h.request(t, "GET", f.path+"/saved/download/musicxml", f.other, "", nil).want(t, 404)

	f.h.request(t, "DELETE", f.path+"/saved", f.other, "", nil).want(t, 404) // чужому карточка недоступна, и ничего не удаляется
	if f.card(t, f.owner)["saved"] == nil {
		t.Fatal("a stranger deleted the owner's saved result")
	}
	f.h.request(t, "DELETE", f.path+"/saved", f.owner, "", nil).want(t, 200)
	if f.card(t, f.owner)["saved"] != nil {
		t.Fatal("saved result must be gone")
	}
	f.h.request(t, "GET", f.path+"/saved/download/musicxml", f.owner, "", nil).want(t, 404)
}

func TestDeleteScoreAndResult(t *testing.T) {
	f := newFlow(t)
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	runID := f.runID(t)

	f.h.request(t, "DELETE", f.path+"/result", f.other, "", nil).want(t, 404)
	if st := f.card(t, f.owner)["status"]; st != "queued" {
		t.Fatalf("a stranger cancelled the run via DELETE result: %v", st)
	}
	f.h.request(t, "DELETE", f.path+"/result", f.owner, "", nil).want(t, 200)
	if st := f.card(t, f.owner)["status"]; st != "interrupted" {
		t.Fatalf("status after result deletion = %v", st)
	}
	_ = runID

	f.h.request(t, "DELETE", f.path, f.other, "", nil).want(t, 404)
	f.h.request(t, "DELETE", f.path, f.owner, "", nil).want(t, 200)
	f.h.request(t, "GET", f.path, f.owner, "", nil).want(t, 404)
	f.h.request(t, "DELETE", f.path, f.owner, "", nil).want(t, 404)
	var list []jobCard
	f.h.request(t, "GET", "/api/jobs", f.owner, "", nil).want(t, 200).decode(t, &list)
	if len(list) != 0 {
		t.Fatalf("deleted score still listed: %+v", list)
	}
}

func TestMalformedIDsAre404NotServerErrors(t *testing.T) {
	f := newFlow(t)
	for _, tc := range []struct {
		method, path string
	}{
		{"GET", "/api/jobs/not-a-uuid"},
		{"GET", "/api/jobs/not-a-uuid/preview/1"},
		{"GET", "/api/jobs/not-a-uuid/review/export:0/1.svg"},
		{"GET", "/api/jobs/not-a-uuid/download/0"},
		{"GET", "/api/jobs/not-a-uuid/files/1"},
		{"GET", "/api/jobs/not-a-uuid/nometer/musicxml"},
		{"GET", "/api/jobs/not-a-uuid/saved/download/musicxml"},
		{"GET", "/api/jobs/not-a-uuid/score?source=export:0"},
		{"DELETE", "/api/jobs/not-a-uuid"},
		{"POST", "/api/jobs/not-a-uuid/save"},
		{"POST", "/api/jobs/not-a-uuid/start"},
	} {
		got := f.h.request(t, tc.method, tc.path, f.owner, "application/json", strings.NewReader(`{}`))
		if got.status != 404 {
			t.Errorf("%s %s: HTTP %d, want 404: %.200s", tc.method, tc.path, got.status, got.body)
		}
	}
	// Списки по несуществующей партитуре пусты, а не падают.
	var edits []any
	f.h.request(t, "GET", "/api/jobs/not-a-uuid/edits", f.owner, "", nil).want(t, 200).decode(t, &edits)
	if len(edits) != 0 {
		t.Fatalf("edits of an unknown score: %v", edits)
	}
}

func TestListEditsRequiresOwnership(t *testing.T) {
	f := newFlow(t)
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	runID := f.runID(t)
	f.exec(t, `INSERT INTO edit (id, run_id, source, source_sha256, sha256, path, change, note_id, pitch, number)
		VALUES ('e1', #{run}, 'export:0', decode('0a', 'hex'), decode('0b', 'hex'), '/p', 'c', 'n', 'p', 1)`, db.P("run", runID))
	var edits []struct {
		ID, Source   string
		SourceSHA256 string `json:"source_sha256"`
		SHA256       string `json:"sha256"`
		Number       int
	}
	f.h.request(t, "GET", f.path+"/edits", f.owner, "", nil).want(t, 200).decode(t, &edits)
	if len(edits) != 1 || edits[0].ID != "e1" || edits[0].SourceSHA256 != "0a" || edits[0].SHA256 != "0b" || edits[0].Number != 1 {
		t.Fatalf("owner's edits: %+v", edits)
	}
	f.h.request(t, "GET", f.path+"/edits", f.other, "", nil).want(t, 200).decode(t, &edits)
	if len(edits) != 0 {
		t.Fatalf("a stranger sees the owner's edits: %+v", edits)
	}
	card := f.card(t, f.owner)
	cardEdits, _ := card["edits"].([]any)
	if len(cardEdits) != 1 {
		t.Fatalf("job card edits: %+v", card["edits"])
	}
}

func TestHealth(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	h.request(t, "GET", "/health", nil, "", nil).want(t, 200)
}

func TestAdminAccessPage(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	admin := s.account(t, 100)
	if err := s.database.SetAdmin(context.Background(), admin.ID, true); err != nil {
		t.Fatal(err)
	}
	adminCookie := s.cookie(admin)
	userCookie := s.cookie(s.account(t, 101))
	target, err := s.database.CreateAccount(context.Background(), 555, "Анна <b>X</b>")
	if err != nil {
		t.Fatal(err)
	}

	h.request(t, "GET", "/admin/access", userCookie, "", nil).want(t, 403)
	h.request(t, "POST", "/admin/access/promo", userCookie, "application/x-www-form-urlencoded", strings.NewReader("code=X&days=1")).want(t, 403)

	page := string(h.request(t, "GET", "/admin/access", adminCookie, "", nil).want(t, 200).body)
	if !strings.Contains(page, "Бесплатный доступ") {
		t.Fatalf("admin page not rendered: %.300s", page)
	}

	// Сообщение и запрос из адресной строки не должны попадать в HTML как разметка.
	evil := `<script>alert(1)</script>`
	page = string(h.request(t, "GET", "/admin/access?msg="+url.QueryEscape(evil)+"&q="+url.QueryEscape(`"><img src=x>`), adminCookie, "", nil).want(t, 200).body)
	if strings.Contains(page, evil) || strings.Contains(page, `"><img`) {
		t.Fatalf("admin page reflects unescaped input: %s", page)
	}
	if !strings.Contains(page, "&lt;script&gt;") {
		t.Fatalf("escaped message missing: %s", page)
	}

	// Поиск находит аккаунт, имя экранируется.
	page = string(h.request(t, "GET", "/admin/access?q=Анна", adminCookie, "", nil).want(t, 200).body)
	if !strings.Contains(page, "UID:555") || strings.Contains(page, "<b>X</b>") || !strings.Contains(page, "&lt;b&gt;X&lt;/b&gt;") {
		t.Fatalf("search result: %s", page)
	}
	page = string(h.request(t, "GET", "/admin/access?q=zzzнетникого", adminCookie, "", nil).want(t, 200).body)
	if !strings.Contains(page, "Никого не найдено") {
		t.Fatalf("empty search result: %s", page)
	}

	// Выдача и снятие доступа.
	form := func(path, body string) {
		t.Helper()
		resp := h.request(t, "POST", path, adminCookie, "application/x-www-form-urlencoded", strings.NewReader(body))
		if resp.status != 200 { // клиент идёт по редиректу на /admin/access
			t.Fatalf("POST %s: HTTP %d: %.300s", path, resp.status, resp.body)
		}
	}
	form("/admin/access/grant", "uid="+itoa(target.ID)+"&days=30&note=test")
	if ok, _ := s.database.Entitled(context.Background(), target.ID); !ok {
		t.Fatal("grant must open access")
	}
	form("/admin/access/grant", "uid="+itoa(target.ID)+"&days=0")
	if ok, _ := s.database.Entitled(context.Background(), target.ID); ok {
		t.Fatal("days=0 must revoke access")
	}

	// Промокоды: создание и отключение.
	form("/admin/access/promo", "code=NEWCODE&days=7&max_uses=3&note=x")
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM promo_code WHERE code = 'NEWCODE' AND active`); n != 1 {
		t.Fatalf("promo not created: %d", n)
	}
	form("/admin/access/promo-toggle", "code=NEWCODE&active=1")
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM promo_code WHERE code = 'NEWCODE' AND active`); n != 1 {
		t.Fatalf("toggle with active=1 must keep the code active: %d", n)
	}
	form("/admin/access/promo-toggle", "code=NEWCODE&active=false")
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM promo_code WHERE code = 'NEWCODE' AND active`); n != 0 {
		t.Fatalf("active=false must disable the code, active count %d", n)
	}
	form("/admin/access/promo-toggle", "code=NEWCODE&active=true")
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM promo_code WHERE code = 'NEWCODE' AND active`); n != 1 {
		t.Fatalf("active=true must re-enable the code, active count %d", n)
	}
	form("/admin/access/promo-toggle", "code=NEWCODE&active=0")
	if n := scalar[int](t, s, `SELECT count(*) AS v FROM promo_code WHERE code = 'NEWCODE' AND active`); n != 0 {
		t.Fatalf("code must be disabled: %d", n)
	}
	// Дубликат кода не роняет страницу.
	form("/admin/access/promo", "code=NEWCODE&days=7&max_uses=3")
}
