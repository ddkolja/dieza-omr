package ml

import (
	"fmt"
	"math"
	"sort"
)

// Перенос dieza_ml/curves.py: лиги/связки/ties, найденные по остаточным чернилам (сеть не
// знает отдельного класса для них) — find_curves, attach_curves, close_open_slurs.
// text_boxes (lyrics.py, не перенесён) не учитываются при построении маски — тот же
// deferred-паттерн, что и для остальных ещё не перенесённых модулей плана; как только
// lyrics.py перейдёт на Go, сюда нужно добавить блокировку по его текстовым рамкам.
// Клинья (hairpins) находятся и прикрепляются в res.Directions так же, как в Python
// (res['directions']), но вывод в MusicXML (Measure.Dirs) ещё не подключён — это задача
// 6/9 плана (marks.py), которая подключает тот же res['directions'] для подписей.

// Slur — дуга лиги/завязки: концы (x0,y0)-(x1,y1) и направление дуги (above=выгнута вверх).
type Slur struct {
	X0, Y0, X1, Y1 float64
	Above          bool
}

// Hairpin — клин crescendo/diminuendo.
type Hairpin struct {
	X0, X1, Y float64
	Kind      string // "crescendo" | "diminuendo"
}

// Direction — направление MusicXML с привязкой по x (res['directions'][sid] в Python).
type Direction struct {
	X   float64
	XML string
}

// OpenSlurRef — незакрытая лига на конец системы: (sid, k-й стан системы, placement).
type OpenSlurRef struct {
	System int
	K      int
	Plc    string
}

// fragment — прямая или дугообразная цепочка точек (curves.py: элемент _fragments/_chain).
type fragment struct {
	Cx, Cy   []float64
	Straight bool
	Slope    float64
	Stub     bool // короткий обрубок: не начинает цепочку, присоединяется только через apexBridge
}

// ------------------------------------------------------------------ curve_mask

// curveMask — curves.curve_mask: остаточные чернила без головок/штилей/флагов/тактовых
// черт/акциденций/пауз/леджеров, без линий стана (по месту, не по модельному классу — сеть
// размечает их непоследовательно), без зоны бимов, без заголовочных глифов и головок нот.
func curveMask(gray, cls *Grid8, res *Result) *GridB {
	W, H := gray.W, gray.H
	ink := NewGridB(W, H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 150
	}
	excl := Isin(cls, []uint8{ClassHeadBlack, ClassHeadHalf, ClassHeadWhole, ClassStem, ClassBarline,
		ClassDot, ClassFlag, ClassLedger, ClassSharp, ClassFlat, ClassNatural,
		ClassRestLong, ClassRestQuarter, ClassRestShort})
	cand := NewGridB(W, H)
	for i := range cand.Pix {
		cand.Pix[i] = ink.Pix[i] && !excl.Pix[i]
	}

	n8 := res.Staves
	if len(n8) > 8 {
		n8 = n8[:8]
	}
	var runs []int
	var offs []float64
	for _, st := range n8 {
		xEnd := int(float64(st.Right) - IL)
		for x := int(float64(st.Left) + IL); x < xEnd; x += 7 {
			for k := 0; k < 5; k++ {
				y := roundI(st.LineY(k, float64(x)))
				if y >= 3 && y < H-3 && x >= 0 && x < W && ink.At(y, x) {
					a, b := y, y
					for a > 0 && ink.At(a-1, x) && float64(y-a) < IL {
						a--
					}
					for b+1 < H && ink.At(b+1, x) && float64(b-y) < IL {
						b++
					}
					runs = append(runs, b-a+1)
					offs = append(offs, float64(a+b)/2-st.LineY(k, float64(x)))
				}
			}
		}
	}
	lim := 4
	if len(runs) > 0 {
		lim = int(npMedianInts(runs))
	}
	off := 0
	if len(offs) > 0 {
		off = int(npMedianFloats(offs))
	}

	for _, st := range res.Staves {
		xStart := maxI(0, st.Left-ILI)
		xEnd := minI(W, st.Right+ILI)
		for x := xStart; x < xEnd; x++ {
			for k := 0; k < 5; k++ {
				y := roundI(st.LineY(k, float64(x))) + off
				y0c, y1c := maxI(0, y-2), minI(H, y+3)
				for yy := y0c; yy < y1c; yy++ {
					cand.Pix[yy*W+x] = false
				}
				var ys []int
				for yy := y - 3; yy <= y+3; yy++ {
					if yy >= 0 && yy < H && ink.At(yy, x) {
						ys = append(ys, yy)
					}
				}
				if len(ys) == 0 {
					continue
				}
				best := ys[0]
				for _, yy := range ys[1:] {
					if absI(yy-y) < absI(best-y) {
						best = yy
					}
				}
				a, b := best, best
				for a > 0 && ink.At(a-1, x) && b-a+1 <= lim {
					a--
				}
				for b+1 < H && ink.At(b+1, x) && b-a+1 <= lim {
					b++
				}
				if b-a+1 <= lim && math.Abs(float64(a+b)/2-float64(y)) < 1 {
					for yy := a; yy <= b; yy++ {
						cand.Pix[yy*W+x] = false
					}
				}
			}
		}
	}

	if res.BeamValid != nil {
		dilated := dilateBox(res.BeamValid, 2)
		for i := range cand.Pix {
			if dilated.Pix[i] {
				cand.Pix[i] = false
			}
		}
	}

	block := NewGridB(W, H)
	lefts := map[int]int{}
	for _, st := range res.Staves {
		lefts[st.ID] = st.Left
	}
	blockGlyphs := func(m map[int][]*Obj, heightCheck bool) {
		for sid, lst := range m {
			for _, o := range lst {
				if o.X0 > float64(lefts[sid])+14*IL {
					continue
				}
				if heightCheck && o.H < 2*IL {
					continue
				}
				y0b, y1b := maxI(0, int(o.Y0)-2), minI(H, int(o.Y1)+2)
				x0b, x1b := maxI(0, int(o.X0)-2), minI(W, int(o.X1)+2)
				for yy := y0b; yy < y1b; yy++ {
					for xx := x0b; xx < x1b; xx++ {
						block.Pix[yy*W+xx] = true
					}
				}
			}
		}
	}
	blockGlyphs(res.Timesig, false)
	blockGlyphs(res.Clefs, true)
	blockGlyphs(res.Keys, false)
	for _, lst := range res.Chords {
		for _, c := range lst {
			for _, h := range c.Heads {
				y0b, y1b := maxI(0, int(h.Y0)), minI(H, int(h.Y1))
				x0b, x1b := maxI(0, int(h.X0)), minI(W, int(h.X1))
				for yy := y0b; yy < y1b; yy++ {
					for xx := x0b; xx < x1b; xx++ {
						block.Pix[yy*W+xx] = true
					}
				}
			}
		}
	}
	for i := range cand.Pix {
		if block.Pix[i] {
			cand.Pix[i] = false
		}
	}

	return Closing(Closing(cand, 4, 0), 4, 1) // мостик через пересечения линий стана/штилей
}

