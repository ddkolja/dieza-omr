// Package omr — распознавание нотной страницы: от картинки к символам.
package omr

import "image"

// Bin — бинарная картинка страницы: true = чернила.
type Bin struct {
	W, H int
	Pix  []bool
}

func (b *Bin) At(x, y int) bool {
	if x < 0 || y < 0 || x >= b.W || y >= b.H {
		return false
	}
	return b.Pix[y*b.W+x]
}

// Gray переводит любую картинку в 8-битные серые пиксели.
func Gray(img image.Image) (pix []uint8, w, h int) {
	r := img.Bounds()
	w, h = r.Dx(), r.Dy()
	pix = make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cr, cg, cb, _ := img.At(r.Min.X+x, r.Min.Y+y).RGBA()
			pix[y*w+x] = uint8((299*cr + 587*cg + 114*cb) / 1000 >> 8)
		}
	}
	return
}

// Binarize — локальный порог по среднему и разбросу в окне (метод Саувола).
// Окно берётся как win пикселей; для страниц 300 dpi подходит 51.
func Binarize(gray []uint8, w, h, win int) *Bin {
	sum := make([]float64, (w+1)*(h+1))
	sq := make([]float64, (w+1)*(h+1))
	for y := 0; y < h; y++ {
		var rs, rq float64
		for x := 0; x < w; x++ {
			v := float64(gray[y*w+x])
			rs += v
			rq += v * v
			sum[(y+1)*(w+1)+x+1] = sum[y*(w+1)+x+1] + rs
			sq[(y+1)*(w+1)+x+1] = sq[y*(w+1)+x+1] + rq
		}
	}
	out := &Bin{W: w, H: h, Pix: make([]bool, w*h)}
	half := win / 2
	const k, rng = 0.2, 128.0
	for y := 0; y < h; y++ {
		y0, y1 := max(0, y-half), min(h, y+half+1)
		for x := 0; x < w; x++ {
			x0, x1 := max(0, x-half), min(w, x+half+1)
			n := float64((x1 - x0) * (y1 - y0))
			s := sum[y1*(w+1)+x1] - sum[y0*(w+1)+x1] - sum[y1*(w+1)+x0] + sum[y0*(w+1)+x0]
			q := sq[y1*(w+1)+x1] - sq[y0*(w+1)+x1] - sq[y1*(w+1)+x0] + sq[y0*(w+1)+x0]
			mean := s / n
			vr := q/n - mean*mean
			if vr < 0 {
				vr = 0
			}
			std := sqrt(vr)
			thr := mean * (1 + k*(std/rng-1))
			// защита «почти белый ровный участок — не чернила» не нужна: сам порог
			// Сауволы уже отсекает белый фон, а отсечка по среднему окна убивала
			// тонкие одиночные линии (тактовые, штили) на чистом белом поле
			out.Pix[y*w+x] = float64(gray[y*w+x]) < thr
		}
	}
	return out
}

func sqrt(v float64) float64 {
	if v <= 0 {
		return 0
	}
	z := v
	for i := 0; i < 30; i++ {
		z = 0.5 * (z + v/z)
	}
	return z
}
