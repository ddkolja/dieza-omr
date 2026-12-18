package ml

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type fakeTilePredictor struct {
	calls  atomic.Int32
	onCall func(call int32)
}

func (f *fakeTilePredictor) Predict(_ []float32, h, w, nClasses int) ([]float32, error) {
	n := f.calls.Add(1)
	if f.onCall != nil {
		f.onCall(n)
	}
	return make([]float32, nClasses*h*w), nil
}

func TestPredictTilesCancellationBetweenTiles(t *testing.T) {
	// 1500x1500 produces multiple 768x768 tiles (3x3 = 9 tiles).
	w, h := 1500, 1500
	gray := make([]uint8, w*h) // all zeros -> all tiles are dark (non-blank)

	ctx, cancel := context.WithCancel(context.Background())
	pred := &fakeTilePredictor{
		onCall: func(n int32) {
			if n == 1 {
				cancel()
			}
		},
	}

	_, _, err := predictTilesWithWorkers(ctx, pred, gray, h, w, 2)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := pred.calls.Load(); got >= 9 {
		t.Fatalf("expected early stop on cancellation, ran %d/9 tiles", got)
	}
}

func TestPredictONNXPreCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := PredictONNX(ctx, make([]uint8, 64*64), 64, 64)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestCloseWhenUninitializedIsSafe(t *testing.T) {
	if err := Close(); err != nil {
		t.Fatalf("Close when uninitialized: %v", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestResolveModelPathAndCheckModelAvailable(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "test.onnx")
	if err := os.WriteFile(model, []byte("onnx"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMR_MODEL_PATH", model)
	if got := ResolveModelPath(); got != model {
		t.Fatalf("ResolveModelPath = %q, want %q", got, model)
	}
	if err := CheckModelAvailable(); err != nil {
		t.Fatalf("CheckModelAvailable: %v", err)
	}

	missing := filepath.Join(dir, "missing.onnx")
	t.Setenv("OMR_MODEL_PATH", missing)
	if err := CheckModelAvailable(); err == nil {
		t.Fatal("CheckModelAvailable must fail when model does not exist")
	}
}
