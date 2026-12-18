package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestScoreCardAndOwnership(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	owner := dbtest.Account(t, d, 9701)
	other := dbtest.Account(t, d, 9702)
	id := dbtest.Score(t, d, owner.ID, "Sonata", "/s/sonata.pdf")
	if err := d.SetScoreHeader(ctx, id, "Mozart", "", "Allegro"); err != nil {
		t.Fatal(err)
	}

	card, err := d.GetScoreCard(ctx, owner.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Sonata" || card.SourcePath != "/s/sonata.pdf" || card.PageCount != 1 || card.CreatedAt.IsZero() ||
		card.Composer == nil || *card.Composer != "Mozart" || card.Lyricist != nil || card.Tempo == nil || *card.Tempo != "Allegro" {
		t.Fatalf("unexpected card: %+v", card)
	}
	if p, err := d.GetScoreSourcePath(ctx, owner.ID, id); err != nil || p != "/s/sonata.pdf" {
		t.Fatalf("source path: %q, %v", p, err)
	}
	if n, err := d.GetScorePageCount(ctx, owner.ID, id); err != nil || n != 1 {
		t.Fatalf("page count: %d, %v", n, err)
	}

	for name, call := range map[string]func() error{
		"card":   func() error { _, err := d.GetScoreCard(ctx, other.ID, id); return err },
		"source": func() error { _, err := d.GetScoreSourcePath(ctx, other.ID, id); return err },
		"pages":  func() error { _, err := d.GetScorePageCount(ctx, other.ID, id); return err },
		"bad id": func() error { _, err := d.GetScoreCard(ctx, owner.ID, "not-a-uuid"); return err },
	} {
		if err := call(); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("%s: want ErrNotFound, got %v", name, err)
		}
	}

	if err := d.DeleteScore(ctx, other.ID, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign delete: want ErrNotFound, got %v", err)
	}
	if err := d.DeleteScore(ctx, owner.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteScore(ctx, owner.ID, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("second delete: want ErrNotFound, got %v", err)
	}
	if _, err := d.GetScoreCard(ctx, owner.ID, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleted score must be hidden, got %v", err)
	}
}

func TestLatestRun(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9711)
	other := dbtest.Account(t, d, 9712)
	id := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")

	if _, err := d.LatestRun(ctx, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no runs: want ErrNotFound, got %v", err)
	}
	if _, err := d.LatestRunID(ctx, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no runs: want ErrNotFound, got %v", err)
	}

	first, _ := d.EnqueueRun(ctx, id, []int{1}, "v1", "go", nil)
	time.Sleep(5 * time.Millisecond)
	tm := "6/8"
	second, err := d.EnqueueRun(ctx, id, []int{1, 2}, "v2", "seq", &db.Overrides{Time: &tm})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE run SET passport = #{p}::jsonb, progress = 40 WHERE id = #{id}`,
		db.P("p", `{"time":"4/4"}`), db.P("id", second.ID)); err != nil {
		t.Fatal(err)
	}

	got, err := d.LatestRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != second.ID || got.ID == first.ID || got.EngineVersion != "v2" || got.Engine != "seq" || got.Status != "queued" || got.Progress != 40 {
		t.Fatalf("latest run = %+v", got)
	}
	if len(got.Pages) != 2 || got.Passport.Empty() || got.PassportConfirmed.Empty() || got.StartedAt != nil || got.FinishedAt != nil || got.QueuedAt.IsZero() {
		t.Fatalf("run fields: %+v", got)
	}
	var conf db.Overrides
	if err := got.PassportConfirmed.Unmarshal(&conf); err != nil || conf.Time == nil || *conf.Time != "6/8" {
		t.Fatalf("confirmed passport: %+v, %v", conf, err)
	}
	if rid, err := d.LatestRunID(ctx, id); err != nil || rid != second.ID {
		t.Fatalf("latest id: %d, %v", rid, err)
	}
	if rid, err := d.LatestRunIDForAccount(ctx, acc.ID, id); err != nil || rid != second.ID {
		t.Fatalf("latest id for owner: %d, %v", rid, err)
	}
	if _, err := d.LatestRunIDForAccount(ctx, other.ID, id); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account: want ErrNotFound, got %v", err)
	}
}

