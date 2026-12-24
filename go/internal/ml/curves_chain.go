package ml

import (
	"math"
	"sort"
)

func meanGE(xs []int, thresh int) float64 {
	if len(xs) == 0 {
		return 0
	}
	cnt := 0
	for _, v := range xs {
		if v >= thresh {
			cnt++
		}
	}
	return float64(cnt) / float64(len(xs))
}

// ------------------------------------------------------------------ _chain

type chainResult struct{ Cx, Cy []float64 }

// chainFrags — curves._chain: склеивает дугообразные (не straight) фрагменты в цепочки по
// близости концов (с «мостиком» через разрыв, скрытый линией стана, если чернила между
// кусками сплошные); возвращает собранные цепочки и отдельно прямые фрагменты (lines) для
// последующей пар-склейки в клинья.
func chainFrags(frags []fragment, ink *GridB) ([]chainResult, []fragment) {
	sorted := append([]fragment(nil), frags...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Cx[0] < sorted[j].Cx[0] })
	used := make([]bool, len(sorted))
	var chains []chainResult
	for i := range sorted {
		if used[i] || sorted[i].Stub {
			continue
		}
		if sorted[i].Straight {
			// крутая половина дуги выглядит «прямой»; в цепочку берём её, только если есть вторая половина
			partner := false
			for j := range sorted {
				if j != i && !used[j] && apexBridge(sorted[i].Cx, sorted[i].Cy, sorted[j], ink) {
					partner = true
					break
				}
			}
			if !partner {
				continue
			}
		}
		used[i] = true
		cx := append([]float64(nil), sorted[i].Cx...)
		cy := append([]float64(nil), sorted[i].Cy...)
		grow := true
		for grow {
			grow = false
			bestJ := -1
			bestD := math.MaxFloat64
			for j := range sorted {
				if used[j] {
					continue
				}
				g := sorted[j]
				dxv := g.Cx[0] - cx[len(cx)-1]
				bridged := false
				if ink != nil && dxv > 2.5*IL && dxv <= 7*IL && math.Abs(g.Cy[0]-cy[len(cy)-1]) < 1.5*IL {
					nSteps := int(dxv)
					if nSteps >= 1 {
						hitCount := 0
						for s := 0; s < nSteps; s++ {
							var tt float64
							if nSteps > 1 {
								tt = float64(s) / float64(nSteps-1)
							}
							xcoord := cx[len(cx)-1] + (g.Cx[0]-cx[len(cx)-1])*tt
							ycoord := cy[len(cy)-1] + (g.Cy[0]-cy[len(cy)-1])*tt
							if inkAnyRows(ink, roundI(ycoord)-2, roundI(ycoord)+2, int(xcoord)) {
								hitCount++
							}
						}
						bridged = float64(hitCount)/float64(nSteps) > 0.95
					}
				}
				apex := !bridged && ink != nil && apexBridge(cx, cy, g, ink)
				if apex {
					bridged = true
				}
				if g.Stub && !apex {
					continue
				}
				if (dxv >= -0.3*IL && dxv <= 2.5*IL) || bridged {
					k := len(cx)
					if k > ILI {
						k = ILI
					}
					idx := len(cx) - k
					denom := cx[len(cx)-1] - cx[idx]
					if denom < 1 {
						denom = 1
					}
					sl := (cy[len(cy)-1] - cy[idx]) / denom
					pred := cy[len(cy)-1] + sl*(g.Cx[0]-cx[len(cx)-1])
					d := math.Abs(g.Cy[0] - pred)
					if (d < 0.5*IL || bridged) && d < bestD {
						bestD = d
						bestJ = j
					}
				}
			}
			if bestJ >= 0 {
				g := sorted[bestJ]
				used[bestJ] = true
				lastX := cx[len(cx)-1]
				for idx, gx := range g.Cx {
					if gx > lastX {
						cx = append(cx, gx)
						cy = append(cy, g.Cy[idx])
					}
				}
				grow = true
			}
		}
		chains = append(chains, chainResult{Cx: cx, Cy: cy})
	}
	var lines []fragment
	for i, f := range sorted {
		if f.Straight && !f.Stub && !used[i] {
			lines = append(lines, f)
		}
	}
	return chains, lines
}

