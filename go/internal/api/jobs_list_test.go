package api

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

// cardToMap прогоняет карточку через JSON, чтобы проверять её в том виде, в каком её видит клиент.
func cardToMap(t *testing.T, job map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("marshal card: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal card: %v", err)
	}
	return out
}

// TestBuildJobCardNoRun: партитура без запусков и без saved.
func TestBuildJobCardNoRun(t *testing.T) {
	s := &Server{}
	out := cardToMap(t, s.buildJobCard(jobCardInput{
		id: "s1", title: "Song", createdAt: time.Unix(1000, 0), pageCount: 3,
	}))

	if out["status"] != "ready" {
		t.Fatalf("status = %v, want ready", out["status"])
	}
	if out["stage"] != "Выберите страницы" {
		t.Fatalf("stage = %v", out["stage"])
	}
	if out["progress"] != float64(0) {
		t.Fatalf("progress = %v, want 0", out["progress"])
	}
	for _, key := range []string{"pages", "exports", "edits"} {
		arr, ok := out[key].([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("%s = %#v, want empty JSON array (not null)", key, out[key])
		}
	}
	if out["saved"] != nil {
		t.Fatalf("saved = %#v, want null", out["saved"])
	}
	if out["passport"] != nil {
		t.Fatalf("passport = %#v, want null", out["passport"])
	}
	if out["unmetered"] != false {
		t.Fatalf("unmetered = %v, want false", out["unmetered"])
	}
	if out["error"] != "" {
		t.Fatalf("error = %#v, want empty string (jobResponse uses stringPtr(nil))", out["error"])
	}
	if out["id"] != "s1" || out["name"] != "Song" || out["page_count"] != float64(3) || out["created_at"] != float64(1000) {
		t.Fatalf("basic fields wrong: %#v", out)
	}
	if out["layout"] != "original" || out["language"] != "auto" {
		t.Fatalf("layout/language = %v/%v", out["layout"], out["language"])
	}
	if arr, ok := out["warnings"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("warnings = %#v, want []", out["warnings"])
	}
}

// TestBuildJobCardExportsAndUnmetered: kind musicxml/mxl -> "score"; unmetered только done+musicxml.
func TestBuildJobCardExportsAndUnmetered(t *testing.T) {
	s := &Server{}
	exports := []db.RunExport{
		{ID: 1, Kind: "musicxml", Path: "/tmp/out/score.musicxml"},
		{ID: 2, Kind: "mxl", Path: "/tmp/out/score.mxl"},
		{ID: 3, Kind: "svg", Path: "/tmp/out/page.svg"},
	}
	base := jobCardInput{id: "s1", exports: exports}

	base.run = &db.RunCard{ID: 7, Status: "done"}
	out := cardToMap(t, s.buildJobCard(base))
	arr := out["exports"].([]any)
	if len(arr) != 3 {
		t.Fatalf("exports = %#v", arr)
	}
	wantKinds := []string{"score", "score", "svg"}
	wantNames := []string{"score.musicxml", "score.mxl", "page.svg"}
	for i, raw := range arr {
		e := raw.(map[string]any)
		if e["kind"] != wantKinds[i] || e["name"] != wantNames[i] {
			t.Fatalf("exports[%d] = %#v, want kind=%s name=%s", i, e, wantKinds[i], wantNames[i])
		}
	}
	if out["unmetered"] != true {
		t.Fatalf("unmetered = %v, want true for done + musicxml", out["unmetered"])
	}

	// Не done + musicxml -> не unmetered.
	base.run = &db.RunCard{ID: 7, Status: "running"}
	if got := cardToMap(t, s.buildJobCard(base))["unmetered"]; got != false {
		t.Fatalf("unmetered = %v, want false when run is not done", got)
	}

	// done, но только mxl (без musicxml) -> не unmetered.
	base.run = &db.RunCard{ID: 7, Status: "done"}
	base.exports = []db.RunExport{{ID: 2, Kind: "mxl", Path: "/tmp/out/score.mxl"}}
	if got := cardToMap(t, s.buildJobCard(base))["unmetered"]; got != false {
		t.Fatalf("unmetered = %v, want false without musicxml", got)
	}
}

// TestBuildJobCardSavedFinishedAtFromRun: saved.finished_at берётся от run.FinishedAt,
// а не от Saved.RunFinishedAt (который указывает на запуск сохранённого экспорта).
func TestBuildJobCardSavedFinishedAtFromRun(t *testing.T) {
	s := &Server{}
	latest := time.Unix(2000, 0)
	old := time.Unix(1000, 0)
	out := cardToMap(t, s.buildJobCard(jobCardInput{
		id:    "s1",
		run:   &db.RunCard{ID: 8, Status: "done", FinishedAt: &latest},
		saved: &db.SavedResult{ExportID: 1, SavedAt: time.Unix(2100, 0), RunFinishedAt: &old},
	}))
	saved, ok := out["saved"].(map[string]any)
	if !ok {
		t.Fatalf("saved = %#v, want object", out["saved"])
	}
	if saved["finished_at"] != float64(2000) {
		t.Fatalf("saved.finished_at = %v, want %v (run.FinishedAt)", saved["finished_at"], float64(2000))
	}
	if saved["at"] != float64(2100) {
		t.Fatalf("saved.at = %v, want 2100", saved["at"])
	}
	if out["finished_at"] != float64(2000) {
		t.Fatalf("finished_at = %v, want 2000", out["finished_at"])
	}
}

// TestBuildJobCardPassportPriority: passport_confirmed приоритетнее passport.
func TestBuildJobCardPassportPriority(t *testing.T) {
	s := &Server{}
	base := jobCardInput{id: "s1"}

	base.run = &db.RunCard{
		ID: 1, Status: "done",
		Passport:          db.JSONText(`{"title":"raw"}`),
		PassportConfirmed: db.JSONText(`{"title":"confirmed"}`),
	}
	p := cardToMap(t, s.buildJobCard(base))["passport"].(map[string]any)
	if p["title"] != "confirmed" {
		t.Fatalf("passport = %#v, want confirmed", p)
	}

	base.run = &db.RunCard{ID: 1, Status: "done", Passport: db.JSONText(`{"title":"raw"}`)}
	p = cardToMap(t, s.buildJobCard(base))["passport"].(map[string]any)
	if p["title"] != "raw" {
		t.Fatalf("passport = %#v, want raw fallback", p)
	}

	base.run = &db.RunCard{ID: 1, Status: "done"}
	if got := cardToMap(t, s.buildJobCard(base))["passport"]; got != nil {
		t.Fatalf("passport = %#v, want null", got)
	}
}

// TestBuildJobCardRunFieldsAndStage: pages, edits, stage/status mapping, canceled -> interrupted.
func TestBuildJobCardRunFieldsAndStage(t *testing.T) {
	s := &Server{}
	finished := time.Unix(3000, 0)
	created := time.Unix(2900, 0)
	runErr := "boom"
	out := cardToMap(t, s.buildJobCard(jobCardInput{
		id: "s1",
		run: &db.RunCard{
			ID: 5, Status: "canceled", Progress: 40, Error: &runErr,
			Pages: db.IntArray{1, 3}, Engine: "go",
		},
		edits: []db.EditBrief{{ID: "e1", Number: 2, FinishedAt: &finished, CreatedAt: created}},
	}))

	if out["status"] != "interrupted" {
		t.Fatalf("status = %v, want interrupted", out["status"])
	}
	if out["stage"] != "" {
		t.Fatalf("stage = %v, want empty for canceled", out["stage"])
	}
	if out["progress"] != float64(40) {
		t.Fatalf("progress = %v, want 40", out["progress"])
	}
	if out["error"] != "boom" {
		t.Fatalf("error = %v", out["error"])
	}
	if !reflect.DeepEqual(out["pages"], []any{float64(1), float64(3)}) {
		t.Fatalf("pages = %#v", out["pages"])
	}
	edits := out["edits"].([]any)
	if len(edits) != 1 {
		t.Fatalf("edits = %#v", edits)
	}
	e := edits[0].(map[string]any)
	if e["id"] != "e1" || e["number"] != float64(2) || e["origin_finished_at"] != float64(3000) {
		t.Fatalf("edit = %#v", e)
	}
	if _, ok := e["created_at"].(string); !ok {
		t.Fatalf("created_at missing: %#v", e)
	}

	// confirm -> stage «Паспорт», done -> «Готово».
	for status, stage := range map[string]string{
		"queued": "В очереди", "running": "Распознавание", "confirm": "Паспорт",
		"done": "Готово", "error": "Ошибка",
	} {
		out = cardToMap(t, s.buildJobCard(jobCardInput{id: "s1", run: &db.RunCard{ID: 5, Status: status}}))
		if out["stage"] != stage {
			t.Fatalf("status %s: stage = %v, want %s", status, out["stage"], stage)
		}
	}
}

// TestListJobsMatchesIndividualCards фиксирует контракт: каждый элемент GET /api/jobs
// по reflect.DeepEqual совпадает с ответом GET /api/jobs/{id}.
//
// Сценарии:
//
//	A — партитура с done-запуском (finished_at), экспортами musicxml+mxl, одной правкой,
//	    saved_result и паспортом (composer/lyricist/tempo);
//	B — партитура без запусков;
//	C — партитура с двумя запусками: saved указывает на экспорт СТАРОГО запуска;
//	    saved.finished_at должен браться от последнего запуска, а не от сохранённого экспорта;
//	Г — партитура другого аккаунта в списке отсутствует.
func TestListJobsMatchesIndividualCards(t *testing.T) {
	f := newFlow(t)
	ownerID := scalar[int64](t, f.testStack, `SELECT account_id AS v FROM score WHERE id = #{id}`, db.P("id", f.job.ID))

	// (а) Партитура A: запуск done, экспорты musicxml + mxl, правка, saved_result, паспорт.
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	runA := f.runID(t)
	f.setRun(t, runA, "done")
	f.exec(t, `UPDATE run SET finished_at = now() - interval '5 minutes' WHERE id = #{id}`, db.P("id", runA))
	f.exec(t, `UPDATE score SET composer='Чесноков', lyricist='Лермонтов', tempo='Andante' WHERE id = #{id}`, db.P("id", f.job.ID))
	f.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'musicxml', #{path}, decode('00', 'hex'))`,
		db.P("run", runA), db.P("path", filepath.Join(f.storage, "a.musicxml")))
	f.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'mxl', #{path}, decode('00', 'hex'))`,
		db.P("run", runA), db.P("path", filepath.Join(f.storage, "a.mxl")))
	exportA := scalar[int64](t, f.testStack, `SELECT id AS v FROM export WHERE run_id = #{run} AND kind = 'musicxml'`, db.P("run", runA))
	f.exec(t, `INSERT INTO saved_result (score_id, export_id, saved_at, finished_at) VALUES (#{score}, #{export}, now(), now())`,
		db.P("score", f.job.ID), db.P("export", exportA))
	f.exec(t, `INSERT INTO edit (id, run_id, source, source_sha256, sha256, path, change, note_id, pitch, number, finished_at)
		VALUES ('edit-a', #{run}, 'export:0', decode('0a', 'hex'), decode('0b', 'hex'), '/tmp/a.musicxml', 'c', 'n', 'p', 1, now())`,
		db.P("run", runA))

	// (б) Партитура B: без запусков.
	secondID := dbtest.Score(t, f.database, ownerID, "second", filepath.Join(f.storage, "second.pdf"))

	// (в) Партитура C: два запуска, saved указывает на экспорт старого запуска.
	thirdID := dbtest.Score(t, f.database, ownerID, "third", filepath.Join(f.storage, "third.pdf"))
	oldRun := scalar[int64](t, f.testStack, `INSERT INTO run (score_id, status, pages, engine_version, engine, queued_at, finished_at)
		VALUES (#{score}, 'done', ARRAY[1,2]::int4[], 'v1', 'go', now() - interval '2 hours', now() - interval '90 minutes')
		RETURNING id AS v`, db.P("score", thirdID))
	scalar[int64](t, f.testStack, `INSERT INTO run (score_id, status, pages, engine_version, engine, queued_at, finished_at)
		VALUES (#{score}, 'done', ARRAY[1,2,3]::int4[], 'v1', 'go', now() - interval '1 hour', now() - interval '30 minutes')
		RETURNING id AS v`, db.P("score", thirdID))
	f.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'musicxml', #{path}, decode('00', 'hex'))`,
		db.P("run", oldRun), db.P("path", filepath.Join(f.storage, "c-old.musicxml")))
	oldExport := scalar[int64](t, f.testStack, `SELECT id AS v FROM export WHERE run_id = #{run}`, db.P("run", oldRun))
	f.exec(t, `INSERT INTO saved_result (score_id, export_id, saved_at, finished_at) VALUES (#{score}, #{export}, now(), now() - interval '80 minutes')`,
		db.P("score", thirdID), db.P("export", oldExport))

	// (г) Чужая партитура другого аккаунта.
	otherAccountID := scalar[int64](t, f.testStack, `SELECT id AS v FROM account WHERE dieza_uid = 2`)
	foreignID := dbtest.Score(t, f.database, otherAccountID, "foreign", filepath.Join(f.storage, "foreign.pdf"))

	var list []map[string]any
	f.h.request(t, "GET", "/api/jobs", f.owner, "", nil).want(t, 200).decode(t, &list)

	seen := make(map[string]map[string]any, len(list))
	for _, item := range list {
		id, _ := item["id"].(string)
		seen[id] = item
	}
	for _, id := range []string{f.job.ID, secondID, thirdID} {
		if seen[id] == nil {
			t.Fatalf("score %s missing from /api/jobs list", id)
		}
	}
	if _, ok := seen[foreignID]; ok {
		t.Fatalf("foreign score %s present in /api/jobs list", foreignID)
	}
	if len(list) != 3 {
		t.Fatalf("jobs count = %d, want 3", len(list))
	}

	// (в) saved.finished_at в карточке C берётся от последнего запуска, как в jobResponse.
	cSaved, _ := seen[thirdID]["saved"].(map[string]any)
	if cSaved == nil {
		t.Fatalf("score C: saved result missing in list card: %+v", seen[thirdID])
	}
	if cSaved["finished_at"] == nil || cSaved["finished_at"] == float64(0) {
		t.Fatalf("score C: saved.finished_at is empty: %+v", cSaved)
	}
	if !reflect.DeepEqual(cSaved["finished_at"], seen[thirdID]["finished_at"]) {
		t.Fatalf("score C: saved.finished_at = %v, want latest run finished_at %v", cSaved["finished_at"], seen[thirdID]["finished_at"])
	}

	// (д) Каждый элемент списка равен одиночной карточке.
	for _, fromList := range list {
		id, _ := fromList["id"].(string)
		var single map[string]any
		f.h.request(t, "GET", "/api/jobs/"+id, f.owner, "", nil).want(t, 200).decode(t, &single)
		if !reflect.DeepEqual(fromList, single) {
			t.Fatalf("job %s differs:\nlist=%#v\nsingle=%#v", id, fromList, single)
		}
	}
}
