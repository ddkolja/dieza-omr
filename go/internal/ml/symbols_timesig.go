package ml

// Перенос dieza_ml/timesig.py: чтение размера (time signature) по цифровым глифам или
// значкам common/cut-time, включая смены размера посередине системы после тактовой
// черты и "большие" размеры, напечатанные один раз над всей системой (Pärt, Tormis...).
// Результат — res.Meters[индекс системы] = список (x, (beats,beat_type), symbol) по x;
// dieza/pipeline.go подставляет его в Measure.TimeSig/TimeSymbol (carry между системами,
// как и time_sig/time_symbol в build_measures), а musicxml.go уже умеет печатать эти поля
// в <time>.

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// Meter — элемент res['meters'][system]: размер, прочитанный в начале системы или после
// тактовой черты (смена размера).
type Meter struct {
	X   float64
	Sig [2]int
	Sym string // "common" | "cut" | ""
}

type tsFound struct {
	x   float64
	sig [2]int
	sym string
}

// ------------------------------------------------------------------ вспомогательные сетки

// inkFromGray — ink = gray < thresh (timesig.py read_time_signatures).
func inkFromGray(gray *Grid8, thresh uint8) *GridB {
	out := NewGridB(gray.W, gray.H)
	for i, v := range gray.Pix {
		out.Pix[i] = v < thresh
	}
	return out
}

// cropB — g[y0:y1, x0:x1] с тем же клиппингом границ, что у numpy-срезов (отрицательное
// начало до 0, конец до размера сетки); пустой срез — сетка нулевого размера.
func cropB(g *GridB, y0, y1, x0, x1 int) *GridB {
	if y0 < 0 {
		y0 = 0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y1 > g.H {
		y1 = g.H
	}
	if x1 > g.W {
		x1 = g.W
	}
	if y1 < y0 {
		y1 = y0
	}
	if x1 < x0 {
		x1 = x0
	}
	w, h := x1-x0, y1-y0
	out := NewGridB(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.Pix[y*w+x] = g.At(y0+y, x0+x)
		}
	}
	return out
}

// clsEqRows — cls[y0:y1] == want, полная ширина (_above_system: T = cls[y0:y1] == CID['timesig']).
func clsEqRows(cls *Grid8, y0, y1 int, want uint8) *GridB {
	if y0 < 0 {
		y0 = 0
	}
	if y1 > cls.H {
		y1 = cls.H
	}
	if y1 < y0 {
		y1 = y0
	}
	h := y1 - y0
	out := NewGridB(cls.W, h)
	for y := 0; y < h; y++ {
		for x := 0; x < cls.W; x++ {
			if cls.At(y0+y, x) == want {
				out.Pix[y*cls.W+x] = true
			}
		}
	}
	return out
}

// colRange — первая и последняя колонка с хотя бы одним true (np.nonzero(m.any(0))[0]).
func colRange(g *GridB) (lo, hi int, any bool) {
	lo, hi = -1, -1
	for x := 0; x < g.W; x++ {
		for y := 0; y < g.H; y++ {
			if g.At(y, x) {
				if lo < 0 {
					lo = x
				}
				hi = x
				break
			}
		}
	}
	return lo, hi, lo >= 0
}

// rowRange — первая и последняя строка с хотя бы одним true (np.nonzero(m.any(1))[0]).
func rowRange(g *GridB) (lo, hi int, any bool) {
	lo, hi = -1, -1
	for y := 0; y < g.H; y++ {
		rowAny := false
		for x := 0; x < g.W; x++ {
			if g.At(y, x) {
				rowAny = true
				break
			}
		}
		if rowAny {
			if lo < 0 {
				lo = y
			}
			hi = y
		}
	}
	return lo, hi, lo >= 0
}