func inkAnyRows(ink *GridB, y0, y1, x int) bool {
	if x < 0 || x >= ink.W {
		return false
	}
	for y := y0; y <= y1; y++ {
		if y >= 0 && y < ink.H && ink.At(y, x) {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ вспомогательные проверки

// onInkLines — curves._on_ink_lines: большинство точек цепочки сидит на длинной прямой
// горизонтальной полосе чернил (линия стана/леджера, где бы она реально ни проходила).
func onInkLines(cx, cy []float64, ink *GridB, share float64) bool {
	H, W := ink.H, ink.W
	hits, total := 0, 0
	for i := 0; i < len(cx); i += 3 {
		total++
		x, y := int(cx[i]), roundI(cy[i])
		a, b := maxI(0, x-ILI), minI(W, x+ILI)
		if y < 1 || y >= H-1 || b-a <= ILI {
			continue
		}
		cnt := 0
		for xx := a; xx < b; xx++ {
			if ink.At(y-1, xx) || ink.At(y, xx) || ink.At(y+1, xx) {
				cnt++
			}
		}
		if float64(cnt)/float64(b-a) > 0.95 {
			hits++
		}
	}
	return float64(hits) >= share*float64(total)
}

// tieLike — curves._tie_like: дуга от конца одной головки до начала другой той же высоты
// (даже если она жмётся к линии стана) — это завязка (tie), не лига.
func tieLike(cx, cy []float64, heads []*Obj) bool {
	x0, y0 := cx[0], cy[0]
	x1, y1 := cx[len(cx)-1], cy[len(cy)-1]
	var aHeads, bHeads []*Obj
	for _, h := range heads {
		if h.X1-0.6*IL <= x0 && x0 <= h.X1+2.0*IL && math.Abs(y0-h.Cy) < 2.0*IL {
			aHeads = append(aHeads, h)
		}
		if h.X0-2.0*IL <= x1 && x1 <= h.X0+0.6*IL && math.Abs(y1-h.Cy) < 2.0*IL {
			bHeads = append(bHeads, h)
		}
	}
	for _, ha := range aHeads {
		for _, hb := range bHeads {
			if math.Abs(ha.Pitch-hb.Pitch) < 0.5 && hb.X0 > ha.X1 {
				return true
			}
		}
	}
	return false
}

// onLineGrid — curves._on_line_grid: большинство точек цепочки сидит на позициях линий
// стана (включая леджеры) ближайшего стана.
func onLineGrid(cx, cy []float64, staves []*MLStaff) bool {
	xm, ym := npMedianFloats(cx), npMedianFloats(cy)
	var st *MLStaff
	bestD := math.MaxFloat64
	for _, s := range staves {
		d := math.Abs((s.LineY(0, xm)+s.LineY(4, xm))/2 - ym)
		if d < bestD {
			bestD = d
			st = s
		}
	}
	if st == nil {
		return false
	}
	hits := 0
	for i := range cx {
		x, y := cx[i], cy[i]
		top := st.LineY(0, x)
		gap := (st.LineY(4, x) - top) / 4
		tt := (y - top) / gap
		r := roundF(tt)
		if math.Abs(tt-r) < 0.2 && r >= -4 && r <= 8 {
			hits++
		}
	}
	return float64(hits) >= 0.75*float64(len(cx))
}

// apexBridge — склейка двух половин одной дуги, разорванной у вершины: лига, идущая вплотную к линии стана,
// теряет при вычитании линий полосу ±2 px, и «восходящая» и «нисходящая» половины остаются отдельными
// фрагментами (линейная экстраполяция хвоста их не соединяет: вершина между ними). Условие: хвост цепочки
// и голова фрагмента идут навстречу (один растёт, другой падает), разрыв короче 2.5 интервала, а в колонках
// разрыва есть чернильный пробег толще линии стана (≥ 3 px при линии в 2) (вершина дуги слилась с линией).
func apexBridge(cx, cy []float64, g fragment, ink *GridB) bool {
	n := len(cx)
	dxv := g.Cx[0] - cx[n-1]
	if n < 6 || len(g.Cx) < 4 || dxv < 0.3*IL || dxv > 2.5*IL || math.Abs(g.Cy[0]-cy[n-1]) > 1.0*IL {
		return false
	}
	kt := minI(n, 8)
	kh := minI(len(g.Cx), 6)
	tail := (cy[n-1] - cy[n-kt]) / math.Max(1, cx[n-1]-cx[n-kt])
	head := (g.Cy[kh-1] - g.Cy[0]) / math.Max(1, g.Cx[kh-1]-g.Cx[0])
	if tail*head >= 0 || math.Abs(tail) < 0.05 || math.Abs(head) < 0.05 {
		return false
	}
	apexAbove := tail < 0 // y убывает к вершине: дуга выгнута вверх
	yTop := math.Min(cy[n-1], g.Cy[0])
	yBot := math.Max(cy[n-1], g.Cy[0])
	hit, total := 0, 0
	for x := int(cx[n-1]) + 1; x < int(g.Cx[0]); x++ {
		total++
		var ya, yb int
		if apexAbove {
			ya, yb = int(yTop-1.2*IL), int(yTop+0.5*IL)
		} else {
			ya, yb = int(yBot-0.5*IL), int(yBot+1.2*IL)
		}
		best, run := 0, 0
		for y := maxI(0, ya); y <= yb && y < ink.H; y++ {
			if ink.At(y, x) {
				run++
				if run > best {
					best = run
				}
			} else {
				run = 0
			}
		}
		if best >= 3 { // линия стана даёт пробег 2 px; третья строка — уже край дуги
			hit++
		}
	}
	return total > 0 && float64(hit)/float64(total) >= 0.7
}

// farFromStaffLines — не менее 90% точек штриха дальше minD от каждой из пяти линий всех станов.
func farFromStaffLines(f fragment, staves []*MLStaff, minD float64) bool {
	far := 0
	for i := range f.Cx {
		ok := true
		for _, st := range staves {
			for k := 0; k < 5; k++ {
				if math.Abs(st.LineY(k, f.Cx[i])-f.Cy[i]) < minD {
					ok = false
					break
				}
			}
			if !ok {
				break
			}
		}
		if ok {
			far++
		}
	}
	return len(f.Cx) > 0 && float64(far)/float64(len(f.Cx)) >= 0.9
}
