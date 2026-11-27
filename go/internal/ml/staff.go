package ml

import (
	"math"
	"sort"
)

// StaffLine — стан как две прямые (top/bot), как dict в find_staves.
type StaffLine struct {
	Xmin, Xmax int
	TopA, TopB float64
	BotA, BotB float64
}

func (s *StaffLine) Top(x float64) float64 { return s.TopA*x + s.TopB }
func (s *StaffLine) Bot(x float64) float64 { return s.BotA*x + s.BotB }

// FindStaves — перенос engine_pre/barlines.py:find_staves(A, win=240). Окнами шириной win (шаг win/2)
// ищет пять равноотстоящих линий, объединяет находки по вертикали (меньше 40 px), оставляет станы минимум
// из трёх окон и проводит прямые верх/низ по центрам окон (наименьшие квадраты, как np.polyfit степени 1).
func FindStaves(A *GridB, win int) []*StaffLine {
	H, W := A.H, A.W
	type hit struct{ xc, top, bot int }
	var hits []hit
	prof := make([]float64, H)
	for x0 := 0; x0 < W-win; x0 += win / 2 {
		for y := 0; y < H; y++ {
			cnt := 0
			row := A.Pix[y*W+x0 : y*W+x0+win]
			for _, v := range row {
				if v {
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
			mn, mx, sum := 1<<30, -1<<30, 0
			for j := 0; j < 4; j++ {
				d := pk[i+j+1] - pk[i+j]
				if d < mn {
					mn = d
				}
				if d > mx {
					mx = d
				}
				sum += d
			}
			tol := 0.25 * float64(sum) / 4
			if tol < 4 {
				tol = 4
			}
			if mn >= 12 && mx <= 40 && float64(mx-mn) <= tol {
				hits = append(hits, hit{x0 + win/2, pk[i], pk[i+4]})
				i += 5
			} else {
				i++
			}
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].top < hits[b].top })
	var staves [][]hit
	for _, h := range hits {
		placed := false
		for si, s := range staves {
			tops := make([]float64, len(s))
			for k, v := range s {
				tops[k] = float64(v.top)
			}
			if math.Abs(MedianF(tops)-float64(h.top)) < 40 {
				staves[si] = append(staves[si], h)
				placed = true
				break
			}
		}
		if !placed {
			staves = append(staves, []hit{h})
		}
	}
	var out []*StaffLine
	for _, s := range staves {
		if len(s) < 3 {
			continue
		}
		xs := make([]float64, len(s))
		tops := make([]float64, len(s))
		bots := make([]float64, len(s))
		xmin, xmax := s[0].xc, s[0].xc
		for k, h := range s {
			xs[k], tops[k], bots[k] = float64(h.xc), float64(h.top), float64(h.bot)
			if h.xc < xmin {
				xmin = h.xc
			}
			if h.xc > xmax {
				xmax = h.xc
			}
		}
		ta, tb := lsq(xs, tops)
		ba, bb := lsq(xs, bots)
		out = append(out, &StaffLine{Xmin: xmin - 120, Xmax: xmax + 120, TopA: ta, TopB: tb, BotA: ba, BotB: bb})
	}
	sort.SliceStable(out, func(a, b int) bool {
		return out[a].Top(float64(out[a].Xmin+300)) < out[b].Top(float64(out[b].Xmin+300))
	})
	return out
}

// lsq — прямая y = a*x + b методом наименьших квадратов (как np.polyfit(x, y, 1)).
func lsq(xs, ys []float64) (a, b float64) {
	n := float64(len(xs))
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

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}
func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
func max(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxSlice(vals []float64) float64 {
	m := vals[0]
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}

// DebugFindStaves — отладка: возвращает raw hits без кластеризации.
func DebugFindStaves(A *GridB, win int) []struct{ Xc, Top, Bot int } {
	H, W := A.H, A.W
	var hits []struct{ Xc, Top, Bot int }

	for x0 := 0; x0+win <= W; x0 += win / 2 {
		prof := make([]float64, H)
		for y := 0; y < H; y++ {
			cnt := 0
			for x := x0; x < x0+win; x++ {
				if A.At(y, x) {
					cnt++
				}
			}
			prof[y] = float64(cnt) / float64(win)
		}

		var pk []int
		for y := 1; y < H-1; y++ {
			if prof[y] >= 0.02 && prof[y] >= prof[y-1] && prof[y] >= prof[y+1] {
				if len(pk) > 0 && y-pk[len(pk)-1] < 6 {
					if prof[y] > prof[pk[len(pk)-1]] {
						pk[len(pk)-1] = y
					}
				} else {
					pk = append(pk, y)
				}
			}
		}

		for i := 0; i+4 < len(pk); i++ {
			d := make([]int, 4)
			for j := 0; j < 4; j++ {
				d[j] = pk[i+j+1] - pk[i+j]
			}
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
			thr := max(4.0, 0.25*float64(sum)/4)
			if mn >= 12 && mx <= 40 && float64(mx-mn) <= thr {
				hits = append(hits, struct{ Xc, Top, Bot int }{x0 + win/2, pk[i], pk[i+4]})
			}
		}
	}
	return hits
}

// DebugStavesFrom — отладка: станы из U-Net классов (ClassStaff+Ledger).
func DebugStavesFrom(cls *Grid8, _ []uint8) []*StaffLine {
	mask := NewGridB(cls.W, cls.H)
	for i, v := range cls.Pix {
		if v == ClassStaff || v == ClassLedger {
			mask.Pix[i] = true
		}
	}
	return FindStaves(mask, 240)
}