func TestCancelActiveRuns(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9721)
	other := dbtest.Account(t, d, 9722)
	id := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	active, _ := d.EnqueueRun(ctx, id, []int{1}, "v", "go", nil)
	done, _ := d.EnqueueRun(ctx, id, []int{1}, "v", "go", nil)
	if err := d.CompleteRun(ctx, done.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	status := func(runID int64) (string, *string) {
		type st struct {
			Status string  `column:"status"`
			Error  *string `column:"error"`
		}
		rows, err := db.Query[st](ctx, d, `SELECT status, error FROM run WHERE id = #{id}`, db.P("id", runID))
		if err != nil || len(rows) != 1 {
			t.Fatal(err, rows)
		}
		return rows[0].Status, rows[0].Error
	}

	if err := d.CancelActiveRuns(ctx, other.ID, id, "hijack"); err != nil {
		t.Fatal(err)
	}
	if s, _ := status(active.ID); s != "queued" {
		t.Fatalf("foreign account cancelled the run: %s", s)
	}

	if err := d.CancelActiveRuns(ctx, acc.ID, id, "Заменено"); err != nil {
		t.Fatal(err)
	}
	if s, e := status(active.ID); s != "canceled" || e == nil || *e != "Заменено" {
		t.Fatalf("active run: %s %v", s, e)
	}
	if s, _ := status(done.ID); s != "done" {
		t.Fatalf("finished run must stay done, got %s", s)
	}
	if err := d.CancelActiveRuns(ctx, acc.ID, "not-a-uuid", "x"); err != nil {
		t.Fatalf("malformed id must be a no-op, got %v", err)
	}
}

