package db_test

import (
	"context"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestSyntheticPieceAndSamples(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	id, err := d.UpsertSyntheticPiece(ctx, db.NewSyntheticPiece{Title: "choir/a", DocType: "choir", TruthPath: "/t/a.musicxml", Split: "train"})
	if err != nil || id == 0 {
		t.Fatalf("upsert: %d, %v", id, err)
	}
	again, err := d.UpsertSyntheticPiece(ctx, db.NewSyntheticPiece{Title: "choir/a", DocType: "choir", TruthPath: "/t/a2.musicxml", Split: "val"})
	if err != nil || again != id {
		t.Fatalf("same (title, origin) must return the same id: %d vs %d, %v", again, id, err)
	}
	type piece struct {
		Origin  string `column:"origin"`
		License string `column:"license"`
		Level   string `column:"truth_level"`
		Truth   string `column:"truth_path"`
		Split   string `column:"split"`
	}
	rows, _ := db.Query[piece](ctx, d, `SELECT origin, license, truth_level, truth_path, split FROM piece WHERE id = #{id}`, db.P("id", id))
	if len(rows) != 1 || rows[0] != (piece{"synthetic", "owns", "pseudo", "/t/a2.musicxml", "train"}) {
		t.Fatalf("piece row: %+v (conflict updates only truth_path, split keeps the first assignment)", rows)
	}
	if _, err := d.UpsertSyntheticPiece(ctx, db.NewSyntheticPiece{Title: "x", DocType: "choir", TruthPath: "/t", Split: "bogus"}); err == nil {
		t.Fatal("an invalid split must be rejected by the CHECK constraint")
	}

	hash := "aa" + "00112233445566778899aabbccddeeff00112233445566778899aabbccddee"
	created, err := d.AddPageSegSample(ctx, id, "/img/1", `{"seed":1,"tool":"verovio+resvg"}`, hash)
	if err != nil || !created {
		t.Fatalf("first sample: created=%v err=%v", created, err)
	}
	created, err = d.AddPageSegSample(ctx, id, "/img/other", `{"seed":2}`, hash)
	if err != nil || created {
		t.Fatalf("duplicate sha256 must be skipped silently: created=%v err=%v", created, err)
	}
	if n, _ := db.Scalar[int](ctx, d, `SELECT count(*) AS v FROM sample`); n != 1 {
		t.Fatalf("samples = %d, want 1", n)
	}
	kind, _ := db.Scalar[string](ctx, d, `SELECT kind || ':' || (render->>'tool') AS v FROM sample`)
	if kind != "page_seg:verovio+resvg" {
		t.Fatalf("sample kind/render = %q", kind)
	}
	if _, err := d.AddPageSegSample(ctx, 987654, "/img/2", `{}`, "bb"+hash[2:]); err == nil {
		t.Fatal("a sample of an unknown piece must fail on foreign key")
	}
}

func TestListSourcePaths(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	if paths, err := d.ListSourcePaths(ctx); err != nil || len(paths) != 0 {
		t.Fatalf("empty: %v, %v", paths, err)
	}
	a := dbtest.Account(t, d, 9991)
	dbtest.Score(t, d, a.ID, "1", "/s/b.pdf")
	dbtest.Score(t, d, a.ID, "2", "/s/a.pdf")
	dbtest.Score(t, d, a.ID, "3", "/s/a.pdf") // тот же файл у другой партитуры
	paths, err := d.ListSourcePaths(ctx)
	if err != nil || len(paths) != 2 || paths[0] != "/s/a.pdf" || paths[1] != "/s/b.pdf" {
		t.Fatalf("distinct sorted paths: %v, %v", paths, err)
	}
}
