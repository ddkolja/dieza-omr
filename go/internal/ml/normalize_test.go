package ml

import (
	"math"
	"testing"
)

func TestResizeIdentityAndDownscale(t *testing.T) {
	w, h := 40, 30
	src := make([]uint8, w*h)
	for i := range src {
		src[i] = uint8(i * 7 % 256)
	}
	same := ResizeBilinear(src, w, h, w, h)
	for i := range src {
		if same[i] != src[i] {
			t.Fatalf("identity resize changed pixel %d", i)
		}
	}
	// уменьшение вдвое: чередующиеся чёрные/белые столбцы усредняются (сглаживание), а не берётся один из них
	chk := make([]uint8, 40*10)
	for y := 0; y < 10; y++ {
		for x := 0; x < 40; x++ {
			if x%2 == 0 {
				chk[y*40+x] = 255
			}
		}
	}
	half := ResizeBilinear(chk, 40, 10, 20, 10)
	for _, v := range half[:20] {
		if v < 100 || v > 160 {
			t.Fatalf("downscale must average, got %d", v)
		}
	}
}

func TestNormalizePageScalesInterlineTo20(t *testing.T) {
	// страница с интерлайном 18: после нормализации измеренный интерлайн ≈ 20
	g := NewGridB(2400, 900)
	drawStaff(g, 300, 18, 200, 2200, 0)
	gray := make([]uint8, len(g.Pix))
	for i, v := range g.Pix {
		gray[i] = 255
		if v {
			gray[i] = 0
		}
	}
	il := EstimateInterline(gray, 2400, 900)
	if math.Abs(il-18) > 0.6 {
		t.Fatalf("estimate %.2f, want ≈18", il)
	}
	out, nw, nh, f, _ := NormalizePage(gray, 2400, 900)
	if math.Abs(f-20/il) > 1e-9 || nw != int(2400*f) || nh != int(900*f) {
		t.Fatalf("size %dx%d f=%.4f", nw, nh, f)
	}
	if il2 := EstimateInterline(out, nw, nh); math.Abs(il2-20) > 0.8 {
		t.Fatalf("after normalize interline %.2f, want ≈20", il2)
	}
}
