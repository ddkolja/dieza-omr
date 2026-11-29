package db_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func runStatus(t *testing.T, d *db.DB, runID int64) string {
	t.Helper()
	s, err := db.Scalar[string](context.Background(), d, `SELECT status AS v FROM run WHERE id = #{id}`, db.P("id", runID))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func setStatus(t *testing.T, d *db.DB, runID int64, status string) {
	t.Helper()
	if _, err := d.Exec(context.Background(), `UPDATE run SET status = #{s} WHERE id = #{id}`, db.P("s", status), db.P("id", runID)); err != nil {
		t.Fatal(err)
	}
}

func TestRunRefAndLookups(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9801)
	other := dbtest.Account(t, d, 9802)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	ref, err := d.GetRunRef(ctx, acc.ID, run.ID)
	if err != nil || ref.ScoreID != scoreID || ref.Status != "queued" {
		t.Fatalf("run ref: %+v, %v", ref, err)
	}
	if id, err := d.ScoreIDForRun(ctx, acc.ID, run.ID); err != nil || id != scoreID {
		t.Fatalf("score id for run: %q, %v", id, err)
	}
	if _, err := d.GetRunRef(ctx, other.ID, run.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign run: want ErrNotFound, got %v", err)
	}
	if _, err := d.GetRunRef(ctx, acc.ID, 987654); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown run: want ErrNotFound, got %v", err)
	}

	active, err := d.LatestActiveRun(ctx, acc.ID, scoreID)
	if err != nil || active.ID != run.ID || active.Status != "queued" {
		t.Fatalf("active run: %+v, %v", active, err)
	}
	if _, err := d.LatestActiveRun(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign active run: want ErrNotFound, got %v", err)
	}
	setStatus(t, d, run.ID, "done")
	if _, err := d.LatestActiveRun(ctx, acc.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("finished run is not active: got %v", err)
	}

	setStatus(t, d, run.ID, "confirm")
	if id, err := d.LatestRunIDInStatus(ctx, acc.ID, scoreID, "confirm"); err != nil || id != run.ID {
		t.Fatalf("run in confirm: %d, %v", id, err)
	}
	if _, err := d.LatestRunIDInStatus(ctx, acc.ID, scoreID, "done"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no run in done: got %v", err)
	}
	if _, err := d.LatestRunIDInStatus(ctx, other.ID, scoreID, "confirm"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign: got %v", err)
	}
}

// Регрессия: ResumeRun раньше не проверял владельца партитуры.
func TestResumeRunChecksOwnerAndPicksLatestInterrupted(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9811)
	intruder := dbtest.Account(t, d, 9812)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")

	older, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	time.Sleep(5 * time.Millisecond)
	newer, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	msg := "boom"
	if err := d.CompleteRun(ctx, older.ID, "error", &msg); err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteRun(ctx, newer.ID, "canceled", &msg); err != nil {
		t.Fatal(err)
	}

	if err := d.ResumeRun(ctx, intruder.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account must not resume the run: got %v", err)
	}
	if s := runStatus(t, d, newer.ID); s != "canceled" {
		t.Fatalf("intruder changed the run status to %q", s)
	}

	if err := d.ResumeRun(ctx, acc.ID, scoreID); err != nil {
		t.Fatal(err)
	}
	if s := runStatus(t, d, newer.ID); s != "queued" {
		t.Fatalf("latest interrupted run status = %q, want queued", s)
	}
	if s := runStatus(t, d, older.ID); s != "error" {
		t.Fatalf("older run must stay untouched, got %q", s)
	}
	type state struct {
		Error    *string `column:"error"`
		Progress int16   `column:"progress"`
		LockedBy *string `column:"locked_by"`
	}
	rows, _ := db.Query[state](ctx, d, `SELECT error, progress, locked_by FROM run WHERE id = #{id}`, db.P("id", newer.ID))
	if rows[0].Error != nil || rows[0].Progress != 0 || rows[0].LockedBy != nil {
		t.Fatalf("resumed run not reset: %+v", rows[0])
	}
	if err := d.ResumeRun(ctx, acc.ID, scoreID); err != nil {
		t.Fatalf("the older interrupted run is still resumable: %v", err)
	}
	if err := d.ResumeRun(ctx, acc.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("nothing left to resume: want ErrNotFound, got %v", err)
	}
}

