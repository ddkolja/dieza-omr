package worker

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dieza-omr/internal/db"
)

type stubWorkerDB struct {
	dequeueCalls atomic.Int32
	onDequeue    func(call int32) (*db.Run, error)
	completed    []string
}

func (s *stubWorkerDB) RepointScoreSource(_ context.Context, _, _ string) error { return nil }
func (s *stubWorkerDB) DequeueRun(_ context.Context, _ string) (*db.Run, error) {
	n := s.dequeueCalls.Add(1)
	if s.onDequeue != nil {
		return s.onDequeue(n)
	}
	return nil, db.ErrNotFound
}
func (s *stubWorkerDB) GetScoreSource(_ context.Context, _ string) (*db.ScoreSource, error) {
	return nil, db.ErrNotFound
}
func (s *stubWorkerDB) GetRunOverrides(_ context.Context, _ int64) (*db.Overrides, error) {
	return nil, nil
}
func (s *stubWorkerDB) SetRunPassport(_ context.Context, _ int64, _ string) error { return nil }
func (s *stubWorkerDB) SetRunProgress(_ context.Context, _ int64, _ int) error    { return nil }
func (s *stubWorkerDB) SavePageStatus(_ context.Context, _ db.PageStatus) error   { return nil }
func (s *stubWorkerDB) AddExport(_ context.Context, _ int64, _, _, _ string) error {
	return nil
}
func (s *stubWorkerDB) CompleteRun(_ context.Context, _ int64, status string, _ *string) error {
	s.completed = append(s.completed, status)
	return nil
}
func (s *stubWorkerDB) FillScorePassport(_ context.Context, _, _, _, _ string) error { return nil }
func (s *stubWorkerDB) GetScoreAuthors(_ context.Context, _ string) (*string, *string, error) {
	return nil, nil, nil
}

func TestWorkerRunGracefulShutdown(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	ctx, cancel := context.WithCancel(context.Background())
	stub := &stubWorkerDB{
		onDequeue: func(n int32) (*db.Run, error) {
			if n == 1 {
				cancel()
			}
			return nil, db.ErrNotFound
		},
	}
	w := &Worker{db: stub, workerID: "worker-graceful-1", storagePath: t.TempDir()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("worker did not stop promptly on context cancellation")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, `"worker_id":"worker-graceful-1"`) || !strings.Contains(logs, `"worker stopping"`) {
		t.Fatalf("expected structured slog with worker_id and stopping message, got %s", logs)
	}
}

func TestProcessImageLogsStructuredFieldsAndHonorsContext(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "page.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	stub := &stubWorkerDB{}
	w := &Worker{db: stub, workerID: "worker-ctx-1", storagePath: dir}

	// Cancel right before ML inference via pre-canceled context? Wait:
	// pre-canceled ctx stops at the page loop check; to also exercise slog run_id/page,
	// we test normalizeInterline logging and pre-canceled loop exit.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = w.processImage(ctx, 42, "score-uuid", imgPath, "Test", []int{1}, dir)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("processImage err = %v, want context.Canceled", err)
	}
	if len(stub.completed) != 1 || stub.completed[0] != "error" {
		t.Fatalf("completed statuses = %v, want [error]", stub.completed)
	}

	w.normalizeInterline(42, 3, make([]uint8, 64*64), 64, 64)
	logs := logBuf.String()
	for _, want := range []string{`"worker_id":"worker-ctx-1"`, `"run_id":42`, `"page":3`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected %s in slog output, got %s", want, logs)
		}
	}
}
