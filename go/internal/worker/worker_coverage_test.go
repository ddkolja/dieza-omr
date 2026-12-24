package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
	"dieza-omr/internal/ml"
)

func TestWorkerNewAndHelpers(t *testing.T) {
	wDefault := New(nil, "w-1", "")
	if wDefault.storagePath != "/var/lib/dieza-omr" || wDefault.workerID != "w-1" {
		t.Fatalf("unexpected default worker: %+v", wDefault)
	}
	wCustom := New(nil, "w-2", "/tmp/omr")
	if wCustom.storagePath != "/tmp/omr" {
		t.Fatalf("unexpected custom storagePath: %q", wCustom.storagePath)
	}

	s := "hello"
	p := ptr(s)
	if p == nil || *p != "hello" {
		t.Fatalf("ptr = %v", p)
	}

	dir := t.TempDir()
	fpath := filepath.Join(dir, "sample.bin")
	data := []byte("dieza-omr-worker-sha256")
	if err := os.WriteFile(fpath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	gotHash, err := fileSHA256(fpath)
	if err != nil {
		t.Fatalf("fileSHA256: %v", err)
	}
	wantSum := sha256.Sum256(data)
	if gotHash != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("fileSHA256 = %q, want %q", gotHash, hex.EncodeToString(wantSum[:]))
	}
	if _, err := fileSHA256(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestWorkerRunStopsOnCanceledContext(t *testing.T) {
	w := New(nil, "w-stop", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	<-done
}

func TestOverrideMeter(t *testing.T) {
	dir := t.TempDir()
	xmlPath := filepath.Join(dir, "score.musicxml")
	orig := `<score-partwise><part><measure><attributes><time><beats>4</beats><beat-type>4</beat-type></time></attributes></measure></part></score-partwise>`
	if err := os.WriteFile(xmlPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := overrideMeter(xmlPath, "3/4"); err != nil {
		t.Fatalf("overrideMeter: %v", err)
	}
	got, err := os.ReadFile(xmlPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "<beats>3</beats><beat-type>4</beat-type>") {
		t.Fatalf("meter not overridden: %s", got)
	}

	if err := overrideMeter(xmlPath, "invalid"); err == nil {
		t.Fatal("expected error for malformed meter")
	}
	if err := overrideMeter(filepath.Join(dir, "missing.musicxml"), "3/4"); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestApplyScoreHeaderNoop(t *testing.T) {
	// applyScoreHeader with empty results is a safe no-op even with nil db
	New(nil, "w", t.TempDir()).applyScoreHeader(context.Background(), "score-1", nil)
}

const workerHelperEnv = "OMR_WORKER_TEST_HELPER"

func TestWorkerExternalHelperProcess(t *testing.T) {
	if os.Getenv(workerHelperEnv) != "1" {
		t.Skip("helper process for TestWorkerIntegration")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) < 1 {
		t.Fatalf("expected output path arg, got %v", args)
	}
	xml := `<?xml version="1.0"?><score-partwise><part id="P1"><measure number="1"><note><pitch><step>C</step><octave>4</octave></pitch><duration>4</duration></note></measure></part></score-partwise>`
	if err := os.WriteFile(args[0], []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerIntegrationFlows(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	storage := t.TempDir()
	w := New(d, "worker-cov", storage)

	acc := dbtest.Account(t, d, 9501)
	srcPath := filepath.Join(storage, "src.pdf")
	if err := os.WriteFile(srcPath, []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scoreID := dbtest.Score(t, d, acc.ID, "CovTest", srcPath)

	// fillScorePassport & applyScoreHeader
	bpm := 96
	w.fillScorePassport(ctx, scoreID, map[string]any{
		"composer": "С. Танеев",
		"lyricist": "Ф. Тютчев",
		"tempo":    "Andante",
		"bpm":      &bpm,
	})
	res := &ml.Result{Header: map[string]any{
		"lines": []map[string]any{
			{"role": "title", "top_sp": 6.0, "size_sp": 4.0},
			{"role": "composer", "text": "old"},
		},
	}}
	w.applyScoreHeader(ctx, scoreID, []*ml.Result{res})
	if res.Header["composer"] != "С. Танеев" || res.Header["lyricist"] != "Ф. Тютчев" {
		t.Fatalf("applyScoreHeader did not update header: %+v", res.Header)
	}

	// fillScorePassport with float64 bpm
	scoreID2 := dbtest.Score(t, d, acc.ID, "CovTest2", srcPath)
	w.fillScorePassport(ctx, scoreID2, map[string]any{"composer": "A", "tempo": "Presto", "bpm": float64(140)})

	// processImage with canceled context marks run error
	runCancel, err := d.EnqueueRun(ctx, scoreID, []int{1}, EngineVersion, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := w.processImage(canceledCtx, runCancel.ID, scoreID, srcPath, "CovTest", []int{1}, filepath.Join(storage, "runs", fmt.Sprintf("%d", runCancel.ID))); err == nil {
		t.Fatal("expected processImage to return error on canceled context")
	}

	// processOMR with invalid .omr marks run error
	badOMR := filepath.Join(storage, "bad.omr")
	_ = os.WriteFile(badOMR, []byte("not-a-zip"), 0o644)
	runOMR, err := d.EnqueueRun(ctx, scoreID, []int{1}, EngineVersion, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.processOMR(ctx, runOMR.ID, badOMR, "BadOMR", filepath.Join(storage, "runs", fmt.Sprintf("%d", runOMR.ID))); err == nil {
		t.Fatal("expected processOMR to fail on invalid omr")
	}

	// processExternal with helper process succeeds and marks run done
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(exe, " \t") {
		t.Skipf("executable path contains whitespace: %q", exe)
	}
	t.Setenv(workerHelperEnv, "1")
	t.Setenv("OMR_ENGINE_MUSVIT_CMD", exe+" -test.run=TestWorkerExternalHelperProcess -- {output}")

	runExt, err := d.EnqueueRun(ctx, scoreID, []int{1}, EngineVersion, "musvit", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.processNext(ctx); err != nil {
		t.Fatalf("processNext external: %v", err)
	}
	st, err := db.Scalar[string](ctx, d, `SELECT status AS v FROM run WHERE id = #{id}`, db.P("id", runExt.ID))
	if err != nil || st != "done" {
		t.Fatalf("external run status = %q err=%v, want done", st, err)
	}
}
