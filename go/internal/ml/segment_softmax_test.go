package ml

import (
	"math"
	"testing"
)

// naiveSoftmax — независимый эталон softmax вдоль каналов [C,N] на float64.
func naiveSoftmax(logits []float32, c, n int) []float64 {
	out := make([]float64, c*n)
	for i := 0; i < n; i++ {
		mx := math.Inf(-1)
		for cc := 0; cc < c; cc++ {
			if v := float64(logits[cc*n+i]); v > mx {
				mx = v
			}
		}
		var sum float64
		for cc := 0; cc < c; cc++ {
			e := math.Exp(float64(logits[cc*n+i]) - mx)
			out[cc*n+i] = e
			sum += e
		}
		for cc := 0; cc < c; cc++ {
			out[cc*n+i] /= sum
		}
	}
	return out
}

func TestSoftmaxInPlaceMatchesAlloc(t *testing.T) {
	c, n := 3, 17
	src := make([]float32, c*n)
	for i := range src {
		src[i] = float32(math.Sin(float64(i)*0.37)) * 3
	}
	want := naiveSoftmax(src, c, n)
	buf := append([]float32(nil), src...)
	softmaxChannelsInPlace(buf, c, n)
	for i := range want {
		if math.IsNaN(float64(buf[i])) || math.IsInf(float64(buf[i]), 0) {
			t.Fatalf("index %d: non-finite %v", i, buf[i])
		}
		if math.Abs(float64(buf[i])-want[i]) > 1e-6 {
			t.Fatalf("index %d: in-place %v != naive %v", i, buf[i], want[i])
		}
	}
	// Сумма по каналам в каждом пикселе = 1 ± 1e-5.
	for i := 0; i < n; i++ {
		var sum float64
		for cc := 0; cc < c; cc++ {
			sum += float64(buf[cc*n+i])
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Fatalf("pixel %d: sum=%v, want 1", i, sum)
		}
	}
}

func TestSoftmaxInPlaceExtremeLogits(t *testing.T) {
	c, n := 4, 9
	buf := make([]float32, c*n)
	for i := 0; i < n; i++ {
		buf[0*n+i] = 1000
		buf[1*n+i] = -1000
		buf[2*n+i] = 1000
		buf[3*n+i] = -1000
		if i%2 == 0 {
			buf[0*n+i], buf[1*n+i] = -1000, 1000
		}
	}
	want := naiveSoftmax(buf, c, n)
	softmaxChannelsInPlace(buf, c, n)
	for i, v := range buf {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			t.Fatalf("index %d: non-finite %v", i, v)
		}
		if math.Abs(f-want[i]) > 1e-6 {
			t.Fatalf("index %d: in-place %v != naive %v", i, v, want[i])
		}
	}
	for i := 0; i < n; i++ {
		var sum float64
		for cc := 0; cc < c; cc++ {
			sum += float64(buf[cc*n+i])
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Fatalf("pixel %d: sum=%v, want 1", i, sum)
		}
	}
}

func TestSoftmaxChannelsPreserved(t *testing.T) {
	c, n := 3, 11
	src := make([]float32, c*n)
	for i := range src {
		src[i] = float32(math.Cos(float64(i)*0.53)) * 2.5
	}
	orig := append([]float32(nil), src...)
	got := softmaxChannels(src, c, n)
	for i := range src {
		if src[i] != orig[i] {
			t.Fatalf("softmaxChannels mutated input at %d: %v != %v", i, src[i], orig[i])
		}
	}
	want := naiveSoftmax(orig, c, n)
	if len(got) != c*n {
		t.Fatalf("len=%d, want %d", len(got), c*n)
	}
	for i := range want {
		if math.Abs(float64(got[i])-want[i]) > 1e-6 {
			t.Fatalf("index %d: softmaxChannels %v != naive %v", i, got[i], want[i])
		}
	}
}

// refTilePatch — эталон, воспроизводящий старую логику `PredictONNX`:
// страница паддится до целых тайлов значением 255 (float32), затем берётся
// подматрица, нормализуется делением на 255.0; тёмные — v < 128.
func refTilePatch(gray []uint8, h, w, y, x, hT, wT int) ([]float32, int) {
	padH, padW := h, w
	if y+hT > padH {
		padH = y + hT
	}
	if x+wT > padW {
		padW = x + wT
	}
	pad := make([]float32, padH*padW)
	for py := 0; py < padH; py++ {
		for px := 0; px < padW; px++ {
			v := float32(255)
			if py < h && px < w {
				v = float32(gray[py*w+px])
			}
			pad[py*padW+px] = v
		}
	}
	patch := make([]float32, hT*wT)
	dark := 0
	for yy := 0; yy < hT; yy++ {
		for xx := 0; xx < wT; xx++ {
			v := pad[(y+yy)*padW+(x+xx)]
			patch[yy*wT+xx] = v / 255.0
			if v < 128 {
				dark++
			}
		}
	}
	return patch, dark
}

func TestTilePatchMatchesPaddedLayout(t *testing.T) {
	h, w := 3, 5
	gray := []uint8{0, 10, 127, 128, 255, 5, 200, 40, 250, 1, 90, 130, 129, 60, 2}
	if len(gray) != h*w {
		t.Fatalf("gray len=%d, want %d", len(gray), h*w)
	}
	cases := []struct {
		name         string
		y, x, hT, wT int
	}{
		{"inside", 0, 0, 3, 5},
		{"inside-sub", 1, 2, 2, 3},
		{"right-overflow", 0, 3, 3, 6},
		{"bottom-overflow", 2, 0, 4, 5},
		{"padding-only-y", 4, 0, 2, 3},
		{"non-square-both", 1, 2, 4, 7},
	}
	for _, tc := range cases {
		got, dark := tilePatch(gray, h, w, tc.y, tc.x, tc.hT, tc.wT)
		want, wantDark := refTilePatch(gray, h, w, tc.y, tc.x, tc.hT, tc.wT)
		if len(got) != len(want) {
			t.Fatalf("%s: len=%d, want %d", tc.name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: index %d: got %v, want %v", tc.name, i, got[i], want[i])
			}
		}
		if dark != wantDark {
			t.Fatalf("%s: dark=%d, want %d", tc.name, dark, wantDark)
		}
	}
}