func TestExportsAndEdits(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9731)
	other := dbtest.Account(t, d, 9732)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	var exportIDs []int64
	for _, e := range []struct{ kind, path string }{{"musicxml", "/e/a.musicxml"}, {"mxl", "/e/a.mxl"}} {
		id, err := db.Scalar[int64](ctx, d,
			`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode('00','hex')) RETURNING id AS v`,
			db.P("run", run.ID), db.P("kind", e.kind), db.P("path", e.path))
		if err != nil {
			t.Fatal(err)
		}
		exportIDs = append(exportIDs, id)
	}
	exports, err := d.ListRunExports(ctx, run.ID)
	if err != nil || len(exports) != 2 || exports[0].ID != exportIDs[0] || exports[0].Kind != "musicxml" || exports[1].Path != "/e/a.mxl" {
		t.Fatalf("exports: %+v, %v", exports, err)
	}
	if none, err := d.ListRunExports(ctx, 987654); err != nil || len(none) != 0 {
		t.Fatalf("unknown run: %+v, %v", none, err)
	}
	if p, err := d.RunExportPathByIndex(ctx, run.ID, 1); err != nil || p != "/e/a.mxl" {
		t.Fatalf("export #1: %q, %v", p, err)
	}
	for _, idx := range []int{2, -1} {
		if _, err := d.RunExportPathByIndex(ctx, run.ID, idx); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("export #%d: want ErrNotFound, got %v", idx, err)
		}
	}
	if p, err := d.AccountExportPath(ctx, acc.ID, exportIDs[1]); err != nil || p != "/e/a.mxl" {
		t.Fatalf("account export path: %q, %v", p, err)
	}
	if _, err := d.AccountExportPath(ctx, other.ID, exportIDs[1]); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign export: want ErrNotFound, got %v", err)
	}

	// Правки: id текстовый, путь может быть NULL.
	insertEdit := func(id string, number int, path *string) {
		if _, err := d.Exec(ctx, `
			INSERT INTO edit (id, run_id, source, source_sha256, sha256, path, change, note_id, pitch, number)
			VALUES (#{id}, #{run}, 'src', decode('0a0b','hex'), decode('0c0d','hex'), #{path}, 'chg', 'n1', 'C4', #{n})`,
			db.P("id", id), db.P("run", run.ID), db.P("path", path), db.P("n", number)); err != nil {
			t.Fatal(err)
		}
	}
	p := "/ed/e2.musicxml"
	insertEdit("edit-2", 2, &p)
	insertEdit("edit-1", 1, nil)

	brief, err := d.ListRunEditsBrief(ctx, run.ID)
	if err != nil || len(brief) != 2 || brief[0].ID != "edit-1" || brief[1].Number != 2 || brief[0].CreatedAt.IsZero() || brief[0].FinishedAt != nil {
		t.Fatalf("brief edits: %+v, %v", brief, err)
	}
	full, err := d.ListRunEdits(ctx, run.ID)
	if err != nil || len(full) != 2 || full[0].Source != "src" || full[0].Change != "chg" ||
		len(full[0].SourceSHA256) != 2 || full[0].SourceSHA256[0] != 0x0a || full[0].SHA256[1] != 0x0d {
		t.Fatalf("full edits: %+v, %v", full, err)
	}

	if got, err := d.RunEditPath(ctx, run.ID, "edit-2"); err != nil || got != p {
		t.Fatalf("edit path: %q, %v", got, err)
	}
	for name, call := range map[string]func() error{
		"NULL path":     func() error { _, err := d.RunEditPath(ctx, run.ID, "edit-1"); return err },
		"unknown edit":  func() error { _, err := d.RunEditPath(ctx, run.ID, "nope"); return err },
		"other run":     func() error { _, err := d.RunEditPath(ctx, run.ID+1, "edit-2"); return err },
		"foreign owner": func() error { _, err := d.ScoreEditPath(ctx, other.ID, scoreID, "edit-2"); return err },
		"wrong score id": func() error {
			_, err := d.ScoreEditPath(ctx, acc.ID, "00000000-0000-0000-0000-000000000000", "edit-2")
			return err
		},
		"garbage score":  func() error { _, err := d.ScoreEditPath(ctx, acc.ID, "garbage", "edit-2"); return err },
		"NULL via score": func() error { _, err := d.ScoreEditPath(ctx, acc.ID, scoreID, "edit-1"); return err },
	} {
		if err := call(); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("%s: want ErrNotFound, got %v", name, err)
		}
	}
	if got, err := d.ScoreEditPath(ctx, acc.ID, scoreID, "edit-2"); err != nil || got != p {
		t.Fatalf("score edit path: %q, %v", got, err)
	}
}