func TestCancelRun(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9821)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	stopped, err := d.CancelRun(ctx, run.ID, "Распознавание остановлено")
	if err != nil || !stopped || runStatus(t, d, run.ID) != "canceled" {
		t.Fatalf("cancel active: stopped=%v err=%v status=%s", stopped, err, runStatus(t, d, run.ID))
	}
	stopped, err = d.CancelRun(ctx, run.ID, "again")
	if err != nil || stopped {
		t.Fatalf("an already finished run must not be re-cancelled: stopped=%v err=%v", stopped, err)
	}
	setStatus(t, d, run.ID, "done")
	if stopped, _ := d.CancelRun(ctx, run.ID, "late"); stopped || runStatus(t, d, run.ID) != "done" {
		t.Fatal("a done run must never be turned into canceled")
	}
}

func TestConfirmRun(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9831)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	if err := d.ConfirmRun(ctx, run.ID, `{"title":"x"}`); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("queued run is not waiting for confirmation: got %v", err)
	}
	setStatus(t, d, run.ID, "confirm")
	if _, err := d.Exec(ctx, `UPDATE run SET progress = 55, error = 'old' WHERE id = #{id}`, db.P("id", run.ID)); err != nil {
		t.Fatal(err)
	}
	payload := `{"title":"It's \"quoted\"","fifths":-2}`
	if err := d.ConfirmRun(ctx, run.ID, payload); err != nil {
		t.Fatal(err)
	}
	if s := runStatus(t, d, run.ID); s != "queued" {
		t.Fatalf("status after confirm = %q", s)
	}
	got, err := db.Scalar[string](ctx, d, `SELECT passport_confirmed->>'title' AS v FROM run WHERE id = #{id}`, db.P("id", run.ID))
	if err != nil || got != `It's "quoted"` {
		t.Fatalf("stored passport title = %q, %v", got, err)
	}
	if err := d.ConfirmRun(ctx, run.ID, payload); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("double confirm must be rejected: got %v", err)
	}
}