// dilateBox — квадратная дилатация радиуса r (curves._dilate): разделима на дилатацию по
// вертикали, затем по горизонтали (объединение совпадает с полным (2r+1)x(2r+1) окном).
func dilateBox(m *GridB, r int) *GridB {
	k := 2*r + 1
	a := run1d(m, k, 0, false)
	return run1d(a, k, 1, false)
}

// ------------------------------------------------------------------ _tracks

type trackFrag struct{ cx, cy []float64 }

// tracksOf — curves._tracks: разбивает высокий компонент на тонкие штрихи по
// пер-колоночным пробегам, связанным с ближайшим пробегом предыдущей колонки.
func tracksOf(sub *GridB, subW, subH, x0, y0 int) []trackFrag {
	type trk struct {
		cols  map[int][2]int
		lastX int
		lastY float64
	}
	var tracks []*trk
	for i := 0; i < subW; i++ {
		var runs [][2]int
		inRun := false
		start := 0
		for y := 0; y <= subH; y++ {
			v := y < subH && sub.At(y, i)
			if v && !inRun {
				inRun = true
				start = y
			}
			if !v && inRun {
				runs = append(runs, [2]int{start, y})
				inRun = false
			}
		}
		for _, r := range runs {
			ra, rb := r[0], r[1]
			if float64(rb-ra) > 0.5*IL {
				continue // вертикальный штрих (остаток штиля/черты)
			}
			yc := float64(ra+rb) / 2
			var best *trk
			bestD := math.MaxFloat64
			for _, t := range tracks {
				if i-t.lastX <= 3 && math.Abs(t.lastY-yc) <= 3 {
					d := math.Abs(t.lastY - yc)
					if d < bestD {
						bestD = d
						best = t
					}
				}
			}
			if best != nil {
				best.cols[i] = [2]int{ra, rb}
				best.lastX, best.lastY = i, yc
			} else {
				tracks = append(tracks, &trk{cols: map[int][2]int{i: {ra, rb}}, lastX: i, lastY: yc})
			}
		}
	}
	var out []trackFrag
	for _, t := range tracks {
		var xs []int
		for x := range t.cols {
			xs = append(xs, x)
		}
		sort.Ints(xs)
		if len(xs) == 0 || float64(xs[len(xs)-1]-xs[0]) < 0.8*IL {
			continue
		}
		cx := make([]float64, len(xs))
		cy := make([]float64, len(xs))
		for i, x := range xs {
			rr := t.cols[x]
			cx[i] = float64(x + x0)
			cy[i] = float64(rr[0]+rr[1]-1)/2 + float64(y0)
		}
		out = append(out, trackFrag{cx: cx, cy: cy})
	}
	return out
}

