package ml

import (
	"math/rand"
	"testing"
)

func TestAugGray(t *testing.T) {
	w, h := 64, 64
	src := make([]uint8, w*h)
	for i := range src {
		src[i] = 128
	}

	rng := rand.New(rand.NewSource(42))
	out := AugGray(src, w, h, rng)

	if len(out) != len(src) {
		t.Errorf("length mismatch: got %d, want %d", len(out), len(src))
	}
	// Check that some values changed
	same := 0
	for i := range src {
		if out[i] == src[i] {
			same++
		}
	}
	if same == len(src) {
		t.Error("AugGray produced identical output (no augmentation)")
	}
}

func TestAugLabel(t *testing.T) {
	w, h := 64, 64
	src := make([]uint8, w*h)
	// Set a 10×10 square in the middle
	for y := 27; y < 37; y++ {
		for x := 27; x < 37; x++ {
			src[y*w+x] = 255
		}
	}

	rng := rand.New(rand.NewSource(42))
	out := AugLabel(src, w, h, rng)

	if len(out) != len(src) {
		t.Errorf("length mismatch: got %d, want %d", len(out), len(src))
	}
}

func TestAugCompose(t *testing.T) {
	w, h := 128, 128
	img := make([]uint8, w*h)
	label := make([]uint8, w*h)

	rng := rand.New(rand.NewSource(42))
	result := AugCompose(img, label, w, h, rng)

	if len(result.Image) != w*h {
		t.Errorf("image length: got %d, want %d", len(result.Image), w*h)
	}
	if len(result.Label) != w*h {
		t.Errorf("label length: got %d, want %d", len(result.Label), w*h)
	}
}

func TestMorphOps(t *testing.T) {
	w, h := 32, 32
	src := make([]bool, w*h)
	// Set a cross pattern
	for x := 10; x < 22; x++ {
		src[16*w+x] = true
		src[x*w+16] = true
	}

	rng := rand.New(rand.NewSource(42))
	result := AugCompose(nil, funcToUint8(src, w, h), w, h, rng)
	_ = result

	// Morph operations should not panic
	dilated := MorphDilate(src, w, h, 3)
	if len(dilated) != w*h {
		t.Errorf("dilate length: got %d", len(dilated))
	}

	eroded := MorphErode(src, w, h, 3)
	if len(eroded) != w*h {
		t.Errorf("erode length: got %d", len(eroded))
	}

	opened := MorphOpen(src, w, h, 3)
	if len(opened) != w*h {
		t.Errorf("open length: got %d", len(opened))
	}

	closed := MorphClose(src, w, h, 3)
	if len(closed) != w*h {
		t.Errorf("close length: got %d", len(closed))
	}
}

func TestAugBlur(t *testing.T) {
	w, h := 32, 32
	src := make([]uint8, w*h)
	for i := range src {
		src[i] = uint8(i % 256)
	}

	rng := rand.New(rand.NewSource(42))
	out := AugBlur(src, w, h, rng)
	if len(out) != len(src) {
		t.Errorf("blur length mismatch")
	}
}

func TestAugNoise(t *testing.T) {
	w, h := 32, 32
	src := make([]uint8, w*h)
	for i := range src {
		src[i] = 128
	}

	rng := rand.New(rand.NewSource(42))
	out := AugNoise(src, w, h, rng)
	if len(out) != len(src) {
		t.Errorf("noise length mismatch")
	}
}

func TestAugRotate(t *testing.T) {
	w, h := 32, 32
	src := make([]uint8, w*h)
	for i := range src {
		src[i] = 255
	}

	rng := rand.New(rand.NewSource(42))
	out := AugRotate(src, w, h, rng)
	if len(out) != len(src) {
		t.Errorf("rotate length mismatch")
	}
}

func TestSynthParams(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	params := DefaultSynthParams(rng)

	if params.StaffLines < 0.1 || params.StaffLines > 0.3 {
		t.Errorf("StaffLines out of range: %f", params.StaffLines)
	}
	if params.BarLines < 0.3 || params.BarLines > 0.8 {
		t.Errorf("BarLines out of range: %f", params.BarLines)
	}
	if params.StaffSpacing < 1.0 || params.StaffSpacing > 12.0 {
		t.Errorf("StaffSpacing out of range: %f", params.StaffSpacing)
	}
	if params.Resolution < 0.5 || params.Resolution > 1.0 {
		t.Errorf("Resolution out of range: %f", params.Resolution)
	}
}

// Helper: bool → uint8
func funcToUint8(bm []bool, w, h int) []uint8 {
	out := make([]uint8, w*h)
	for i, v := range bm {
		if v {
			out[i] = 255
		}
	}
	return out
}