func TestScoreSources(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9841)
	other := dbtest.Account(t, d, 9842)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	oldRun, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	time.Sleep(5 * time.Millisecond)
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	addExport := func(runID int64, path string) int64 {
		id, err := db.Scalar[int64](ctx, d,
			`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, 'musicxml', #{path}, decode('00','hex')) RETURNING id AS v`,
			db.P("run", runID), db.P("path", path))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	addExport(oldRun.ID, "/e/old.musicxml")
	first := addExport(run.ID, "/e/a.musicxml")
	addExport(run.ID, "/e/b.musicxml")

	src, err := d.LatestExportSource(ctx, acc.ID, scoreID, 1)
	if err != nil || src.RunID != run.ID || src.Path == nil || *src.Path != "/e/b.musicxml" {
		t.Fatalf("export #1 of the latest run: %+v, %v", src, err)
	}
	for name, call := range map[string]func() error{
		"index past end": func() error { _, err := d.LatestExportSource(ctx, acc.ID, scoreID, 2); return err },
		"negative index": func() error { _, err := d.LatestExportSource(ctx, acc.ID, scoreID, -1); return err },
		"foreign":        func() error { _, err := d.LatestExportSource(ctx, other.ID, scoreID, 0); return err },
		"garbage id":     func() error { _, err := d.LatestExportSource(ctx, acc.ID, "garbage", 0); return err },
		"no saved yet":   func() error { _, err := d.SavedScoreSource(ctx, acc.ID, scoreID); return err },
		"unknown edit":   func() error { _, err := d.LatestEditSource(ctx, acc.ID, scoreID, "nope"); return err },
	} {
		if err := call(); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("%s: want ErrNotFound, got %v", name, err)
		}
	}

	if _, err := d.Exec(ctx, `INSERT INTO saved_result (score_id, export_id) VALUES (#{s}, #{e})`, db.P("s", scoreID), db.P("e", first)); err != nil {
		t.Fatal(err)
	}
	saved, err := d.SavedScoreSource(ctx, acc.ID, scoreID)
	if err != nil || saved.RunID != run.ID || *saved.Path != "/e/a.musicxml" {
		t.Fatalf("saved source: %+v, %v", saved, err)
	}
	if _, err := d.SavedScoreSource(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign saved source: got %v", err)
	}

	// Правка последнего запуска; правка старого запуска недоступна.
	for _, e := range []struct {
		id    string
		runID int64
	}{{"edit-new", run.ID}, {"edit-old", oldRun.ID}} {
		if _, err := d.Exec(ctx, `
			INSERT INTO edit (id, run_id, source, source_sha256, sha256, path, change, note_id, pitch)
			VALUES (#{id}, #{run}, 's', decode('00','hex'), decode('00','hex'), #{path}, 'c', 'n', 'p')`,
			db.P("id", e.id), db.P("run", e.runID), db.P("path", "/ed/"+e.id+".musicxml")); err != nil {
			t.Fatal(err)
		}
	}
	if src, err := d.LatestEditSource(ctx, acc.ID, scoreID, "edit-new"); err != nil || src.RunID != run.ID || *src.Path != "/ed/edit-new.musicxml" {
		t.Fatalf("edit source: %+v, %v", src, err)
	}
	if _, err := d.LatestEditSource(ctx, acc.ID, scoreID, "edit-old"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("edit of a superseded run must be hidden: got %v", err)
	}
}

func TestAddPitchEditNumbersAreUniqueUnderConcurrency(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9851)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)

	const n = 10
	numbers := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			num, err := d.AddPitchEdit(ctx, db.NewPitchEdit{
				ID: fmt.Sprintf("%d_edit%d", run.ID, i), RunID: run.ID, Source: "export:0",
				SourceSHA256: [32]byte{1}, SHA256: [32]byte{2, byte(i)}, Path: fmt.Sprintf("/ed/%d.musicxml", i),
				ChangeJSON: `{"type":"note_pitch"}`, NoteID: "n1", PitchJSON: `{"Step":"C"}`,
			})
			if err != nil {
				t.Errorf("edit %d: %v", i, err)
				return
			}
			numbers[i] = num
		}(i)
	}
	wg.Wait()
	sort.Ints(numbers)
	for i, got := range numbers {
		if got != i+1 {
			t.Fatalf("edit numbers must be 1..%d without gaps or duplicates, got %v", n, numbers)
		}
	}

	edits, err := d.ListRunEdits(ctx, run.ID)
	if err != nil || len(edits) != n || edits[0].Number != 1 || len(edits[0].SourceSHA256) != 32 || edits[0].SourceSHA256[0] != 1 {
		t.Fatalf("stored edits: %d, %v", len(edits), err)
	}

	if _, err := d.AddPitchEdit(ctx, db.NewPitchEdit{ID: "x", RunID: 987654, Source: "s", Path: "/p", ChangeJSON: "{}", NoteID: "n", PitchJSON: "{}"}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("edit of an unknown run: want ErrNotFound, got %v", err)
	}
	if _, err := d.AddPitchEdit(ctx, db.NewPitchEdit{ID: fmt.Sprintf("%d_edit0", run.ID), RunID: run.ID, Source: "s", Path: "/p", ChangeJSON: "{}", NoteID: "n", PitchJSON: "{}"}); err == nil {
		t.Fatal("duplicate edit id must fail")
	}
	if got, _ := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM edit WHERE run_id = #{r}`, db.P("r", run.ID)); got != n {
		t.Fatalf("failed insert must not leave rows: %d", got)
	}
}
