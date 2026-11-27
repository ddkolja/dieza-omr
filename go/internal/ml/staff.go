package ml

// StaffLine — стан как две прямые (top/bot), как dict в find_staves.
type StaffLine struct {
	Xmin, Xmax int
	TopA, TopB float64
	BotA, BotB float64
}

func (s *StaffLine) Top(x float64) float64 { return s.TopA*x + s.TopB }
func (s *StaffLine) Bot(x float64) float64 { return s.BotA*x + s.BotB }

// FindStaves — стан = 5 последовательных пиков row-профиля с равным шагом (интерлайн).
// Профиль строится по маске ClassStaff+ClassLedger на всю ширину: линии стана дают
// большую долю чёрного, чем текст/лирыки. Грубая ±50px-кластеризация отбрасывается:
// она цепляла шумовые пики и сливала соседние станы в один.
func FindStaves(A *GridB, _ int) []*StaffLine {
	H, W := A.H, A.W
	prof := make([]float64, H)
	for y := 0; y < H; y++ {
		cnt := 0
		for x := 0; x < W; x++ {
			if A.At(y, x) {
				cnt++
			}
		}
		prof[y] = float64(cnt) / float64(W)
	}

	// Пики: строка чернее соседей. Порог 0.25 — только настоящие линии (текст < 0.1).
	const thr = 0.25
	var peaks []int
	for y := 1; y < H-1; y++ {
		if prof[y] >= thr && prof[y] >= prof[y-1] && prof[y] >= prof[y+1] {
			if len(peaks) > 0 && y-peaks[len(peaks)-1] < 4 {
				if prof[y] > prof[peaks[len(peaks)-1]] {
					peaks[len(peaks)-1] = y
				}
			} else {
				peaks = append(peaks, y)
			}
		}
	}

	// Стан: 5 пиков с шагом 6..18 px (интерлайн), пролёт 24..72 px.
	var out []*StaffLine
	i := 0
	for i+4 < len(peaks) {
		ok := true
		for j := 0; j < 4; j++ {
			d := peaks[i+j+1] - peaks[i+j]
			if d < 6 || d > 18 {
				ok = false
				break
			}
		}
		if ok {
			top, bot := peaks[i], peaks[i+4]
			span := bot - top
			if span >= 24 && span <= 72 {
				out = append(out, &StaffLine{Xmin: 0, Xmax: W - 1,
					TopA: 0, TopB: float64(top), BotA: 0, BotB: float64(bot)})
				i += 5
				continue
			}
		}
		i++
	}

	// Уточнение линий: по 10 x-срезам ищем реальный пик в окрестности оценки и
	// подгоняем прямую y = a*x + b (скан может быть наклонён).
	for _, s := range out {
		topPts := refineLinePts(A, s.TopB, W)
		botPts := refineLinePts(A, s.BotB, W)
		s.TopA, s.TopB = linfit(topPts)
		s.BotA, s.BotB = linfit(botPts)
	}

	// Сортировка по top
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Top(0) < out[j-1].Top(0); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// refineLinePts — 10 точек реального положения линии около оценки y0.
func refineLinePts(A *GridB, y0 float64, W int) [][2]int {
	var pts [][2]int
	for k := 0; k < 10; k++ {
		x := (W - 1) * k / 9
		best, bestCnt := int(y0), -1
		y0i := int(y0)
		for dy := -14; dy <= 14; dy++ {
			y := y0i + dy
			if y < 0 || y >= A.H {
				continue
			}
			cnt := 0
			for dx := -3; dx <= 3; dx++ {
				xx := x + dx
				if xx >= 0 && xx < W && A.At(y, xx) {
					cnt++
				}
			}
			if cnt > bestCnt {
				bestCnt, best = cnt, y
			}
		}
		pts = append(pts, [2]int{x, best})
	}
	return pts
}

// linfit — least squares: y = a*x + b.
func linfit(pts [][2]int) (a, b float64) {
	n := float64(len(pts))
	if n == 0 {
		return 0, 0
	}
	sx, sy, sxx, sxy := 0.0, 0.0, 0.0, 0.0
	for _, p := range pts {
		x, y := float64(p[0]), float64(p[1])
		sx += x
		sy += y
		sxx += x * x
		sxy += x * y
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
