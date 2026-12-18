package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dieza-omr/internal/db"
)

func TestGeneratePreviewOnceDeduplicates(t *testing.T) {
	s := &Server{}
	var calls atomic.Int32
	fn := func() error {
		calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		return nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.generatePreviewOnce("same-key", fn); err != nil {
				t.Errorf("generatePreviewOnce: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("generator called %d times, want 1", got)
	}
}

func TestGeneratePreviewOnceReleasesKeyAfterError(t *testing.T) {
	s := &Server{}
	wantErr := errors.New("boom")
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	leadDone := make(chan error, 1)

	go func() {
		leadDone <- s.generatePreviewOnce("err-key", func() error {
			calls.Add(1)
			close(started)
			<-release
			return wantErr
		})
	}()
	<-started

	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- s.generatePreviewOnce("err-key", func() error {
			calls.Add(1)
			return nil
		})
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)

	if err := <-leadDone; !errors.Is(err, wantErr) {
		t.Fatalf("leading call error = %v, want %v", err, wantErr)
	}
	if err := <-waiterDone; !errors.Is(err, wantErr) {
		t.Fatalf("waiter error = %v, want %v", err, wantErr)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("generator called %d times, want 1", got)
	}

	// Ключ освобождён: следующий вызов запускает fn заново.
	if err := s.generatePreviewOnce("err-key", func() error {
		calls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("retry after error: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("generator called %d times after release, want 2", got)
	}
}

func TestGeneratePreviewOnceReleasesKeyAfterPanic(t *testing.T) {
	s := &Server{}
	started := make(chan struct{})
	release := make(chan struct{})
	leadPanicked := make(chan any, 1)

	go func() {
		defer func() { leadPanicked <- recover() }()
		_ = s.generatePreviewOnce("panic-key", func() error {
			close(started)
			<-release
			panic("boom")
		})
	}()
	<-started

	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- s.generatePreviewOnce("panic-key", func() error { return nil })
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)

	if p := <-leadPanicked; p == nil {
		t.Fatal("panic from fn was swallowed")
	}
	if err := <-waiterDone; err == nil {
		t.Fatal("waiter must get a non-nil error when fn panics")
	}

	// Ключ освобождён после паники: следующий вызов работает.
	if err := s.generatePreviewOnce("panic-key", func() error { return nil }); err != nil {
		t.Fatalf("call after panic: %v", err)
	}
}

func TestPreviewAtomicWrite(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm not found")
	}
	f := newFlow(t)
	sourcePath := scalar[string](t, f.testStack, `SELECT source_path AS v FROM score WHERE id = #{id}`, db.P("id", f.job.ID))
	url := f.path + "/preview/1"

	assertJPEG(t, f.h.request(t, "GET", url, f.owner, "", nil))

	dir := filepath.Dir(sourcePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "preview-") {
			t.Fatalf("leftover temp preview file: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "preview_p1.jpg")); err != nil {
		t.Fatalf("final preview missing: %v", err)
	}

	// Повторный запрос той же страницы отдаётся из кэша.
	assertJPEG(t, f.h.request(t, "GET", url, f.owner, "", nil))
}
