package ml

import (
	"math"
	"sort"
)

// Перенос engine_pre/barlines.py: ремонт тактовых черт, которые Audiveris/сегментатор не
// видит внутри стана. Хоровые издания часто рисуют тактовую черту только *между* станами
// системы (Mensurstrich) или рваной/пунктирной линией; внутри стана она слабая или
// отсутствует. Repair ищет вертикальный (сплошной или рваный) штрих, пересекающий разрыв
// между соседними станами, и перерисовывает его сплошной чертой через оба стана целиком.
//
// Работает на исходном (нескейленном) сером изображении ДО сегментации, собственным,
// упрощённым (без ML) поиском станов — как barlines.py find_staves(win=240): скользящими
// окнами ширины win с line-fit на наклон. Это НЕ тот же алгоритм, что ml.FindStaves
// (symbols.go/StavesFrom, работающий на классах U-Net и уже разошедшийся с Python ради
// устойчивости к шуму) — здесь нужен именно оконный alгоритм оригинала, применяемый к
// чистому порогу чернил, без всякой разметки.

// repairStaffLine — стан как две наклонные прямые (verbatim barlines.py find_staves dict).
type repairStaffLine struct {
	xmin, xmax int
	topA, topB float64
	botA, botB float64
}

func (s *repairStaffLine) top(x float64) float64 { return s.topA*x + s.topB }
func (s *repairStaffLine) bot(x float64) float64 { return s.botA*x + s.botB }

func repairInkAt(ink *GridB, y, x int) bool {
	if y < 0 || y >= ink.H || x < 0 || x >= ink.W {
		return false
	}
	return ink.At(y, x)
}

// findStavesWindowed — barlines.py find_staves(A, win=240).
func findStavesWindowed(ink *GridB, win int) []*repairStaffLine {
	H, W := ink.H, ink.W
	type hit struct{ xc, top, bot int }
	var hits []hit
	for x0 := 0; x0 < W-win; x0 += win / 2 {
		prof := make([]float64, H)
		for y := 0; y < H; y++ {
			cnt := 0
			for x := x0; x < x0+win; x++ {
				if repairInkAt(ink, y, x) {
					cnt++
				}
			}
			prof[y] = float64(cnt) / float64(win)
		}
		var pk []int
		for y := 1; y < H-1; y++ {
			if prof[y] >= 0.5 && prof[y] >= prof[y-1] && prof[y] >= prof[y+1] {
				if n := len(pk); n > 0 && y-pk[n-1] < 6 {
					if prof[y] > prof[pk[n-1]] {
						pk[n-1] = y
					}
				} else {
					pk = append(pk, y)
				}
			}
		}
		i := 0
		for i+4 < len(pk) {
			d := [4]int{pk[i+1] - pk[i], pk[i+2] - pk[i+1], pk[i+3] - pk[i+2], pk[i+4] - pk[i+3]}
			mn, mx, sum := d[0], d[0], 0
			for _, v := range d {
				if v < mn {
					mn = v
				}
				if v > mx {
					mx = v
				}
				sum += v
			}
			mean := float64(sum) / 4
			thr := 4.0
			if 0.25*mean > thr {
				thr = 0.25 * mean
			}
			if mn >= 12 && mx <= 40 && float64(mx-mn) <= thr {
				hits = append(hits, hit{x0 + win/2, pk[i], pk[i+4]})
				i += 5
			} else {
				i++
			}
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].top < hits[b].top })
	var groups [][]hit
	for _, h := range hits {
		placed := false
		for gi := range groups {
			tops := make([]float64, len(groups[gi]))
			for i, g := range groups[gi] {
				tops[i] = float64(g.top)
			}
			if math.Abs(MedianF(tops)-float64(h.top)) < 40 {
				groups[gi] = append(groups[gi], h)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []hit{h})
		}
	}
	var out []*repairStaffLine
	for _, g := range groups {
		if len(g) < 3 {
			continue
		}
		var xs, tops, bots []float64
		xmn, xmx := g[0].xc, g[0].xc
		for _, h := range g {
			xs = append(xs, float64(h.xc))
			tops = append(tops, float64(h.top))
			bots = append(bots, float64(h.bot))
			if h.xc < xmn {
				xmn = h.xc
			}
			if h.xc > xmx {
				xmx = h.xc
			}
		}
		a1, b1 := polyfit1(xs, tops)
		a2, b2 := polyfit1(xs, bots)
		out = append(out, &repairStaffLine{xmin: xmn - 120, xmax: xmx + 120, topA: a1, topB: b1, botA: a2, botB: b2})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].top(float64(out[i].xmin)+300) < out[j].top(float64(out[j].xmin)+300)
	})
	return out
}

