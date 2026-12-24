package worker

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
	"dieza-omr/internal/filestore"
)

// legacySource создаёт файл в раскладке старого формата (<sha256> без
// расширения) и возвращает его путь.
func legacySource(t *testing.T, storage, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(storage, "sources", "ab", "12", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProcessNextMigratesLegacySource(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	storage := t.TempDir()

	legacy := legacySource(t, storage, "6b760ce4951d", []byte("%PDF-1.7\n..."))
	account := dbtest.Account(t, d, 9401)
	scoreID := dbtest.Score(t, d, account.ID, "legacy", legacy)
	if _, err := d.EnqueueRun(ctx, scoreID, []int{1}, "engine-version-test", "musvit", nil); err != nil {
		t.Fatal(err)
	}

	w := New(d, "worker-test", storage)
	// Внешний движок без OMR_ENGINE_MUSVIT_CMD завершает запуск ошибкой,
	// но домиграция источника обязана случиться до этого.
	processed, err := w.processNext(ctx)
	if !processed {
		t.Fatal("run was dequeued, processed must be true")
	}
	if err == nil {
		t.Fatal("unconfigured external engine must fail")
	}

	stored, err := db.Scalar[string](ctx, d, `SELECT source_path AS v FROM score WHERE id = #{id}`, db.P("id", scoreID))
	if err != nil {
		t.Fatal(err)
	}
	if stored != legacy+".pdf" {
		t.Fatalf("source_path = %q, want %q", stored, legacy+".pdf")
	}
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("migrated file missing: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy name must be gone: %v", err)
	}
}

func TestProcessNextRejectsUnknownSourceFormat(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	storage := t.TempDir()

	legacy := legacySource(t, storage, "cc33dd440000", []byte("hello"))
	account := dbtest.Account(t, d, 9402)
	scoreID := dbtest.Score(t, d, account.ID, "unknown", legacy)
	if _, err := d.EnqueueRun(ctx, scoreID, []int{1}, "engine-version-test", "musvit", nil); err != nil {
		t.Fatal(err)
	}

	w := New(d, "worker-test", storage)
	processed, err := w.processNext(ctx)
	if !processed {
		t.Fatal("run was dequeued, processed must be true")
	}
	if err == nil || !strings.Contains(err.Error(), "неизвестный формат") {
		t.Fatalf("err = %v, want unknown-format diagnostic", err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("unknown source must stay untouched: %v", err)
	}
	type runState struct {
		Status string  `column:"status"`
		Error  *string `column:"error"`
	}
	states, err := db.Query[runState](ctx, d, `SELECT status, error FROM run WHERE score_id = #{id}`, db.P("id", scoreID))
	if err != nil || len(states) != 1 {
		t.Fatalf("read run: %v %v", states, err)
	}
	if st := states[0]; st.Status != "error" || st.Error == nil || !strings.Contains(*st.Error, "неизвестный формат") {
		t.Fatalf("run not marked with the source error: %+v", st)
	}
}

func TestProcessNextEmptyQueueIsNotAnError(t *testing.T) {
	d := dbtest.Open(t)
	w := New(d, "worker-test", t.TempDir())
	processed, err := w.processNext(context.Background())
	if err != nil {
		t.Fatalf("empty queue must be quiet, got %v", err)
	}
	if processed {
		t.Fatal("empty queue must report processed == false")
	}
}

// Регрессия: любая ошибка очереди раньше выглядела как «нет задач».
func TestProcessNextReportsDatabaseErrors(t *testing.T) {
	d := dbtest.Open(t)
	w := New(d, "worker-test", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if processed, err := w.processNext(ctx); err == nil || processed {
		t.Fatalf("a database failure must not be reported as an empty queue (processed=%v, err=%v)", processed, err)
	}
}

func TestCopyFileWithoutExternalTools(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.jpg")
	dst := filepath.Join(dir, "page-1.jpg")
	want := []byte{0xFF, 0xD8, 0xFF, 0xE0, 'x', 'y', 'z'}
	if err := os.WriteFile(src, want, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := filestore.CopyFile(src, dst); err != nil {
		t.Fatalf("CopyFile: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content mismatch: got %v want %v", got, want)
	}
	if err := filestore.CopyFile(filepath.Join(dir, "missing.jpg"), dst); err == nil {
		t.Fatal("CopyFile of missing source must fail")
	}
}

func TestIsOMRFileDistinguishesOMRArchive(t *testing.T) {
	dir := t.TempDir()
	omr := filepath.Join(dir, "score.omr")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("sheet#1/info.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("<info/>")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(omr, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isOMRFile(omr) {
		t.Fatal("zip with sheet#N directories must be treated as OMR")
	}

	plain := filepath.Join(dir, "plain.zip")
	var plainBuf bytes.Buffer
	pz := zip.NewWriter(&plainBuf)
	file, err := pz.Create("readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("no sheets")); err != nil {
		t.Fatal(err)
	}
	if err := pz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, plainBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if isOMRFile(plain) {
		t.Fatal("ordinary zip must not be treated as OMR")
	}
}
