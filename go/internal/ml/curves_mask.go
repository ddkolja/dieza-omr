package ml

import (
	"math"
	"sort"
)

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
