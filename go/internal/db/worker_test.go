package db_test

import (
	"context"
	"errors"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestWorkerScoreAccess(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9951)
	id := dbtest.Score(t, d, acc.ID, "Этюд", "/s/e.pdf")

	src, err := d.GetScoreSource(ctx, id)
	if err != nil || src.SourcePath != "/s/e.pdf" || src.Title != "Этюд" {
		t.Fatalf("score source: %+v, %v", src, err)
	}
	if _, err := d.GetScoreSource(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown score: want ErrNotFound, got %v", err)
	}
	if _, _, err := d.GetScoreAuthors(ctx, "garbage"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("malformed id: want ErrNotFound, got %v", err)
	}

	composer, lyricist, err := d.GetScoreAuthors(ctx, id)
	if err != nil || composer != nil || lyricist != nil {
		t.Fatalf("fresh authors: %v %v %v", composer, lyricist, err)
	}
	// Распознанные значения заполняют только пустые поля, пользовательские не затирают.
	if err := d.FillScorePassport(ctx, id, "Бах", "", "Adagio"); err != nil {
		t.Fatal(err)
	}
	if err := d.FillScorePassport(ctx, id, "Моцарт", "Гёте", "Presto"); err != nil {
		t.Fatal(err)
	}
	composer, lyricist, _ = d.GetScoreAuthors(ctx, id)
	if composer == nil || *composer != "Бах" || lyricist == nil || *lyricist != "Гёте" {
		t.Fatalf("recognised values must only fill empty fields: %v %v", deref(composer), deref(lyricist))
	}
	tempo, _ := db.Scalar[string](ctx, d, `SELECT tempo AS v FROM score WHERE id = #{id}`, db.P("id", id))
	if tempo != "Adagio" {
		t.Fatalf("tempo = %q, want the first recognised value", tempo)
	}
	// Пустое значение пользователя ('') считается пустым полем.
	if _, err := d.Exec(ctx, `UPDATE score SET composer = '' WHERE id = #{id}`, db.P("id", id)); err != nil {
		t.Fatal(err)
	}
	if err := d.FillScorePassport(ctx, id, "Гайдн", "", ""); err != nil {
		t.Fatal(err)
	}
	if composer, _, _ := d.GetScoreAuthors(ctx, id); composer == nil || *composer != "Гайдн" {
		t.Fatalf("empty-string composer must be refilled, got %v", deref(composer))
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestRunWorkerWrites(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9961)
	score := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, score, []int{1, 2}, "v", "go", nil)

	if err := d.SetRunPassport(ctx, run.ID, `{"meter":"3/4","title":"It's"}`); err != nil {
		t.Fatal(err)
	}
	got, err := d.LatestRun(ctx, score)
	if err != nil || got.Passport.Empty() {
		t.Fatalf("passport not stored: %+v, %v", got, err)
	}
	var p struct{ Meter, Title string }
	if err := got.Passport.Unmarshal(&p); err != nil || p.Meter != "3/4" || p.Title != "It's" {
		t.Fatalf("passport = %+v, %v", p, err)
	}

	for _, pr := range []int{0, 50, 100} {
		if err := d.SetRunProgress(ctx, run.ID, pr); err != nil {
			t.Fatal(err)
		}
		if st, _ := d.LatestRun(ctx, score); int(st.Progress) != pr {
			t.Fatalf("progress = %d, want %d", st.Progress, pr)
		}
	}

	hash := "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	if err := d.AddExport(ctx, run.ID, "musicxml", "/e/out.musicxml", hash); err != nil {
		t.Fatal(err)
	}
	exports, _ := d.ListRunExports(ctx, run.ID)
	if len(exports) != 1 || exports[0].Kind != "musicxml" || exports[0].Path != "/e/out.musicxml" {
		t.Fatalf("exports: %+v", exports)
	}
	stored, _ := db.Scalar[string](ctx, d, `SELECT encode(sha256, 'hex') AS v FROM export WHERE run_id = #{r}`, db.P("r", run.ID))
	if stored != hash {
		t.Fatalf("export sha256 = %q, want %q", stored, hash)
	}
	if err := d.AddExport(ctx, 987654, "musicxml", "/x", hash); err == nil {
		t.Fatal("export of an unknown run must fail on foreign key")
	}
}

func TestSavePageStatusUpserts(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9971)
	score := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")
	run, _ := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)

	type page struct {
		Status   string  `column:"status"`
		Measures int     `column:"measures"`
		Bad      int     `column:"bad_measures"`
		Notes    int     `column:"notes"`
		Seconds  float32 `column:"seconds"`
		Warnings string  `column:"warnings"`
	}
	read := func() []page {
		rows, err := db.Query[page](ctx, d, `SELECT status, measures, bad_measures, notes, seconds, warnings::text AS warnings FROM run_page WHERE run_id = #{r} ORDER BY page`, db.P("r", run.ID))
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if err := d.SavePageStatus(ctx, db.PageStatus{RunID: run.ID, Page: 1, Status: "running", Measures: 4, Notes: 20, Seconds: 1.5, WarningsJSON: `["w1"]`}); err != nil {
		t.Fatal(err)
	}
	if err := d.SavePageStatus(ctx, db.PageStatus{RunID: run.ID, Page: 1, Status: "done", Measures: 8, BadMeasures: 1, Notes: 42, Seconds: 2.25, WarningsJSON: `["a","b \"q\""]`}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	rows := read()
	if len(rows) != 1 {
		t.Fatalf("upsert must keep one row, got %d", len(rows))
	}
	if p := rows[0]; p.Status != "done" || p.Measures != 8 || p.Bad != 1 || p.Notes != 42 || p.Seconds != 2.25 || p.Warnings != `["a", "b \"q\""]` {
		t.Fatalf("page after upsert: %+v", p)
	}
	if err := d.SavePageStatus(ctx, db.PageStatus{RunID: run.ID, Page: 2, Status: "done", WarningsJSON: `null`}); err != nil {
		t.Fatal(err)
	}
	if len(read()) != 2 {
		t.Fatal("second page not stored")
	}
}

func TestRepointScoreSource(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	a := dbtest.Account(t, d, 9981)
	b := dbtest.Account(t, d, 9982)
	one := dbtest.Score(t, d, a.ID, "one", "/s/old")
	two := dbtest.Score(t, d, b.ID, "two", "/s/old")
	keep := dbtest.Score(t, d, b.ID, "keep", "/s/other")

	if err := d.RepointScoreSource(ctx, "/s/old", "/s/old.pdf"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{one: "/s/old.pdf", two: "/s/old.pdf", keep: "/s/other"} {
		got, _ := db.Scalar[string](ctx, d, `SELECT source_path AS v FROM score WHERE id = #{id}`, db.P("id", id))
		if got != want {
			t.Errorf("score %s source_path = %q, want %q", id, got, want)
		}
	}
	if err := d.RepointScoreSource(ctx, "/s/missing", "/s/x"); err != nil {
		t.Fatalf("repointing nothing must not fail: %v", err)
	}
}