// subComponentMask — lab[y0:y1+1, x0:x1+1] == k в numpy-стиле (клипуется по границам
// массива вместо паники); y0/x0/y1/x1 — уже эксклюзивные границы компонента из Components.
func subComponentMask(lab []int32, W, H, y0, x0, y1, x1 int, k int32) (*GridB, int, int) {
	yEnd := minI(H, y1+1)
	xEnd := minI(W, x1+1)
	h, w := yEnd-y0, xEnd-x0
	if h <= 0 || w <= 0 {
		return NewGridB(0, 0), 0, 0
	}
	m := NewGridB(w, h)
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			if lab[(y0+yy)*W+(x0+xx)] == k {
				m.Pix[yy*w+xx] = true
			}
		}
	}
	return m, w, h
}

// ------------------------------------------------------------------ _fragments

// fragments — curves._fragments: компоненты маски -> дугообразные/прямые цепочки точек
// (slur-кандидаты и прямые отрезки для последующей пар-склейки в клинья) + клинья,
// нарисованные одним цельным компонентом (острый угол, разошедшиеся штрихи у раскрытого
// конца). w,h здесь воспроизводят буквальную арифметику curves.py (x1-x0+1, y1-y0+1 при уже
// эксклюзивных x1/y1 из Components) — не "исправление", а точное повторение порога.
func fragments(M *GridB, res *Result) (out []fragment, hairpins []Hairpin) {
	cs, lab := Components(M)
	W, H := M.W, M.H
	for _, c := range cs {
		y0, x0, y1, x1, n, k := c.Y0, c.X0, c.Y1, c.X1, c.Cnt, int32(c.Label)
		w := x1 - x0 + 1
		h := y1 - y0 + 1
		stub := false
		if float64(w) < 0.8*IL || float64(n) < 0.6*IL {
			// обрубок дуги, у которой вершину съела очистка линий стана: живёт только как вторая половина apexBridge
			if float64(w) < 0.5*IL || float64(n) < 0.4*IL {
				continue
			}
			stub = true
		}
		// высокая компонента — это несколько линий, склеенных пересечениями; широкая (≥6 интервалов) и выше 2.4 —
		// клин, на который налегла лига (клин+лига дают одну компоненту): режем на штрихи так же, как высокие
		if float64(h) > 4*IL || (float64(w) >= 6*IL && float64(h) > 2.4*IL) {
			sub, subW, subH := subComponentMask(lab, W, H, y0, x0, y1, x1, k)
			for _, tr := range tracksOf(sub, subW, subH, x0, y0) {
				cx, cy := tr.cx, tr.cy
				m := len(cx)
				if m == 0 {
					continue
				}
				denom := cx[m-1] - cx[0]
				if denom < 1 {
					denom = 1
				}
				slope := (cy[m-1] - cy[0]) / denom
				maxResid := 0.0
				for i := range cx {
					r := math.Abs(cy[i] - (cy[0] + slope*(cx[i]-cx[0])))
					if r > maxResid {
						maxResid = r
					}
				}
				// длинный (≥ 12 интервалов) штрих с отклонением < 0.25 интервала — край клина, а не лига: лиге нужна стрелка
				// прогиба ≥ 0.25 интервала (см. FindCurves), поэтому такой штрих в цепочки лиг всё равно не попал бы
				longLine := cx[m-1]-cx[0] >= 12*IL && maxResid < 0.25*IL
				out = append(out, fragment{Cx: cx, Cy: cy, Straight: maxResid < 0.12*IL || longLine, Slope: slope})
			}
			continue
		}
		sub, subW, subH := subComponentMask(lab, W, H, y0, x0, y1, x1, k)
		if float64(w) >= 2.5*IL && float64(h) <= 2.4*IL {
			runsArr := make([]int, w)
			for i := 0; i < w; i++ {
				if i >= subW {
					continue
				}
				cnt := 0
				prev := false
				for yy := 0; yy < subH; yy++ {
					v := sub.At(yy, i)
					if v && !prev {
						cnt++
					}
					prev = v
				}
				runsArr[i] = cnt
			}
			q := w / 4
			if q < 1 {
				q = 1
			}
			l2 := meanGE(runsArr[:q], 2)
			r2 := meanGE(runsArr[len(runsArr)-q:], 2)
			if math.Max(l2, r2) > 0.7 && math.Min(l2, r2) < 0.2 && float64(h) >= 0.5*IL {
				kind := "crescendo"
				if l2 > r2 {
					kind = "diminuendo"
				}
				hairpins = append(hairpins, Hairpin{X0: float64(x0), X1: float64(x1), Y: float64(y0+y1) / 2, Kind: kind})
				continue
			}
		}
		colsMap := map[int][]int{}
		for yy := 0; yy < subH; yy++ {
			for xx := 0; xx < subW; xx++ {
				if sub.At(yy, xx) {
					colsMap[xx] = append(colsMap[xx], yy)
				}
			}
		}
		var xsLocal []int
		for xx := range colsMap {
			xsLocal = append(xsLocal, xx)
		}
		sort.Ints(xsLocal)
		if len(xsLocal) == 0 {
			continue
		}
		cx := make([]float64, len(xsLocal))
		cy := make([]float64, len(xsLocal))
		var thicks []float64
		for i, xx := range xsLocal {
			ysList := colsMap[xx]
			sum, mn, mx := 0, ysList[0], ysList[0]
			for _, yy := range ysList {
				sum += yy
				if yy < mn {
					mn = yy
				}
				if yy > mx {
					mx = yy
				}
			}
			cx[i] = float64(xx + x0)
			cy[i] = float64(sum)/float64(len(ysList)) + float64(y0)
			thicks = append(thicks, float64(mx-mn+1))
		}
		thick := npMedianFloats(thicks)
		if thick > 0.45*IL || float64(len(cx)) < 0.8*float64(w) {
			continue
		}
		m := len(cx)
		denom := cx[m-1] - cx[0]
		if denom < 1 {
			denom = 1
		}
		slope := (cy[m-1] - cy[0]) / denom
		maxResid := 0.0
		for i := range cx {
			r := math.Abs(cy[i] - (cy[0] + slope*(cx[i]-cx[0])))
			if r > maxResid {
				maxResid = r
			}
		}
		straight := maxResid < 0.12*IL
		var lineD []float64
		if len(res.Staves) > 0 {
			for i := 0; i < m; i += 4 {
				x, y := cx[i], cy[i]
				best := math.MaxFloat64
				for _, st := range res.Staves {
					for kk := 0; kk < 5; kk++ {
						d := math.Abs(st.LineY(kk, x) - y)
						if d < best {
							best = d
						}
					}
				}
				lineD = append(lineD, best)
			}
		} else {
			lineD = []float64{9}
		}
		cntBelow := 0
		for _, d := range lineD {
			if d < 0.2*IL {
				cntBelow++
			}
		}
		if float64(cntBelow)/float64(len(lineD)) > 0.6 {
			continue // остаток линии стана/леджера, не дуга
		}
		if straight && math.Abs(slope) < 0.03 {
			xm := (cx[0] + cx[m-1]) / 2
			meanCy := 0.0
			for _, v := range cy {
				meanCy += v
			}
			meanCy /= float64(m)
			nearLine := false
			for _, st := range res.Staves {
				for kk := 0; kk < 5; kk++ {
					if math.Abs(st.LineY(kk, xm)-meanCy) < 0.35*IL {
						nearLine = true
						break
					}
				}
				if nearLine {
					break
				}
			}
			if nearLine || float64(w) < 3*IL {
				continue
			}
		}
		out = append(out, fragment{Cx: cx, Cy: cy, Straight: straight, Slope: slope, Stub: stub})
	}
	return out, hairpins
}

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

