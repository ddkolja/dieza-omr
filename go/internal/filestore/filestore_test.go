package filestore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestSniffExt(t *testing.T) {
	cases := []struct {
		name string
		head string
		want string
	}{
		{"pdf", "%PDF-1.7\n", ".pdf"},
		{"png", "\x89PNG\r\n\x1a\n", ".png"},
		{"jpg", "\xff\xd8\xff\xe0", ".jpg"},
		{"tiff-le", "II*\x00", ".tif"},
		{"tiff-be", "MM\x00*", ".tif"},
		{"webp", "RIFF\x00\x00\x00\x00WEBPVP8 ", ".webp"},
		{"zip", "PK\x03\x04", ".zip"},
		{"unknown", "hello", ""},
		{"short", "%P", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SniffExt([]byte(c.head)); got != c.want {
				t.Fatalf("SniffExt(%q) = %q, want %q", c.head, got, c.want)
			}
		})
	}
}

func TestPath(t *testing.T) {
	sha := "ab12cd34"
	got := Path("/store", sha, ".pdf")
	want := filepath.Join("/store", "sources", "ab", "12", "ab12cd34.pdf")
	if got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
}

func TestEnsureRenamesLegacyFile(t *testing.T) {
	dir := t.TempDir()
	sha := "6b760ce4951d"
	legacy := filepath.Join(dir, sha)
	if err := os.WriteFile(legacy, []byte("%PDF-1.7\n..."), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := EnsureFile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if got != legacy+".pdf" {
		t.Fatalf("got %q, want %q", got, legacy+".pdf")
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy path must be gone: %v", err)
	}
	if b, err := os.ReadFile(got); err != nil || len(b) == 0 {
		t.Fatalf("renamed file unreadable: %v", err)
	}
}

func TestEnsureKeepsManagedName(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "6b760ce4951d.pdf")
	if err := os.WriteFile(p, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := EnsureFile(p)
	if err != nil || got != p {
		t.Fatalf("got %q err=%v, want unchanged %q", got, err, p)
	}
}

func TestEnsureRejectsUnknownFormat(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "6b760ce4951d")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFile(p); err == nil {
		t.Fatal("unknown format must fail")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("source must stay untouched on failure")
	}
}

func TestEnsureUpdatesAllRowsWithOldPath(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "6b760ce4951d")
	if err := os.WriteFile(legacy, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db := &recordingExecer{}
	got, err := Ensure(context.Background(), db, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if got != legacy+".pdf" {
		t.Fatalf("got %q, want %q", got, legacy+".pdf")
	}
	if len(db.calls) != 1 {
		t.Fatalf("want 1 UPDATE, got %d", len(db.calls))
	}
	if db.calls[0].args[0] != got || db.calls[0].args[1] != legacy {
		t.Fatalf("update args = %+v", db.calls[0].args)
	}
}

func TestEnsureSkipsUpdateWhenAlreadyMigrated(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "6b760ce4951d.pdf")
	if err := os.WriteFile(p, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db := &recordingExecer{}
	got, err := Ensure(context.Background(), db, p)
	if err != nil || got != p {
		t.Fatalf("got %q err=%v", got, err)
	}
	if len(db.calls) != 0 {
		t.Fatalf("no UPDATE expected, got %d", len(db.calls))
	}
}

type execCall struct {
	sql  string
	args []any
}

type recordingExecer struct{ calls []execCall }

func (r *recordingExecer) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.calls = append(r.calls, execCall{sql: sql, args: args})
	return pgconn.CommandTag{}, nil
}

func TestTargetPathDoesNotTouchDisk(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "6b760ce4951d")
	if err := os.WriteFile(legacy, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target, rename, err := TargetPath(legacy)
	if err != nil || !rename || target != legacy+".pdf" {
		t.Fatalf("target=%q rename=%v err=%v", target, rename, err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("dry run must keep the file: %v", err)
	}
}

func TestMigrateDryRunThenApply(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "6b760ce4951d")
	if err := os.WriteFile(legacy, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(dir, "aa11bb22.png")
	if err := os.WriteFile(managed, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(dir, "cc33dd44")
	if err := os.WriteFile(unknown, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := []string{legacy, managed, unknown}

	db := &recordingExecer{}
	var out bytes.Buffer
	migrated, unchanged, failed := Migrate(context.Background(), db, paths, true, &out)
	if migrated != 1 || unchanged != 1 || failed != 1 {
		t.Fatalf("dry run = %d/%d/%d, want 1/1/1; output: %s", migrated, unchanged, failed, out.String())
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("dry run renamed the file: %v", err)
	}
	if len(db.calls) != 0 {
		t.Fatalf("dry run must not touch the database, got %d calls", len(db.calls))
	}

	out.Reset()
	migrated, unchanged, failed = Migrate(context.Background(), db, paths, false, &out)
	if migrated != 1 || unchanged != 1 || failed != 1 {
		t.Fatalf("apply = %d/%d/%d, want 1/1/1; output: %s", migrated, unchanged, failed, out.String())
	}
	if _, err := os.Stat(legacy + ".pdf"); err != nil {
		t.Fatalf("legacy file not renamed: %v", err)
	}
	if len(db.calls) != 1 {
		t.Fatalf("want 1 UPDATE for the renamed source, got %d", len(db.calls))
	}
	if db.calls[0].args[1] != legacy {
		t.Fatalf("update old path = %v", db.calls[0].args[1])
	}
}

func TestExtFor(t *testing.T) {
	if got := ExtFor("score.omr", []byte("PK\x03\x04")); got != ".omr" {
		t.Fatalf("omr: got %q", got)
	}
	if got := ExtFor("page.pdf", []byte("%PDF-1.7\n")); got != ".pdf" {
		t.Fatalf("pdf: got %q", got)
	}
	if got := ExtFor("nonsense.dat", []byte("hello")); got != "" {
		t.Fatalf("unknown: got %q", got)
	}
}