// unlineInPlace — timesig._unline: убрать строки, почти целиком залитые по ширине
// (остаток стана), сохранив глиф там, где он их пересекает (AND соседних не-линейных строк).
func unlineInPlace(m *GridB) {
	H, W := m.H, m.W
	if W == 0 {
		return
	}
	line := make([]bool, H)
	anyLine := false
	for y := 0; y < H; y++ {
		cnt := 0
		for x := 0; x < W; x++ {
			if m.At(y, x) {
				cnt++
			}
		}
		if float64(cnt)/float64(W) > 0.6 {
			line[y] = true
			anyLine = true
		}
	}
	if !anyLine {
		return
	}
	for yy := 0; yy < H; yy++ {
		if !line[yy] {
			continue
		}
		above, hasAbove := -1, false
		for y := yy - 1; y >= 0; y-- {
			if !line[y] {
				above, hasAbove = y, true
				break
			}
		}
		below, hasBelow := -1, false
		for y := yy + 1; y < H; y++ {
			if !line[y] {
				below, hasBelow = y, true
				break
			}
		}
		if hasAbove && hasBelow {
			for x := 0; x < W; x++ {
				m.Pix[yy*W+x] = m.At(yy, x) && m.At(above, x) && m.At(below, x)
			}
		} else {
			for x := 0; x < W; x++ {
				m.Pix[yy*W+x] = false
			}
		}
	}
}

// ------------------------------------------------------------------ _number

// tsigNumber — timesig._number: цифры рядом в одной половине фигуры размера -> число и
// минимальную оценку совпадения; 0 означает None (нечитаемо), как и в Python.
func tsigNumber(mask *GridB) (int, float64) {
	k := int(roundF(0.15 * IL))
	if k < 2 {
		k = 2
	}
	useMask := mask
	if mask.W > 0 && mask.H > 0 {
		er := cloneGridB(mask)
		H, W := mask.H, mask.W
		for d := 1; d < k; d++ {
			for y := 0; y < H-d; y++ {
				for x := 0; x < W; x++ {
					if !mask.At(y+d, x) {
						er.Pix[y*W+x] = false
					}
				}
			}
		}
		op := cloneGridB(er)
		for d := 1; d < k; d++ {
			for y := d; y < H; y++ {
				for x := 0; x < W; x++ {
					if er.At(y-d, x) {
						op.Pix[y*W+x] = true
					}
				}
			}
		}
		if float64(op.Count()) >= 0.6*float64(mask.Count()) {
			useMask = op
		}
	}
	cs, _ := Components(useMask)
	var filtered []Component
	for _, c := range cs {
		w := c.X1 - c.X0
		h := c.Y1 - c.Y0
		if c.Cnt >= 8 && !(float64(w+1) < 0.22*IL && float64(h) > 1.6*IL) {
			filtered = append(filtered, c)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].X0 < filtered[j].X0 })
	if len(filtered) == 0 {
		return 0, 0
	}
	type grp struct{ y0, x0, y1, x1 int }
	var groups []grp
	for _, c := range filtered {
		if n := len(groups); n > 0 && float64(c.X0) <= float64(groups[n-1].x1)-0.15*IL {
			g := groups[n-1]
			ny0, ny1, nx1 := g.y0, g.y1, g.x1
			if c.Y0 < ny0 {
				ny0 = c.Y0
			}
			if c.Y1 > ny1 {
				ny1 = c.Y1
			}
			if c.X1 > nx1 {
				nx1 = c.X1
			}
			groups[n-1] = grp{ny0, g.x0, ny1, nx1}
		} else {
			groups = append(groups, grp{c.Y0, c.X0, c.Y1, c.X1})
		}
	}
	hmax := 0
	for _, g := range groups {
		if h := g.y1 - g.y0; h > hmax {
			hmax = h
		}
	}
	var kept []grp
	for _, g := range groups {
		if float64(g.y1-g.y0) >= 0.55*float64(hmax) {
			kept = append(kept, g)
		}
	}
	var digits strings.Builder
	minScore := math.Inf(1)
	for _, g := range kept {
		sub := cropB(useMask, g.y0, g.y1+1, g.x0, g.x1+1)
		d, sc := tsigClassify(sub, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"})
		if d == "" {
			return 0, 0
		}
		digits.WriteString(d)
		if sc < minScore {
			minScore = sc
		}
	}
	if digits.Len() == 0 {
		return 0, 0
	}
	n, err := strconv.Atoi(digits.String())
	if err != nil {
		return 0, 0
	}
	return n, minScore
}