// quadFit — МНК-подгонка параболы y=a*t^2+b*t+c через нормальные уравнения (3x3, метод
// Гаусса с выбором ведущего элемента). Приближение к numpy.linalg.lstsq (SVD): для хорошо
// обусловленной системы (t в [0,1], разные узлы) совпадает в пределах погрешности double —
// используется только как порог качества дуги (fit > fit_max), не как точное значение.
func quadFit(t, y []float64) (a, b, c float64) {
	var S0, S1, S2, S3, S4, Sy0, Sy1, Sy2 float64
	S0 = float64(len(t))
	for i := range t {
		ti := t[i]
		t2 := ti * ti
		S1 += ti
		S2 += t2
		S3 += t2 * ti
		S4 += t2 * t2
		Sy0 += y[i]
		Sy1 += ti * y[i]
		Sy2 += t2 * y[i]
	}
	m := [3][4]float64{
		{S4, S3, S2, Sy2},
		{S3, S2, S1, Sy1},
		{S2, S1, S0, Sy0},
	}
	for col := 0; col < 3; col++ {
		piv := col
		for r := col + 1; r < 3; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		m[col], m[piv] = m[piv], m[col]
		if m[col][col] == 0 {
			continue
		}
		for r := 0; r < 3; r++ {
			if r == col {
				continue
			}
			factor := m[r][col] / m[col][col]
			for cc := col; cc < 4; cc++ {
				m[r][cc] -= factor * m[col][cc]
			}
		}
	}
	if m[0][0] != 0 {
		a = m[0][3] / m[0][0]
	}
	if m[1][1] != 0 {
		b = m[1][3] / m[1][1]
	}
	if m[2][2] != 0 {
		c = m[2][3] / m[2][2]
	}
	return
}

