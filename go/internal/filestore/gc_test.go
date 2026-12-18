package filestore

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsPDFByMagicAndCopyFile(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "doc")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.7\n..."), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsPDFByMagic(pdfPath) {
		t.Fatal("expected IsPDFByMagic true for %PDF- file")
	}

	pngPath := filepath.Join(dir, "img.png")
	if err := os.WriteFile(pngPath, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsPDFByMagic(pngPath) {
		t.Fatal("expected IsPDFByMagic false for PNG file")
	}
	if IsPDFByMagic(filepath.Join(dir, "missing")) {
		t.Fatal("expected IsPDFByMagic false for missing file")
	}

	dst := filepath.Join(dir, "copy.bin")
	if err := CopyFile(pdfPath, dst); err != nil {
		t.Fatalf("CopyFile: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("%PDF-1.7\n...")) {
		t.Fatalf("CopyFile mismatch: %q", got)
	}
	if err := CopyFile(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("CopyFile missing source must fail")
	}
}

func TestGC(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-2 * time.Hour)
	freshTime := now.Add(-5 * time.Minute)

	writeAged := func(rel string, body []byte, mt time.Time) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Live source + its preview
	liveSrc := writeAged(filepath.Join("sources", "aa", "11", "aa11live.pdf"), []byte("%PDF-live"), oldTime)
	livePreview := writeAged(filepath.Join("sources", "aa", "11", "preview_p1.jpg"), []byte("jpg"), oldTime)
	// Soft-deleted / orphaned source + its orphaned preview
	orphanSrc := writeAged(filepath.Join("sources", "bb", "22", "bb22dead.pdf"), []byte("%PDF-dead"), oldTime)
	orphanPreview := writeAged(filepath.Join("sources", "bb", "22", "preview300gray_p1.png"), []byte("png"), oldTime)
	// Stale temp upload vs fresh temp upload within MinAge
	staleTmp := writeAged(filepath.Join("sources", ".upload-old"), []byte("tmp1"), oldTime)
	freshTmp := writeAged(filepath.Join("sources", ".upload-new"), []byte("tmp2"), freshTime)
	// Live run & orphan run
	liveRunFile := writeAged(filepath.Join("runs", "10", "combined", "score.musicxml"), []byte("<score/>"), oldTime)
	orphanRunFile := writeAged(filepath.Join("runs", "20", "combined", "score.musicxml"), []byte("<dead/>"), oldTime)
	_ = os.Chtimes(filepath.Join(root, "runs", "20"), oldTime, oldTime)
	// Live edit & orphan edit
	liveEditFile := writeAged(filepath.Join("edits", "run_10", "edit_1.musicxml"), []byte("<e1/>"), oldTime)
	orphanEditFile := writeAged(filepath.Join("edits", "run_20", "edit_2.musicxml"), []byte("<e2/>"), oldTime)
	_ = os.Chtimes(filepath.Join(root, "edits", "run_20"), oldTime, oldTime)

	liveSources := map[string]struct{}{liveSrc: {}}
	liveRuns := map[int64]struct{}{10: {}}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	// Dry-run must report deletions without removing anything.
	dryRep, err := GC(context.Background(), root, liveSources, liveRuns, GCOptions{
		DryRun: true,
		MinAge: time.Hour,
		Now:    func() time.Time { return now },
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("dry-run GC: %v", err)
	}
	if dryRep.DeletedFiles != 5 || dryRep.DeletedDirs != 2 || dryRep.Errors != 0 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	for _, p := range []string{orphanSrc, orphanPreview, staleTmp, orphanRunFile, orphanEditFile} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("dry-run removed %s: %v", p, err)
		}
	}

	// Real GC removes only orphaned/stale entries older than MinAge.
	rep, err := GC(context.Background(), root, liveSources, liveRuns, GCOptions{
		DryRun: false,
		MinAge: time.Hour,
		Now:    func() time.Time { return now },
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if rep.DeletedFiles != 5 || rep.Errors != 0 {
		t.Fatalf("unexpected GC report: %+v", rep)
	}
	for _, keep := range []string{liveSrc, livePreview, freshTmp, liveRunFile, liveEditFile} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("GC deleted live/fresh file %s: %v", keep, err)
		}
	}
	for _, gone := range []string{orphanSrc, orphanPreview, staleTmp, orphanRunFile, orphanEditFile} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("GC did not remove %s: err=%v", gone, err)
		}
	}
	if !bytes.Contains(logBuf.Bytes(), []byte(`"storage gc finished"`)) {
		t.Fatalf("expected structured slog output, got %s", logBuf.String())
	}
}