func cloneGridB(g *GridB) *GridB {
	out := NewGridB(g.W, g.H)
	copy(out.Pix, g.Pix)
	return out
}

func isDen(d int) bool { return d == 2 || d == 4 || d == 8 || d == 16 }

// ------------------------------------------------------------------ _above_system

// aboveSystem — timesig._above_system: крупный размер, напечатанный один раз над всей
// системой (а не на каждом стане).
func aboveSystem(ink *GridB, cls *Grid8, res *Result, system []*MLStaff) []tsFound {
	st := system[0]
	var out []tsFound
	xm := (float64(st.Left) + float64(st.Right)) / 2
	top := st.lineY(0, xm)
	y0 := int(math.Max(0, top-8*IL))
	y1 := int(top - 0.4*IL)
	if y1-y0 < int(2*IL) {
		return out
	}
	T := clsEqRows(cls, y0, y1, ClassTimesig)
	inkCrop := cropB(ink, y0, y1, 0, ink.W)
	cs, lab := Components(inkCrop)
	trueCount := map[int]int{}
	for i, l := range lab {
		if l != 0 && T.Pix[i] {
			trueCount[int(l)]++
		}
	}
	var boxes []Component
	for _, c := range cs {
		h := c.Y1 - c.Y0
		w := c.X1 - c.X0
		if c.Cnt >= 40 && 1.2*IL <= float64(h) && float64(h) <= 3.2*IL && 0.5*IL <= float64(w) && float64(w) <= 2.8*IL {
			boxes = append(boxes, c)
		}
	}
	tsfrac := map[int]float64{}
	for _, c := range boxes {
		if c.Cnt > 0 {
			tsfrac[c.Label] = float64(trueCount[c.Label]) / float64(c.Cnt)
		}
	}
	barSet := map[float64]bool{float64(st.Left): true}
	for _, b := range res.Bars[st.ID] {
		barSet[b] = true
	}
	var bars []float64
	for b := range barSet {
		bars = append(bars, b)
	}
	sort.Float64s(bars)

	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].X0 < boxes[j].X0 })
	type colGrp struct {
		y0, x0, y1, x1 int
		members        []Component
	}
	var cols []colGrp
	for _, c := range boxes {
		if n := len(cols); n > 0 && c.X0 <= cols[n-1].x1+int(0.3*IL) {
			g := &cols[n-1]
			if c.Y0 < g.y0 {
				g.y0 = c.Y0
			}
			if c.Y1 > g.y1 {
				g.y1 = c.Y1
			}
			if c.X1 > g.x1 {
				g.x1 = c.X1
			}
			g.members = append(g.members, c)
		} else {
			cols = append(cols, colGrp{c.Y0, c.X0, c.Y1, c.X1, []Component{c}})
		}
	}
	for _, g := range cols {
		members := append([]Component(nil), g.members...)
		sort.SliceStable(members, func(i, j int) bool { return members[i].Y0 < members[j].Y0 })
		type band struct{ y0, y1 int }
		var bands []band
		for _, c := range members {
			if n := len(bands); n > 0 && c.Y0 < bands[n-1].y1-int(0.3*IL) {
				if c.Y1 > bands[n-1].y1 {
					bands[n-1].y1 = c.Y1
				}
			} else {
				bands = append(bands, band{c.Y0, c.Y1})
			}
		}
		if len(bands) != 2 || float64(bands[1].y0-bands[0].y1) > 0.8*IL {
			continue
		}
		tsSum := 0.0
		for _, c := range members {
			tsSum += tsfrac[c.Label]
		}
		ts := tsSum / float64(len(members))
		xc := float64(g.x0+g.x1) / 2
		nearBar := false
		for _, b := range bars {
			if math.Abs(xc-b) < 2.0*IL {
				nearBar = true
				break
			}
		}
		if !nearBar && xc > float64(st.Left)+15*IL {
			continue
		}
		m := cropB(ink, y0+g.y0, y0+g.y1+1, g.x0, g.x1+1)
		rowsAny := make([]bool, m.H)
		var gaps []int
		for y := 0; y < m.H; y++ {
			for x := 0; x < m.W; x++ {
				if m.At(y, x) {
					rowsAny[y] = true
					break
				}
			}
			if !rowsAny[y] {
				gaps = append(gaps, y)
			}
		}
		if len(gaps) == 0 {
			continue
		}
		mid := float64(m.H) / 2
		cut := gaps[0]
		bestD := math.Abs(float64(cut) - mid)
		for _, gp := range gaps[1:] {
			d := math.Abs(float64(gp) - mid)
			if d < bestD {
				bestD, cut = d, gp
			}
		}
		num, s1 := tsigNumber(cropB(m, 0, cut, 0, m.W))
		den, s2 := tsigNumber(cropB(m, cut, m.H, 0, m.W))
		minS := s1
		if s2 < minS {
			minS = s2
		}
		thresh := 0.5
		if ts > 0.3 {
			thresh = 0.38
		}
		if num > 0 && num >= 1 && num <= 16 && isDen(den) && minS > thresh {
			bx := bars[0]
			bestBD := math.Abs(bx - xc)
			for _, b := range bars[1:] {
				if d := math.Abs(b - xc); d < bestBD {
					bestBD, bx = d, b
				}
			}
			out = append(out, tsFound{bx + 1, [2]int{num, den}, ""})
		}
	}
	return out
}