func npMedianInts(vals []int) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]int(nil), vals...)
	sort.Ints(s)
	n := len(s)
	if n%2 == 1 {
		return float64(s[n/2])
	}
	return float64(s[n/2-1]+s[n/2]) / 2
}

func npMedianFloats(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// ------------------------------------------------------------------ find_curves

// FindCurves — curves.find_curves: -> slurs, hairpins.
func FindCurves(gray, cls *Grid8, res *Result) (slurs []Slur, hairpins []Hairpin) {
	M := curveMask(gray, cls, res)
	frags, hpFromFrags := fragments(M, res)
	ink := NewGridB(gray.W, gray.H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 150
	}
	chains, lines := chainFrags(frags, ink)
	var heads []*Obj
	for _, lst := range res.Chords {
		for _, c := range lst {
			heads = append(heads, c.Heads...)
		}
	}

	var dbgChains [][2][]float64
	for _, ch := range chains {
		cx, cy := ch.Cx, ch.Cy
		n := len(cx)
		if n == 0 {
			continue
		}
		w := cx[n-1] - cx[0]
		edge := false
		for _, st := range res.Staves {
			if math.Min(math.Abs(cx[0]-float64(st.Left)), math.Abs(cx[n-1]-float64(st.Right))) < 2.5*IL {
				edge = true
				break
			}
		}
		thresh := 1.8
		if edge {
			thresh = 1.0
		}
		if w < thresh*IL {
			continue
		}
		denom := w
		if denom < 1 {
			denom = 1
		}
		dev := make([]float64, n)
		maxAbsDev, devIdx := -1.0, 0
		for i := range cx {
			chordY := cy[0] + (cy[n-1]-cy[0])*(cx[i]-cx[0])/denom
			dev[i] = cy[i] - chordY
			if math.Abs(dev[i]) > maxAbsDev {
				maxAbsDev = math.Abs(dev[i])
				devIdx = i
			}
		}
		sag := dev[devIdx]
		if math.Abs(sag) < 0.25*IL || math.Abs(sag) > 0.35*w+IL {
			continue
		}
		if w > 8*IL && math.Abs(sag) < 0.025*w {
			continue // длинная плоская цепочка вдоль стана: остаток линии, не дуга
		}
		tie := tieLike(cx, cy, heads)
		// дно лиги с плоским прогибом ≥ 0.45 интервала нередко совпадает с позицией линии стана — это ещё не остаток линии
		if (!tie && math.Abs(sag) < 0.45*IL && onLineGrid(cx, cy, res.Staves)) ||
			(!tie && onInkLines(cx, cy, ink, 0.7)) ||
			(!tie && w > 6*IL && math.Abs(sag) < 0.042*w && onInkLines(cx, cy, ink, 0.4)) {
			continue
		}
		t := make([]float64, n)
		for i := range cx {
			t[i] = (cx[i] - cx[0]) / denom
		}
		a2, b2, c2 := quadFit(t, cy)
		sumSq := 0.0
		for i := range t {
			d := (a2*t[i]*t[i] + b2*t[i] + c2) - cy[i]
			sumSq += d * d
		}
		fit := math.Sqrt(sumSq/float64(n)) / math.Abs(sag)
		peak := t[devIdx]
		edgeL := peak < 0.1
		if edgeL {
			edgeL = false
			for _, st := range res.Staves {
				if math.Abs(cx[0]-float64(st.Left)) < 2.5*IL {
					edgeL = true
					break
				}
			}
		}
		edgeR := peak > 0.9
		if edgeR {
			edgeR = false
			for _, st := range res.Staves {
				if math.Abs(cx[n-1]-float64(st.Right)) < 2.5*IL {
					edgeR = true
					break
				}
			}
		}
		fitMax := 0.12
		if math.Abs(sag) >= 1.0*IL {
			fitMax = 0.25
		}
		if (!(peak >= 0.1 && peak <= 0.9) && !(edgeL || edgeR)) || (fit > fitMax && w < 8*IL && !(edgeL || edgeR)) {
			continue
		}
		slurs = append(slurs, Slur{X0: cx[0], Y0: cy[0], X1: cx[n-1], Y1: cy[n-1], Above: sag < 0})
		dbgChains = append(dbgChains, [2][]float64{cx, cy})
	}
	dumpCurveOverlay(gray, dbgChains)

	hairpins = append(hairpins, hpFromFrags...)
	used := make([]bool, len(lines))
	for i := 0; i < len(lines); i++ {
		if used[i] {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if used[j] {
				continue
			}
			a, b := lines[i], lines[j]
			lo := math.Max(a.Cx[0], b.Cx[0])
			hi := math.Min(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1])
			span := math.Max(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1]) - math.Min(a.Cx[0], b.Cx[0])
			if hi-lo < 0.55*span || span < 2*IL {
				continue
			}
			ya := func(f fragment, x float64) float64 { return f.Cy[0] + f.Slope*(x-f.Cx[0]) }
			gl := math.Abs(ya(a, lo) - ya(b, lo))
			gr := math.Abs(ya(a, hi) - ya(b, hi))
			if math.Max(gl, gr) > 2.0*IL || math.Max(gl, gr) < 0.5*IL || math.Min(gl, gr) > 0.45*IL {
				continue
			}
			// «клин» на самом деле линия стана; штрих, идущий в стороне от линий стана (≥ 0.7 интервала), — край клина,
			// хотя почти горизонтальный штрих длиннее окна onInkLines и выглядит как линия
			if (onInkLines(a.Cx, a.Cy, ink, 0.7) && !farFromStaffLines(a, res.Staves, 0.7*IL)) ||
				(onInkLines(b.Cx, b.Cy, ink, 0.7) && !farFromStaffLines(b, res.Staves, 0.7*IL)) {
				continue
			}
			used[i], used[j] = true, true
			kind := "diminuendo"
			if gl < gr {
				kind = "crescendo"
			}
			hairpins = append(hairpins, Hairpin{
				X0: math.Min(a.Cx[0], b.Cx[0]), X1: math.Max(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1]),
				Y: (ya(a, lo) + ya(b, lo)) / 2, Kind: kind,
			})
			break
		}
	}
	// клинья живут у стана (над/под/между станами), не в заголовочной области страницы, и
	// не пересекают сами пять линий.
	var filtered []Hairpin
	for _, hp := range hairpins {
		xm := (hp.X0 + hp.X1) / 2
		near, inside := false, false
		for _, st := range res.Staves {
			if st.LineY(0, xm)-4.5*IL <= hp.Y && hp.Y <= st.LineY(4, xm)+4.5*IL {
				near = true
			}
			if st.LineY(0, xm)+0.3*IL < hp.Y && hp.Y < st.LineY(4, xm)-0.3*IL {
				inside = true
			}
		}
		if near && !inside {
			filtered = append(filtered, hp)
		}
	}
	return slurs, filtered
}