// polyfit1 — np.polyfit(xs, ys, 1): обычная МНК-прямая y = a*x + b.
func polyfit1(xs, ys []float64) (a, b float64) {
	n := float64(len(xs))
	if n == 0 {
		return 0, 0
	}
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
	}
	det := n*sxx - sx*sx
	if det == 0 {
		return 0, sy / n
	}
	a = (n*sxy - sx*sy) / det
	b = (sy - a*sx) / n
	return
}

func floorDivInt(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// barGap — gap_barlines.groups entry: (x центра группы, число столбцов группы).
type barGap struct {
	x, n int
}

// gapBarlines — barlines.py gap_barlines: x-позиции вертикальных штрихов (сплошных или
// рваных — >=min_cov покрытия, максимальная дыра <=max_hole доли высоты разрыва),
// пересекающих разрыв между станами up и lo.
func gapBarlines(ink *GridB, up, lo *repairStaffLine, W int, minCov, maxHole float64) []barGap {
	x0 := maxI(up.xmin, lo.xmin) + 60
	x1 := minI(minI(up.xmax, lo.xmax), W-2)
	var xs []int
	for x := x0; x < x1; x++ {
		g0 := int(up.bot(float64(x))) + 4
		g1 := int(lo.top(float64(x))) - 4
		h := g1 - g0
		if h < 40 || h > 600 {
			continue
		}
		var trueIdx []int
		for y := 0; y < h; y++ {
			yy := g0 + y
			if repairInkAt(ink, yy, x-1) || repairInkAt(ink, yy, x) || repairInkAt(ink, yy, x+1) {
				trueIdx = append(trueIdx, y)
			}
		}
		cov := float64(len(trueIdx)) / float64(h)
		if cov < minCov {
			continue
		}
		maxHoleVal := 0
		prev := 0
		for _, ix := range trueIdx {
			if d := ix - prev; d > maxHoleVal {
				maxHoleVal = d
			}
			prev = ix
		}
		if d := h - prev; d > maxHoleVal {
			maxHoleVal = d
		}
		if float64(maxHoleVal) > maxHole*float64(h) {
			continue
		}
		xs = append(xs, x)
	}
	var groups [][]int
	for _, x := range xs {
		if n := len(groups); n > 0 && x-groups[n-1][len(groups[n-1])-1] <= 4 {
			groups[n-1] = append(groups[n-1], x)
		} else {
			groups = append(groups, []int{x})
		}
	}
	var out []barGap
	for _, g := range groups {
		if len(g) <= 12 {
			out = append(out, barGap{(g[0] + g[len(g)-1]) / 2, len(g)})
		}
	}
	return out
}

// BarlineFix — одна тактовая черта, найденная и перерисованная в разрыве между станами
// (barlines.py repair: report['barlines'] entry).
type BarlineFix struct {
	X, Y0, Y1 int
}

// RepairReport — barlines.py repair: (staves=len(staves), barlines=report).
type RepairReport struct {
	Staves   int
	Barlines []BarlineFix
}

// RepairBarlines — barlines.py repair(gray, threshold=128, width=3): возвращает новый
// срез пикселей (исходный не меняется) с перерисованными тактовыми чертами и отчёт о
// найденных позициях (в тех же координатах исходного изображения — вызывающая сторона
// сама учитывает дальнейший масштаб, если он есть).
func RepairBarlines(gray []uint8, w, h int) ([]uint8, RepairReport) {
	return repairBarlines(gray, w, h, 128, 3)
}

func repairBarlines(gray []uint8, w, h int, threshold uint8, width int) ([]uint8, RepairReport) {
	ink := NewGridB(w, h)
	for i, v := range gray {
		ink.Pix[i] = v < threshold
	}
	staves := findStavesWindowed(ink, 240)
	out := append([]uint8{}, gray...)
	var report []BarlineFix
	for i := 0; i+1 < len(staves); i++ {
		up, lo := staves[i], staves[i+1]
		xm := floorDivInt(maxI(up.xmin, lo.xmin)+minI(up.xmax, lo.xmax), 2)
		gap := lo.top(float64(xm)) - up.bot(float64(xm))
		if gap <= 0 {
			continue
		}
		bars := gapBarlines(ink, up, lo, w, 0.6, 0.18)
		for _, bg := range bars {
			x, wd := bg.x, bg.n
			y0 := int(math.RoundToEven(up.top(float64(x))))
			y1 := int(math.RoundToEven(lo.bot(float64(x))))
			xa := x - width/2
			xb := xa + maxI(width, wd)
			for y := y0; y <= y1; y++ {
				if y < 0 || y >= h {
					continue
				}
				for xx := xa; xx < xb; xx++ {
					if xx < 0 || xx >= w {
						continue
					}
					out[y*w+xx] = 0
				}
			}
			report = append(report, BarlineFix{X: x, Y0: y0, Y1: y1})
		}
	}
	return out, RepairReport{Staves: len(staves), Barlines: report}
}
