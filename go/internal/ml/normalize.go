package ml

import (
	"math"
	"sort"
)

// Перенос dieza_ml/infer.py: estimate_interline и normalize_page.

// EstimateInterline — infer.estimate_interline: медиана (низ−верх)/4 по станам, найденным find_staves
// на чернилах (gray < 128). 0, если станов нет.
func EstimateInterline(gray []uint8, w, h int) float64 {
	ink := NewGridB(w, h)
	for i, v := range gray {
		ink.Pix[i] = v < 128
	}
	staves := FindStaves(ink, 240)
	if len(staves) == 0 {
		return 0
	}
	ils := make([]float64, len(staves))
	for i, s := range staves {
		x := float64(s.Xmin+s.Xmax) / 2
		ils[i] = (s.Bot(x) - s.Top(x)) / 4
	}
	sort.Float64s(ils)
	n := len(ils)
	if n%2 == 1 {
		return ils[n/2]
	}
	return (ils[n/2-1] + ils[n/2]) / 2
}

// ResizeBilinear — PIL Image.resize(..., BILINEAR): треугольный фильтр, при уменьшении с растяжкой опоры
// (сглаживание), сначала по горизонтали, затем по вертикали, промежуточный результат округляется до uint8.
func ResizeBilinear(src []uint8, w, h, nw, nh int) []uint8 {
	type coeffs struct {
		min int
		k   []float64
	}
	build := func(in, out int) []coeffs {
		scale := float64(in) / float64(out)
		fs := math.Max(scale, 1)
		support := 1.0 * fs
		cs := make([]coeffs, out)
		for xx := 0; xx < out; xx++ {
			center := (float64(xx) + 0.5) * scale
			xmin := int(center - support + 0.5)
			if xmin < 0 {
				xmin = 0
			}
			xmax := int(center + support + 0.5)
			if xmax > in {
				xmax = in
			}
			k := make([]float64, xmax-xmin)
			sum := 0.0
			for x := range k {
				d := (float64(x+xmin) - center + 0.5) / fs
				v := 0.0
				if d < 0 {
					d = -d
				}
				if d < 1 {
					v = 1 - d
				}
				k[x] = v
				sum += v
			}
			if sum != 0 {
				for x := range k {
					k[x] /= sum
				}
			}
			cs[xx] = coeffs{xmin, k}
		}
		return cs
	}
	clip := func(v float64) uint8 {
		v = math.Floor(v + 0.5)
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	hc := build(w, nw)
	tmp := make([]uint8, nw*h)
	for y := 0; y < h; y++ {
		row := src[y*w : y*w+w]
		for xx, c := range hc {
			v := 0.0
			for i, kv := range c.k {
				v += kv * float64(row[c.min+i])
			}
			tmp[y*nw+xx] = clip(v)
		}
	}
	vc := build(h, nh)
	out := make([]uint8, nw*nh)
	for yy, c := range vc {
		for x := 0; x < nw; x++ {
			v := 0.0
			for i, kv := range c.k {
				v += kv * float64(tmp[(c.min+i)*nw+x])
			}
			out[yy*nw+x] = clip(v)
		}
	}
	return out
}

// NormalizePage — infer.normalize_page: масштабирует страницу так, чтобы межлинейка стала TargetIL.
// Возвращает изображение, его размеры и коэффициент (1, если станов не нашлось).
func NormalizePage(gray []uint8, w, h int) (out []uint8, nw, nh int, f float64, il float64) {
	il = EstimateInterline(gray, w, h)
	if il <= 0 {
		return gray, w, h, 1, 0
	}
	f = TargetIL / il
	nw, nh = int(float64(w)*f), int(float64(h)*f)
	if nw < 1 || nh < 1 {
		return gray, w, h, 1, il
	}
	return ResizeBilinear(gray, w, h, nw, nh), nw, nh, f, il
}