// ------------------------------------------------------------------ attach_curves

// twoVoiceStaff — curves._two_voice_staff: на стане достаточно пар (вверх/вниз рядом по x),
// чтобы считать его двухголосным.
func twoVoiceStaff(chords []*Chord) bool {
	var cs []*Chord
	for _, c := range chords {
		if c.Up != nil {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return false
	}
	pair := 0
	for _, c := range cs {
		for _, o := range cs {
			if *o.Up != *c.Up && math.Abs(o.X-c.X) < 1.3*IL {
				pair++
				break
			}
		}
	}
	return float64(pair)/float64(len(cs)) >= 0.15
}

// anchorY — curves._anchor: верхняя/нижняя головка аккорда, либо (если штиль торчит ещё
// дальше в сторону лиги) кончик штиля.
func anchorY(c *Chord, above bool) float64 {
	if above {
		y := c.Heads[0].Cy
		for _, h := range c.Heads[1:] {
			if h.Cy < y {
				y = h.Cy
			}
		}
		if c.Up != nil && *c.Up && c.Tip != nil && *c.Tip < y {
			return *c.Tip
		}
		return y
	}
	y := c.Heads[0].Cy
	for _, h := range c.Heads[1:] {
		if h.Cy > y {
			y = h.Cy
		}
	}
	if c.Up != nil && !*c.Up && c.Tip != nil && *c.Tip > y {
		return *c.Tip
	}
	return y
}

type slurEnd struct {
	sc    float64
	chord *Chord
	st    *MLStaff
}

// AttachCurves — curves.attach_curves (single=None: единственный путь вызова в
// продукте — single_k всегда вычисляется автоматически через twoVoiceStaff).
// Концы лиг -> аккорды (above: верхний голос, below: нижний); завязки (ties) между
// головками той же высоты без ноты между ними на том же стане; клинья -> res.Directions.
func AttachCurves(res *Result, slurs []Slur, hairpins []Hairpin) {
	for _, system := range res.Systems {
		singleK := map[int]bool{}
		for k, st := range system {
			if !twoVoiceStaff(res.Chords[st.ID]) {
				singleK[k] = true
			}
		}
		top := system[0].LineY(0, float64(system[0].Left)) - 4*IL
		bot := system[len(system)-1].LineY(4, float64(system[len(system)-1].Left)) + 4*IL
	slurLoop: // переход к следующей лиге той же системы (раньше метка стояла на цикле по системам, и первая же
		// завязка в системе отбрасывала все остальные её лиги)
		for _, sl := range slurs {
			ym := (sl.Y0 + sl.Y1) / 2
			if !(top <= ym && ym <= bot) {
				continue
			}
			var ends [2]*slurEnd
			for side := 0; side < 4; side++ {
				// стороны 2 и 3 — запасной поиск конца без учёта направления штиля (унисон двух голосов: общая нота
				// нарисована одним штилем, и конец дуги второго голоса лежит на аккорде «чужого» направления)
				if ends[side-side/2*2] != nil && side >= 2 {
					continue
				}
				anyDir := side >= 2
				var ex, ey float64
				if side%2 == 0 {
					ex, ey = sl.X0, sl.Y0
				} else {
					ex, ey = sl.X1, sl.Y1
				}
				var best *slurEnd
				for k, st := range system {
					for _, c := range res.Chords[st.ID] {
						if len(c.Heads) == 0 {
							continue
						}
						if !anyDir && !singleK[k] && c.Up != nil && *c.Up != sl.Above {
							continue
						}
						var d float64
						if side%2 == 0 {
							d = ex - c.X
						} else {
							d = c.X - ex
						}
						if !(d >= -1.2*IL && d <= 4.5*IL) || (anyDir && d > 2.0*IL) {
							continue
						}
						var hy float64
						if sl.Above {
							hy = c.Heads[0].Cy
							for _, h := range c.Heads[1:] {
								if h.Cy < hy {
									hy = h.Cy
								}
							}
						} else {
							hy = c.Heads[0].Cy
							for _, h := range c.Heads[1:] {
								if h.Cy > hy {
									hy = h.Cy
								}
							}
						}
						dy := math.Abs(hy - ey)
						if d2 := math.Abs(anchorY(c, sl.Above) - ey); d2 < dy {
							dy = d2
						}
						if dy > 3.5*IL {
							continue
						}
						sc := 0.6 * dy
						if d >= 0 {
							sc += d
						} else {
							sc += -3.0 * d
						}
						if best == nil || sc < best.sc {
							best = &slurEnd{sc, c, st}
						}
					}
				}
				if side < 2 {
					ends[side] = best
				} else if best != nil {
					ends[side-2] = best
				}
			}
			a, b := ends[0], ends[1]
			var xsSys []float64
			for _, st_ := range system {
				for _, c := range res.Chords[st_.ID] {
					if len(c.Heads) > 0 {
						xsSys = append(xsSys, c.X)
					}
				}
			}
			if len(xsSys) > 0 {
				mn, mx := xsSys[0], xsSys[0]
				for _, v := range xsSys {
					if v < mn {
						mn = v
					}
					if v > mx {
						mx = v
					}
				}
				if sl.X0 < mn-0.3*IL {
					a = nil // продолжение лиги с предыдущей системы
				}
				if sl.X1 > mx+1.0*IL {
					b = nil // лига уходит в следующую систему
				}
			}
			if a != nil && b != nil && a.chord == b.chord {
				continue
			}
			plc := "below"
			if sl.Above {
				plc = "above"
			}
			if a != nil && b != nil && a.st == b.st {
				st := a.st
				var same []*Chord
				for _, c := range res.Chords[st.ID] {
					if a.chord.X < c.X && c.X < b.chord.X &&
						(c.Up == nil || (a.chord.Up != nil && *c.Up == *a.chord.Up)) {
						same = append(same, c)
					}
				}
				pitchesA := map[float64]*Obj{}
				for _, h := range a.chord.Heads {
					pitchesA[h.Pitch] = h
				}
				var common []*Obj
				for _, h := range b.chord.Heads {
					if _, ok := pitchesA[h.Pitch]; ok {
						common = append(common, h)
					}
				}
				if len(same) == 0 && len(common) > 0 && b.chord.X-a.chord.X < 12*IL {
					var ha *Obj
					if !sl.Above {
						ha = pitchesA[common[0].Pitch]
					} else {
						minP := common[0].Pitch
						for _, h := range common[1:] {
							if h.Pitch < minP {
								minP = h.Pitch
							}
						}
						ha = pitchesA[minP]
					}
					var hb *Obj
					for _, h := range common {
						if h.Pitch == ha.Pitch {
							hb = h
							break
						}
					}
					if a.chord.TieHeads == nil {
						a.chord.TieHeads = map[int]bool{}
					}
					a.chord.TieHeads[ha.ID] = true
					if b.chord.TieStopHeads == nil {
						b.chord.TieStopHeads = map[int]bool{}
					}
					b.chord.TieStopHeads[hb.ID] = true
					continue slurLoop
				}
			}
			if a != nil {
				a.chord.SlurStart = append(a.chord.SlurStart, plc)
				if b == nil && len(xsSys) > 0 {
					mx := xsSys[0]
					for _, v := range xsSys {
						if v > mx {
							mx = v
						}
					}
					if sl.X1 > mx-1.0*IL {
						k_ := -1
						for idx, s_ := range system {
							if s_ == a.st {
								k_ = idx
								break
							}
						}
						res.OpenSlurs = append(res.OpenSlurs, OpenSlurRef{System: system[0].System, K: k_, Plc: plc})
					}
				}
			}
			if b != nil {
				b.chord.SlurStop = append(b.chord.SlurStop, plc)
				if a == nil && len(xsSys) > 0 {
					mn := xsSys[0]
					for _, v := range xsSys {
						if v < mn {
							mn = v
						}
					}
					if sl.X0 < mn {
						k_ := -1
						for idx, s_ := range system {
							if s_ == b.st {
								k_ = idx
								break
							}
						}
						res.ClosedOpen = append(res.ClosedOpen, OpenSlurRef{System: system[0].System, K: k_, Plc: plc})
					}
				}
			}
		}
	}

	for _, hp := range hairpins {
		var best *MLStaff
		bestD := math.MaxFloat64
		for _, st := range res.Staves {
			d := math.Min(math.Abs(st.LineY(0, hp.X0)-hp.Y), math.Abs(st.LineY(4, hp.X0)-hp.Y))
			if d < bestD {
				bestD = d
				best = st
			}
		}
		if best == nil {
			continue
		}
		plc := "below"
		if hp.Y < best.LineY(2, hp.X0) {
			plc = "above"
		}
		dy := roundI((best.LineY(0, hp.X0) - hp.Y) / IL * 10)
		if res.Directions == nil {
			res.Directions = map[int][]Direction{}
		}
		res.Directions[best.ID] = append(res.Directions[best.ID],
			Direction{X: hp.X0, XML: fmt.Sprintf(`<direction placement="%s"><direction-type><wedge type="%s" default-y="%d"/></direction-type></direction>`, plc, hp.Kind, dy)},
			Direction{X: hp.X1, XML: `<direction><direction-type><wedge type="stop"/></direction-type></direction>`},
		)
	}
}

// ------------------------------------------------------------------ close_open_slurs

// CloseOpenSlurs — curves.close_open_slurs: лига, уходящая за конец системы, закрывается
// на первой ноте того же голоса в следующей системе (следующей странице, если это была
// последняя система страницы). Лига последней системы последней страницы остаётся
// незакрытой: это единственный легитимный случай — лига обрезана границей всего произведения
// (Chord.SlurStart без Chord.SlurStop), а не потерянный конец посередине.
func CloseOpenSlurs(results []*Result) {
	type seqItem struct {
		pi     int
		system []*MLStaff
	}
	var seq []seqItem
	for pi, res := range results {
		for _, sy := range res.Systems {
			seq = append(seq, seqItem{pi, sy})
		}
	}
	for i, item := range seq {
		res := results[item.pi]
		system := item.system
		for _, os := range res.OpenSlurs {
			if os.System != system[0].System || i+1 >= len(seq) {
				continue
			}
			next := seq[i+1]
			nres := results[next.pi]
			nsys := next.system
			if os.K >= len(nsys) {
				continue
			}
			dup := false
			for _, co := range nres.ClosedOpen {
				if co.System == nsys[0].System && co.K == os.K && co.Plc == os.Plc {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			st := nsys[os.K]
			var cs []*Chord
			for _, c := range nres.Chords[st.ID] {
				if len(c.Heads) == 0 {
					continue
				}
				if c.Up == nil || (*c.Up == (os.Plc == "above")) || !twoVoiceStaff(nres.Chords[st.ID]) {
					cs = append(cs, c)
				}
			}
			if len(cs) > 0 {
				best := cs[0]
				for _, c := range cs[1:] {
					if c.X < best.X {
						best = c
					}
				}
				best.SlurStop = append(best.SlurStop, os.Plc)
			}
		}
	}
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