// ------------------------------------------------------------------ _common_after_bars

// commonAfterBars — timesig._common_after_bars: C / cut-C сразу после тактовой черты
// (смена размера посередине произведения), которую сегментация не пометила как timesig.
func commonAfterBars(ink *GridB, res *Result, system []*MLStaff, found []tsFound) []tsFound {
	var out []tsFound
	for _, st := range system {
		barSeen := map[int]bool{}
		var bxs []int
		for _, b := range res.Bars[st.ID] {
			bx := int(b)
			if !barSeen[bx] {
				barSeen[bx] = true
				bxs = append(bxs, bx)
			}
		}
		sort.Ints(bxs)
		for _, bx := range bxs {
			if float64(bx) > float64(st.Right)-3*IL {
				continue
			}
			near := false
			for _, f := range found {
				if math.Abs(f.x-float64(bx)) < 3*IL {
					near = true
					break
				}
			}
			if near {
				continue
			}
			x0 := int(float64(bx) + 0.2*IL)
			x1 := int(float64(bx) + 2.2*IL)
			y0 := int(st.lineY(0, float64(bx)) - 0.3*IL)
			y1 := int(st.lineY(4, float64(bx)) + 0.3*IL)
			m := cropB(ink, y0, y1, x0, x1)
			unlineInPlace(m)
			if m.Count() < 40 {
				continue
			}
			m = Closing(m, maxI(3, int(0.3*IL)), 0)
			rLo, rHi, anyR := rowRange(m)
			if !anyR {
				continue
			}
			cLo, cHi, _ := colRange(m)
			g := cropB(m, rLo, rHi+1, cLo, cHi+1)
			h, w := g.H, g.W
			cy := float64(y0) + float64(rLo+rHi)/2
			if !(1.4*IL <= float64(h) && float64(h) <= 2.6*IL && 0.8*IL <= float64(w) && float64(w) <= 2.0*IL) {
				continue
			}
			if math.Abs(cy-st.lineY(2, float64(bx))) > 0.6*IL {
				continue
			}
			lab, sc := tsigClassify(g, []string{"C", "cut"})
			if lab != "" && sc > 0.5 {
				sig := [2]int{4, 4}
				sym := "common"
				if lab == "cut" {
					sig, sym = [2]int{2, 2}, "cut"
				}
				out = append(out, tsFound{float64(bx) + 1, sig, sym})
			}
		}
	}
	return out
}