func TestSavedResult(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9741)
	other := dbtest.Account(t, d, 9742)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")

	if _, err := d.GetSavedResult(ctx, acc.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("nothing saved: want ErrNotFound, got %v", err)
	}
	if err := d.SaveLatestResult(ctx, acc.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no exports yet: want ErrNotFound, got %v", err)
	}

	run1, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	run2, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	export := func(runID int64, path string) int64 {
		id, err := db.Scalar[int64](ctx, d,
			`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'musicxml', #{path}, decode('00','hex')) RETURNING id AS v`,
			db.P("run", runID), db.P("path", path))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	export(run1.ID, "/e/one.xml")
	if err := d.CompleteRun(ctx, run2.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	newest := export(run2.ID, "/e/two.xml")

	if err := d.SaveLatestResult(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account: want ErrNotFound, got %v", err)
	}
	if err := d.SaveLatestResult(ctx, acc.ID, scoreID); err != nil {
		t.Fatal(err)
	}
	sr, err := d.GetSavedResult(ctx, acc.ID, scoreID)
	if err != nil || sr.ExportID != newest || sr.SavedAt.IsZero() || sr.RunFinishedAt == nil {
		t.Fatalf("saved result: %+v, %v (want newest export %d with its run's finish time)", sr, err, newest)
	}
	if p, err := d.SavedExportPath(ctx, acc.ID, scoreID); err != nil || p != "/e/two.xml" {
		t.Fatalf("saved path: %q, %v", p, err)
	}
	if _, err := d.GetSavedResult(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign read: want ErrNotFound, got %v", err)
	}
	if _, err := d.SavedExportPath(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign path: want ErrNotFound, got %v", err)
	}

	// Повторное сохранение — обновление, а не дубликат или ошибка.
	newer := export(run2.ID, "/e/three.xml")
	if err := d.SaveLatestResult(ctx, acc.ID, scoreID); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	if sr, _ := d.GetSavedResult(ctx, acc.ID, scoreID); sr.ExportID != newer {
		t.Fatalf("re-save must move to export %d, got %d", newer, sr.ExportID)
	}
	if n, _ := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM saved_result`); n != 1 {
		t.Fatalf("saved_result rows = %d, want 1", n)
	}

	if err := d.DeleteSavedResult(ctx, other.ID, scoreID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetSavedResult(ctx, acc.ID, scoreID); err != nil {
		t.Fatalf("foreign delete removed the owner's saved result: %v", err)
	}
	if err := d.DeleteSavedResult(ctx, acc.ID, scoreID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetSavedResult(ctx, acc.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("after delete: want ErrNotFound, got %v", err)
	}
	if err := d.DeleteSavedResult(ctx, acc.ID, scoreID); err != nil {
		t.Fatalf("deleting nothing must not fail: %v", err)
	}
}

func testTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func insertRun(t *testing.T, d *db.DB, scoreID, status string) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := d.EnqueueRun(ctx, scoreID, []int{1}, "v1", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE run SET status = #{status} WHERE id = #{id}`,
		db.P("status", status), db.P("id", run.ID)); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func insertExport(t *testing.T, d *db.DB, runID int64, kind, path string) int64 {
	t.Helper()
	id, err := db.Scalar[int64](context.Background(), d,
		`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode('00','hex')) RETURNING id AS v`,
		db.P("run", runID), db.P("kind", kind), db.P("path", path))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func insertEdit(t *testing.T, d *db.DB, runID int64, id string, number int) {
	t.Helper()
	if _, err := d.Exec(context.Background(), `
		INSERT INTO edit (id, run_id, source, source_sha256, sha256, change, note_id, pitch, number, created_at, finished_at)
		VALUES (#{id}, #{run}, 'src', decode('0a0b','hex'), decode('0c0d','hex'), 'chg', 'n1', 'C4', #{n},
		        '2026-01-01T00:00:00Z'::timestamptz, '2026-01-01T00:01:00Z'::timestamptz)`,
		db.P("id", id), db.P("run", runID), db.P("n", number)); err != nil {
		t.Fatal(err)
	}
}

func insertSaved(t *testing.T, d *db.DB, scoreID string, exportID int64) {
	t.Helper()
	if _, err := d.Exec(context.Background(),
		`INSERT INTO saved_result (score_id, export_id) VALUES (#{score}, #{export})`,
		db.P("score", scoreID), db.P("export", exportID)); err != nil {
		t.Fatal(err)
	}
}

func TestListJobExtras(t *testing.T) {
	t.Run("latest runs with extras", func(t *testing.T) {
		d := dbtest.Open(t)
		ctx := context.Background()
		owner, other := dbtest.Account(t, d, 9711), dbtest.Account(t, d, 9712)
		s1 := dbtest.Score(t, d, owner.ID, "one", "/s/one.pdf")
		s2 := dbtest.Score(t, d, owner.ID, "two", "/s/two.pdf")
		s3 := dbtest.Score(t, d, owner.ID, "three", "/s/three.pdf")
		foreign := dbtest.Score(t, d, other.ID, "foreign", "/s/foreign.pdf")

		run1 := insertRun(t, d, s1, "done")
		run2 := insertRun(t, d, s1, "done")
		if _, err := d.Exec(ctx, `UPDATE run SET queued_at = '2026-01-01T10:00:00Z'::timestamptz,
			finished_at = '2026-01-01T10:05:00Z'::timestamptz WHERE id = #{id}`, db.P("id", run1)); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE run
			SET queued_at = '2026-01-01T11:00:00Z'::timestamptz,
			    started_at = '2026-01-01T11:05:00Z'::timestamptz,
			    finished_at = '2026-01-01T11:30:00Z'::timestamptz,
			    progress = 77, error = 'legacy', pages = ARRAY[1,2]::int4[],
			    engine_version = 'v2', engine = 'seq',
			    passport = '{"time":"6/8"}'::jsonb, passport_confirmed = '{"time":"3/4"}'::jsonb
			WHERE id = #{id}`, db.P("id", run2)); err != nil {
			t.Fatal(err)
		}

		oldExport := insertExport(t, d, run1, "musicxml", "/e/old.musicxml")
		e1 := insertExport(t, d, run2, "musicxml", "/e/new.musicxml")
		e2 := insertExport(t, d, run2, "mxl", "/e/new.mxl")
		insertEdit(t, d, run2, "edit-1", 1)
		insertSaved(t, d, s1, e1)

		// Индекс (score_id, id DESC) маскирует отсутствие id DESC в ORDER BY:
		// без него порядок равных queued_at определяется heap-порядком (меньший id раньше),
		// поэтому tie-break проверяется на seq scan.
		if _, err := d.Exec(ctx, `DROP INDEX run_score_id_id_idx`); err != nil {
			t.Fatal(err)
		}

		// s2: два запуска с одинаковым queued_at; выигрывает больший id.
		s2Run1 := insertRun(t, d, s2, "done")
		s2Run2 := insertRun(t, d, s2, "done")
		if s2Run2 <= s2Run1 {
			t.Fatalf("second run id %d must be greater than %d", s2Run2, s2Run1)
		}
		if _, err := d.Exec(ctx, `UPDATE run SET queued_at = '2026-01-02T10:00:00Z'::timestamptz
			WHERE id IN (#{a}, #{b})`, db.P("a", s2Run1), db.P("b", s2Run2)); err != nil {
			t.Fatal(err)
		}

		// s3: удалённая партитура — не должна появиться нигде.
		s3Run := insertRun(t, d, s3, "done")
		s3Export := insertExport(t, d, s3Run, "musicxml", "/e/deleted.musicxml")
		insertEdit(t, d, s3Run, "edit-del", 1)
		insertSaved(t, d, s3, s3Export)
		if _, err := d.Exec(ctx, `UPDATE score SET deleted_at = now() WHERE id = #{id}`, db.P("id", s3)); err != nil {
			t.Fatal(err)
		}

		// foreign: чужая партитура — не должна появиться у owner.
		fRun := insertRun(t, d, foreign, "done")
		fExport := insertExport(t, d, fRun, "musicxml", "/e/foreign.musicxml")
		insertEdit(t, d, fRun, "edit-foreign", 1)
		insertSaved(t, d, foreign, fExport)

		got, err := d.ListJobExtras(ctx, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Runs == nil || got.Exports == nil || got.Edits == nil || got.Saved == nil {
			t.Fatalf("maps must be non-nil: %+v", got)
		}
		if len(got.Runs) != 2 {
			t.Fatalf("runs = %d, want 2: %+v", len(got.Runs), got.Runs)
		}

		card := got.Runs[s1]
		if card == nil || card.ID != run2 {
			t.Fatalf("runs[s1] = %+v, want run %d", card, run2)
		}
		if card.Status != "done" || card.EngineVersion != "v2" || card.Engine != "seq" || card.Progress != 77 ||
			card.Error == nil || *card.Error != "legacy" ||
			!card.QueuedAt.Equal(testTime(t, "2026-01-01T11:00:00Z")) ||
			card.StartedAt == nil || !card.StartedAt.Equal(testTime(t, "2026-01-01T11:05:00Z")) ||
			card.FinishedAt == nil || !card.FinishedAt.Equal(testTime(t, "2026-01-01T11:30:00Z")) {
			t.Fatalf("run card fields: %+v", card)
		}
		if len(card.Pages) != 2 || card.Pages[0] != 1 || card.Pages[1] != 2 || card.Passport.Empty() || card.PassportConfirmed.Empty() {
			t.Fatalf("run card pages/passport: %+v", card)
		}

		if card2 := got.Runs[s2]; card2 == nil || card2.ID != s2Run2 {
			t.Fatalf("runs[s2] = %+v, want run %d (tie-break by larger id)", card2, s2Run2)
		}

		if _, ok := got.Runs[s3]; ok {
			t.Fatal("deleted score leaked into runs")
		}
		if _, ok := got.Runs[foreign]; ok {
			t.Fatal("foreign score leaked into runs")
		}
		if _, ok := got.Saved[s3]; ok {
			t.Fatal("deleted score leaked into saved")
		}
		if _, ok := got.Saved[foreign]; ok {
			t.Fatal("foreign score leaked into saved")
		}

		if len(got.Exports) != 1 {
			t.Fatalf("exports keys = %d, want only run %d: %+v", len(got.Exports), run2, got.Exports)
		}
		if _, ok := got.Exports[run1]; ok {
			t.Fatal("old run exports leaked")
		}
		if _, ok := got.Exports[s3Run]; ok {
			t.Fatal("deleted score exports leaked")
		}
		if _, ok := got.Exports[fRun]; ok {
			t.Fatal("foreign exports leaked")
		}
		exports := got.Exports[run2]
		if len(exports) != 2 || exports[0].ID != e1 || exports[0].Kind != "musicxml" || exports[0].Path != "/e/new.musicxml" ||
			exports[1].ID != e2 || exports[1].Kind != "mxl" || exports[1].Path != "/e/new.mxl" {
			t.Fatalf("exports[run2] = %+v, want [%d %d] ordered by id", exports, e1, e2)
		}
		for _, list := range got.Exports {
			for _, e := range list {
				if e.ID == oldExport {
					t.Fatal("old run export leaked into an exports list")
				}
			}
		}

		if len(got.Edits) != 1 {
			t.Fatalf("edits keys = %d, want only run %d: %+v", len(got.Edits), run2, got.Edits)
		}
		edits := got.Edits[run2]
		if len(edits) != 1 || edits[0].ID != "edit-1" || edits[0].Number != 1 ||
			!edits[0].CreatedAt.Equal(testTime(t, "2026-01-01T00:00:00Z")) ||
			edits[0].FinishedAt == nil || !edits[0].FinishedAt.Equal(testTime(t, "2026-01-01T00:01:00Z")) {
			t.Fatalf("edits[run2] = %+v", edits)
		}

		saved := got.Saved[s1]
		if saved == nil || saved.ExportID != e1 || saved.SavedAt.IsZero() ||
			saved.RunFinishedAt == nil || !saved.RunFinishedAt.Equal(testTime(t, "2026-01-01T11:30:00Z")) {
			t.Fatalf("saved[s1] = %+v, want export %d", saved, e1)
		}
		if len(got.Saved) != 1 {
			t.Fatalf("saved keys = %d, want 1: %+v", len(got.Saved), got.Saved)
		}

		// Чужой аккаунт видит только свои данные.
		otherGot, err := d.ListJobExtras(ctx, other.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(otherGot.Runs) != 1 || otherGot.Runs[foreign] == nil || otherGot.Runs[foreign].ID != fRun {
			t.Fatalf("other runs = %+v, want only foreign run %d", otherGot.Runs, fRun)
		}
		if _, ok := otherGot.Runs[s1]; ok {
			t.Fatal("owner score leaked into other account")
		}
		if len(otherGot.Exports) != 1 || len(otherGot.Exports[fRun]) != 1 || otherGot.Exports[fRun][0].Path != "/e/foreign.musicxml" {
			t.Fatalf("other exports = %+v", otherGot.Exports)
		}
		if len(otherGot.Edits) != 1 || len(otherGot.Edits[fRun]) != 1 || otherGot.Edits[fRun][0].ID != "edit-foreign" {
			t.Fatalf("other edits = %+v", otherGot.Edits)
		}
		if s := otherGot.Saved[foreign]; s == nil || s.ExportID != fExport {
			t.Fatalf("other saved = %+v", otherGot.Saved)
		}
		if _, ok := otherGot.Saved[s1]; ok {
			t.Fatal("owner saved leaked into other account")
		}
	})

	t.Run("empty account", func(t *testing.T) {
		d := dbtest.Open(t)
		ctx := context.Background()
		acc := dbtest.Account(t, d, 9711)
		for name, id := range map[string]int64{"account without scores": acc.ID, "unknown account": 999999} {
			got, err := d.ListJobExtras(ctx, id)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got.Runs == nil || got.Exports == nil || got.Edits == nil || got.Saved == nil {
				t.Fatalf("%s: maps must be non-nil: %+v", name, got)
			}
			if len(got.Runs) != 0 || len(got.Exports) != 0 || len(got.Edits) != 0 || len(got.Saved) != 0 {
				t.Fatalf("%s: extras must be empty: %+v", name, got)
			}
		}
	})

	t.Run("saved result of old run", func(t *testing.T) {
		d := dbtest.Open(t)
		ctx := context.Background()
		acc := dbtest.Account(t, d, 9711)
		scoreID := dbtest.Score(t, d, acc.ID, "old-saved", "/s/old-saved.pdf")

		oldRun := insertRun(t, d, scoreID, "done")
		newRun := insertRun(t, d, scoreID, "done")
		if _, err := d.Exec(ctx, `UPDATE run
			SET queued_at = '2026-01-03T09:00:00Z'::timestamptz, finished_at = '2026-01-03T09:15:00Z'::timestamptz
			WHERE id = #{id}`, db.P("id", oldRun)); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE run
			SET queued_at = '2026-01-03T10:00:00Z'::timestamptz, finished_at = '2026-01-03T10:15:00Z'::timestamptz
			WHERE id = #{id}`, db.P("id", newRun)); err != nil {
			t.Fatal(err)
		}
		oldExport := insertExport(t, d, oldRun, "musicxml", "/e/old-saved.musicxml")
		newExport := insertExport(t, d, newRun, "musicxml", "/e/new-saved.musicxml")
		insertSaved(t, d, scoreID, oldExport)

		got, err := d.ListJobExtras(ctx, acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Runs[scoreID] == nil || got.Runs[scoreID].ID != newRun {
			t.Fatalf("runs[score] = %+v, want latest run %d", got.Runs[scoreID], newRun)
		}
		if _, ok := got.Exports[oldRun]; ok {
			t.Fatal("old run exports leaked")
		}
		if ex := got.Exports[newRun]; len(ex) != 1 || ex[0].ID != newExport {
			t.Fatalf("exports[newRun] = %+v, want [%d]", ex, newExport)
		}
		saved := got.Saved[scoreID]
		if saved == nil || saved.ExportID != oldExport {
			t.Fatalf("saved = %+v, want export %d", saved, oldExport)
		}
		if saved.RunFinishedAt == nil || !saved.RunFinishedAt.Equal(testTime(t, "2026-01-03T09:15:00Z")) {
			t.Fatalf("saved run_finished_at = %v, want old run finish %v", saved.RunFinishedAt, testTime(t, "2026-01-03T09:15:00Z"))
		}
	})
}
