package ml

import (
	"context"
	"errors"
	"math"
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

// classByTile отвечает классом 1 на тайлах с белым левым верхним пикселем и классом 2 на остальных.
type classByTile struct{ logit float32 }

func (c classByTile) Predict(tile []float32, h, w, nClasses int) ([]float32, error) {
	out := make([]float32, nClasses*h*w)
	cl := 2
	if tile[0] > 0.5 {
		cl = 1
	}
	for i := 0; i < h*w; i++ {
		out[cl*h*w+i] = c.logit
	}
	return out, nil
}

func TestHannWindowShape(t *testing.T) {
	for _, n := range []int{1, 2, 5, 768} {
		for _, v := range blendHann.weights1D(n) {
			if math.IsNaN(v) || v < 0 || v > 1 {
				t.Fatalf("weights1D(%d) содержит %v", n, v)
			}
		}
	}
	win := blendHann.window(5, 5)
	if win[0] != hannFloor || win[12] != 1 {
		t.Fatalf("угол = %v, центр = %v; want %v и 1", win[0], win[12], hannFloor)
	}
	for _, v := range blendMean.window(3, 4) {
		if v != 1 {
			t.Fatalf("среднее: вес %v, want 1", v)
		}
	}
}

func TestTileBlendFromEnv(t *testing.T) {
	for env, want := range map[string]tileBlend{"": blendMean, "mean": blendMean, "hann": blendHann} {
		t.Setenv("OMR_TILE_BLEND", env)
		if got := tileBlendFromEnv(); got != want {
			t.Errorf("OMR_TILE_BLEND=%q: %v, want %v", env, got, want)
		}
	}
}

func TestHannKeepsProbabilitiesAtPageCorner(t *testing.T) {
	// Угол страницы накрыт одним тайлом с весом hannFloor: вероятность головы не должна гаснуть.
	const h, w = 768, 768
	for _, blend := range []tileBlend{blendMean, blendHann} {
		cls, head, err := predictTilesBlended(context.Background(), headEverywhere{}, make([]uint8, h*w), h, w, 1, blend)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []int{0, w - 1, h*w - 1, h * w / 2} {
			if cls[p] != ClassHeadBlack || head[p] < 0.99 {
				t.Errorf("blend %d, пиксель %d: класс %d, вероятность %v", blend, p, cls[p], head[p])
			}
		}
	}
}

type headEverywhere struct{}

func (headEverywhere) Predict(_ []float32, h, w, nClasses int) ([]float32, error) {
	out := make([]float32, nClasses*h*w)
	for i := 0; i < h*w; i++ {
		out[ClassHeadBlack*h*w+i] = 20
	}
	return out, nil
}

func TestHannPrefersTileCentreInOverlap(t *testing.T) {
	// Два тайла: x = 0..767 и 640..1407. Левый уверен в классе 1 чуть сильнее,
	// но у x = 760 он почти на краю — с окном Ханна побеждает правый.
	const h, w = 768, 1408
	gray := make([]uint8, h*w)
	gray[0] = 255 // метка левого тайла
	cls, _, err := predictTilesBlended(context.Background(), classByTile{logit: 5}, gray, h, w, 1, blendHann)
	if err != nil {
		t.Fatal(err)
	}
	row := h / 2 * w
	if cls[row+650] != 1 || cls[row+760] != 2 {
		t.Fatalf("x=650: класс %d, x=760: класс %d; want 1 и 2", cls[row+650], cls[row+760])
	}
}

func TestHannBlankTileDoesNotOverrideNeighbour(t *testing.T) {
	// Правый тайл пустой, но в зоне перекрытия ближе к центру левого решает левый.
	const h, w = 768, 1408
	gray := make([]uint8, h*w)
	for i := range gray {
		if i%w >= 640 {
			gray[i] = 255
		}
	}
	cls, _, err := predictTilesBlended(context.Background(), headEverywhere{}, gray, h, w, 1, blendHann)
	if err != nil {
		t.Fatal(err)
	}
	row := h / 2 * w
	if cls[row+650] != ClassHeadBlack || cls[row+760] != 0 {
		t.Fatalf("x=650: класс %d, x=760: класс %d", cls[row+650], cls[row+760])
	}
}