// ------------------------------------------------------------------ read_time_signatures

// ReadTimeSignatures — timesig.read_time_signatures(gray, cls, res): заполняет
// res.Meters по каждой системе (сортировка по x), по глифам numerator/denominator или
// значкам common/cut, согласованно между станами одной системы (голосование большинством).
func ReadTimeSignatures(gray, cls *Grid8, res *Result) *Result {
	ink := inkFromGray(gray, 160)
	out := map[int][]Meter{}
	for _, system := range res.Systems {
		var found []tsFound
		for _, st := range system {
			objs := append([]*Obj(nil), res.Timesig[st.ID]...)
			sort.SliceStable(objs, func(i, j int) bool { return objs[i].X0 < objs[j].X0 })
			type grp struct{ x0, x1 float64 }
			var groups []grp
			for _, o := range objs {
				if n := len(groups); n > 0 && o.X0-groups[n-1].x1 < 0.8*IL {
					if o.X1 > groups[n-1].x1 {
						groups[n-1].x1 = o.X1
					}
				} else {
					groups = append(groups, grp{o.X0, o.X1})
				}
			}
			firstNote := 1e9
			for _, c := range res.Chords[st.ID] {
				if c.X < firstNote {
					firstNote = c.X
				}
			}
			bars := res.Bars[st.ID]
			for _, g := range groups {
				gx0, gx1 := g.x0, g.x1
				xm := (gx0 + gx1) / 2
				if gx1-gx0 > 2.6*IL {
					continue
				}
				atStart := gx1 < firstNote
				afterBar := false
				for _, b := range bars {
					if d := gx0 - b; d >= 0 && d < 2.5*IL {
						afterBar = true
						break
					}
				}
				if !(atStart || afterBar) {
					continue
				}
				top, mid, bot := st.lineY(0, xm), st.lineY(2, xm), st.lineY(4, xm)
				x0i := int(gx0 - 1.2*IL)
				x1i := int(gx1 + 1.2*IL)
				y0i := int(top - 0.3*IL)
				y1i := int(bot + 0.3*IL)
				x0c := x0i
				if x0c < 0 {
					x0c = 0
				}
				m := cropB(ink, y0i, y1i, x0c, x1i)
				unlineInPlace(m)
				cs, lab := Components(m)
				keepIDs := map[int]bool{}
				for _, c := range cs {
					if c.Cnt >= 6 && float64(c.X1+x0c) >= gx0-2 && float64(c.X0+x0c) <= gx1+2 && float64(c.X1-c.X0) < 2.2*IL {
						keepIDs[c.Label] = true
					}
				}
				mm := NewGridB(m.W, m.H)
				for i, l := range lab {
					if l != 0 && keepIDs[int(l)] {
						mm.Pix[i] = true
					}
				}
				colLo, colHi, anyCol := colRange(mm)
				if mm.Count() < 20 || !anyCol {
					continue
				}
				mm = cropB(mm, 0, mm.H, colLo, colHi+1)
				rowLo, rowHi, _ := rowRange(mm)
				h := rowHi - rowLo + 1
				sym := ""
				handled := false
				if float64(h) < 3.0*IL {
					sub := cropB(mm, rowLo, rowHi+1, 0, mm.W)
					subColLo, subColHi, _ := colRange(sub)
					sub2 := cropB(sub, 0, sub.H, subColLo, subColHi+1)
					lab2, sc2 := tsigClassify(sub2, []string{"C", "cut"})
					if lab2 != "" && sc2 > 0.45 {
						sig := [2]int{4, 4}
						s := "common"
						if lab2 == "cut" {
							sig, s = [2]int{2, 2}, "cut"
						}
						found = append(found, tsFound{gx0, sig, s})
						handled = true
					}
				}
				if handled {
					continue
				}
				cut := int(mid) - y0i
				rowSums := make([]int, mm.H)
				for y := 0; y < mm.H; y++ {
					n := 0
					for x := 0; x < mm.W; x++ {
						if mm.At(y, x) {
							n++
						}
					}
					rowSums[y] = n
				}
				cuts := []int{cut}
				lo_ := int(float64(cut) - 0.35*IL)
				hi_ := int(float64(cut) + 0.35*IL)
				if 0 < lo_ && lo_ < hi_ && hi_ < mm.H {
					cuts = append(cuts, lo_+ArgminI(rowSums[lo_:hi_]))
				}
				// dict.fromkeys(cuts): убрать дубликаты, сохранив порядок появления
				seen := map[int]bool{}
				var uniq []int
				for _, c := range cuts {
					if !seen[c] {
						seen[c] = true
						uniq = append(uniq, c)
					}
				}
				type cand struct {
					ok           bool
					score        float64
					num, den     int
					s1, s2       float64
				}
				var best *cand
				for _, c_ := range uniq {
					num_, s1_ := tsigNumber(cropB(mm, 0, c_, 0, mm.W))
					den_, s2_ := tsigNumber(cropB(mm, c_, mm.H, 0, mm.W))
					ok_ := num_ > 0 && num_ >= 2 && num_ <= 16 && isDen(den_)
					minS := s1_
					if s2_ < minS {
						minS = s2_
					}
					cur := cand{ok_, minS, num_, den_, s1_, s2_}
					if best == nil || (cur.ok && !best.ok) || (cur.ok == best.ok && cur.score > best.score) {
						best = &cur
					}
				}
				if best == nil {
					continue
				}
				minS := best.s1
				if best.s2 < minS {
					minS = best.s2
				}
				if best.num > 0 && best.num >= 2 && best.num <= 16 && isDen(best.den) && minS > 0.38 {
					found = append(found, tsFound{gx0, [2]int{best.num, best.den}, sym})
				}
			}
		}
		asF := aboveSystem(ink, cls, res, system)
		for _, f := range asF {
			for range system {
				found = append(found, f)
			}
		}
		found = append(found, commonAfterBars(ink, res, system, found)...)

		sort.SliceStable(found, func(i, j int) bool { return found[i].x < found[j].x })
		type mgrp struct {
			x     float64
			votes []tsFound
		}
		var merged []mgrp
		for _, f := range found {
			if n := len(merged); n > 0 && math.Abs(merged[n-1].x-f.x) < 2*IL {
				merged[n-1].votes = append(merged[n-1].votes, f)
			} else {
				merged = append(merged, mgrp{f.x, []tsFound{f}})
			}
		}
		need := maxI(1, (len(system)+1)/2)
		var sysOut []Meter
		for _, g := range merged {
			if len(g.votes) < need {
				continue
			}
			order := []string{}
			counts := map[string]int{}
			byKey := map[string]tsFound{}
			for _, v := range g.votes {
				key := strconv.Itoa(v.sig[0]) + "/" + strconv.Itoa(v.sig[1]) + "|" + v.sym
				if _, ok := counts[key]; !ok {
					order = append(order, key)
					byKey[key] = v
				}
				counts[key]++
			}
			bestKey := order[0]
			for _, k := range order[1:] {
				if counts[k] > counts[bestKey] {
					bestKey = k
				}
			}
			winner := byKey[bestKey]
			sysOut = append(sysOut, Meter{X: g.x, Sig: winner.sig, Sym: winner.sym})
		}
		if len(system) > 0 {
			out[system[0].System] = sysOut
		}
	}
	res.Meters = out
	return res
}
