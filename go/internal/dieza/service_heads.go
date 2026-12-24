package dieza

import (
	"sort"

	"dieza-omr/internal/ml"
)

// ------------------------------------------------------------------ enclosed (symbols._enclosed)

// enclosedArea — service._enclosed: бумажные пиксели внутри головки, со всех сторон
// окружённые чернилами — отверстие пустой головки. closeIt утолщает чернила на 1px перед
// поиском отверстия (рваный от старости контур рвётся на пиксель-два).
func enclosedArea(gn *ml.Grid8, y0f, x0f, y1f, x1f, lvl float64, closeIt bool) int {
	my := int(0.35*(y1f-y0f)) + 1
	mx := int(0.15*(x1f-x0f)) + 1
	y0, y1 := int(y0f)-my, int(y1f)+my+1
	x0, x1 := int(x0f)-mx, int(x1f)+mx+1
	ry0, ry1 := clampI(y0, 0, gn.H), clampI(y1, 0, gn.H)
	rx0, rx1 := clampI(x0, 0, gn.W), clampI(x1, 0, gn.W)
	if ry1 <= ry0 || rx1 <= rx0 {
		return 0
	}
	H, W := ry1-ry0, rx1-rx0
	reg := make([]bool, H*W)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if float64(gn.At(ry0+y, rx0+x)) >= lvl {
				reg[y*W+x] = true
			}
		}
	}
	if closeIt {
		ink := make([]bool, H*W)
		for i, v := range reg {
			ink[i] = !v
		}
		d := append([]bool{}, ink...)
		for y := 1; y < H; y++ {
			for x := 0; x < W; x++ {
				if ink[(y-1)*W+x] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H-1; y++ {
			for x := 0; x < W; x++ {
				if ink[(y+1)*W+x] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H; y++ {
			for x := 1; x < W; x++ {
				if ink[y*W+x-1] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W-1; x++ {
				if ink[y*W+x+1] {
					d[y*W+x] = true
				}
			}
		}
		for i := range reg {
			reg[i] = !d[i]
		}
	}
	seen := make([]bool, H*W)
	var stack []int
	push := func(idx int) {
		if reg[idx] && !seen[idx] {
			seen[idx] = true
			stack = append(stack, idx)
		}
	}
	for y := 0; y < H; y++ {
		push(y*W + 0)
		push(y*W + (W - 1))
	}
	for x := 0; x < W; x++ {
		push(0*W + x)
		push((H-1)*W + x)
	}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		cy, cx := p/W, p%W
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			ny, nx := cy+d[0], cx+d[1]
			if ny >= 0 && ny < H && nx >= 0 && nx < W {
				push(ny*W + nx)
			}
		}
	}
	cnt := 0
	for i := range reg {
		if reg[i] && !seen[i] {
			cnt++
		}
	}
	return cnt
}

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// boxFrac — доля пикселей gn в [y0,y1)x[x0,x1) (границы клэмпятся на размер сетки),
// удовлетворяющих pred; возвращает (размер окна, доля).
func boxFrac(gn *ml.Grid8, y0, x0, y1, x1 int, pred func(uint8) bool) (int, float64) {
	ry0, ry1 := clampI(y0, 0, gn.H), clampI(y1, 0, gn.H)
	rx0, rx1 := clampI(x0, 0, gn.W), clampI(x1, 0, gn.W)
	if ry1 <= ry0 || rx1 <= rx0 {
		return 0, 0
	}
	n, c := 0, 0
	for y := ry0; y < ry1; y++ {
		for x := rx0; x < rx1; x++ {
			n++
			if pred(gn.At(y, x)) {
				c++
			}
		}
	}
	return n, float64(c) / float64(n)
}

func gridAnyBool(g *ml.GridB, y0, y1, x0, x1 int) bool {
	y0, x0 = maxInt(y0, 0), maxInt(x0, 0)
	y1, x1 = minInt(y1, g.H), minInt(x1, g.W)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if g.At(y, x) {
				return true
			}
		}
	}
	return false
}

// gnPercentile90 — 90-й процентиль серого изображения (np.percentile(gn, 90), линейная
// интерполяция — как ml.Percentile).
func gnPercentile90(gn *ml.Grid8) float64 {
	vals := make([]float64, len(gn.Pix))
	for i, v := range gn.Pix {
		vals[i] = float64(v)
	}
	return ml.Percentile(vals, 90)
}

func removeChord(lst []*ml.Chord, target *ml.Chord) []*ml.Chord {
	for i, c := range lst {
		if c == target {
			return append(lst[:i], lst[i+1:]...)
		}
	}
	return lst
}

// ------------------------------------------------------------------ fill_heads

// headSolid — service.fill_heads.solid: середина головки — чернила по всей площади,
// без отверстия.
func headSolid(gn *ml.Grid8, h *ml.Obj, lvl float64) bool {
	cx, cy := (h.X0+h.X1)/2, (h.Y0+h.Y1)/2
	w, hh := h.X1-h.X0, h.Y1-h.Y0
	n, frac := boxFrac(gn, int(cy-hh*0.2), int(cx-w*0.22), int(cy+hh*0.2)+1, int(cx+w*0.22)+1,
		func(v uint8) bool { return float64(v) < lvl })
	if n == 0 {
		return false
	}
	return frac >= 0.9 && enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, false) < 8
}

// headHollow — service.fill_heads.hollow: ядро головки по большей части бумага
// (строки, пересечённые линией стана, — чернила от края до края, их мы не считаем),
// и вокруг явное отверстие.
func headHollow(gn *ml.Grid8, h *ml.Obj, lvl float64) bool {
	cx, cy := (h.X0+h.X1)/2, (h.Y0+h.Y1)/2
	w, hh := h.X1-h.X0, h.Y1-h.Y0
	y0, y1 := clampI(int(cy-hh*0.3), 0, gn.H), clampI(int(cy+hh*0.3)+1, 0, gn.H)
	x0, x1 := clampI(int(cx-w*0.25), 0, gn.W), clampI(int(cx+w*0.25)+1, 0, gn.W)
	if y1 <= y0 || x1 <= x0 {
		return false
	}
	var rows []float64
	for y := y0; y < y1; y++ {
		n, c := 0, 0
		for x := x0; x < x1; x++ {
			n++
			if float64(gn.At(y, x)) >= lvl {
				c++
			}
		}
		if n > 0 {
			m := float64(c) / float64(n)
			if m > 0.15 {
				rows = append(rows, m)
			}
		}
	}
	if len(rows) < 2 {
		return false
	}
	sum := 0.0
	for _, r := range rows {
		sum += r
	}
	mean := sum / float64(len(rows))
	return mean >= 0.6 && float64(enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, true)) >= 0.06*hh*hh
}

// FillHeads — service.fill_heads: головка, которую сеть зовёт пустой, но без отверстия
// внутри, — чётвертная (или короче): так решает сама страница. И наоборот: чёрная головка
// с явным отверстием — половинная. Серый шрифт и мягкие сканы делают сеть неуверенной,
// отверстие — не делает.
func FillHeads(gn *ml.Grid8, r *ml.Result) {
	var chords []*ml.Chord
	for _, lst := range r.Chords {
		chords = append(chords, lst...)
	}
	var blacks []*ml.Obj
	for _, c := range chords {
		if !c.Void {
			blacks = append(blacks, c.Heads...)
		}
	}
	if len(blacks) < 10 {
		return
	}
	var inkVals []float64
	for _, h := range blacks {
		y, x := int((h.Y0+h.Y1)/2), int((h.X0+h.X1)/2)
		if y >= 0 && y < gn.H && x >= 0 && x < gn.W {
			inkVals = append(inkVals, float64(gn.At(y, x)))
		}
	}
	ink := medianFloat(inkVals)
	paper := gnPercentile90(gn)
	if paper-ink < 100 {
		return
	}
	lvl := (ink + paper) / 2

	var voids []*ml.Obj
	for _, c := range chords {
		if c.Void {
			voids = append(voids, c.Heads...)
		}
	}
	if len(voids) > 0 {
		any20 := false
		for _, h := range voids {
			if enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, false) >= 20 {
				any20 = true
				break
			}
		}
		if !any20 {
			return
		}
	}

	for _, c := range chords {
		if c.Void && c.StemX != nil && !c.Whole {
			all := true
			for _, h := range c.Heads {
				if !headSolid(gn, h, lvl) {
					all = false
					break
				}
			}
			if all {
				c.Void = false
				for _, h := range c.Heads {
					h.Hk = "black"
				}
			}
		}
	}

	// наоборот: чёрная головка с явным отверстием — половинная (толстая печать, или линия
	// стана посередине отверстия, читаются сетью как чернила); нота со штилем в пучке или
	// с флагом остаётся чёрной.
	for _, c := range chords {
		if !c.Void && c.StemX != nil && c.Beams == 0 && c.Flags == 0 && len(c.Heads) > 0 {
			all := true
			for _, h := range c.Heads {
				if h.Hk != "black" || !headHollow(gn, h, lvl) {
					all = false
					break
				}
			}
			if all {
				c.Void = true
				for _, h := range c.Heads {
					h.Hk = "half"
				}
			}
		}
	}

	// чёрная головка без своего штиля — не целая нота: её штиль отдан соседней головке
	// того же аккорда (секунды и терции стоят рядом/друг против друга).
	for sid := range r.Chords {
		cur := r.Chords[sid]
		snapshot := append([]*ml.Chord{}, cur...)
		for _, c := range snapshot {
			if c.StemX != nil || !c.Void {
				continue
			}
			allSolid := true
			for _, h := range c.Heads {
				if !headSolid(gn, h, lvl) {
					allSolid = false
					break
				}
			}
			if !allSolid {
				continue
			}
			var near []*ml.Chord
			for _, d := range cur {
				if d == c || d.StemX == nil || absf(d.X-c.X) >= 0.7*ml.IL {
					continue
				}
				minDist := -1.0
				for _, a := range c.Heads {
					for _, b := range d.Heads {
						dd := absf(a.Cy - b.Cy)
						if minDist < 0 || dd < minDist {
							minDist = dd
						}
					}
				}
				if minDist < 0 || minDist >= 2.6*ml.IL {
					continue
				}
				samePitch := false
				for _, a := range c.Heads {
					for _, b := range d.Heads {
						if a.Pitch == b.Pitch {
							samePitch = true
						}
					}
				}
				if samePitch {
					continue
				}
				near = append(near, d)
			}
			if len(near) > 0 {
				d := near[0]
				for _, cand := range near[1:] {
					if absf(cand.X-c.X) < absf(d.X-c.X) {
						d = cand
					}
				}
				for _, h := range c.Heads {
					if !d.Void {
						h.Hk = "black"
					}
				}
				d.Heads = append(d.Heads, c.Heads...)
				cur = removeChord(cur, c)
			} else {
				// штиль потерян: чёрная головка — минимум четвертная, никогда не целая.
				c.Void = false
				c.Whole = false
				c.StemlessKind = "black"
				for _, h := range c.Heads {
					h.Hk = "black"
				}
			}
		}
		r.Chords[sid] = cur
	}
}

// ------------------------------------------------------------------ recover_void_heads

// RecoverVoidHeads — service.recover_void_heads: свободный штиль, чей конец сеть приняла
// за пиксели пучка или лиги, остаётся без головки; там, где свободный конец штиля
// заканчивается овалом чернил вокруг отверстия, на позиции стана, — стоит половинная нота.
func RecoverVoidHeads(gn *ml.Grid8, cls *ml.Grid8, r *ml.Result) int {
	var chords []*ml.Chord
	for _, lst := range r.Chords {
		chords = append(chords, lst...)
	}
	var blacks []*ml.Obj
	for _, c := range chords {
		if !c.Void {
			blacks = append(blacks, c.Heads...)
		}
	}
	if len(blacks) < 10 {
		return 0
	}
	var inkVals []float64
	for _, h := range blacks {
		y, x := int((h.Y0+h.Y1)/2), int((h.X0+h.X1)/2)
		if y >= 0 && y < gn.H && x >= 0 && x < gn.W {
			inkVals = append(inkVals, float64(gn.At(y, x)))
		}
	}
	ink := medianFloat(inkVals)
	paper := gnPercentile90(gn)
	if paper-ink < 100 {
		return 0
	}
	lvl := (ink + paper) / 2

	used := map[int]bool{}
	for _, c := range chords {
		if c.Stem != nil {
			used[*c.Stem] = true
		}
	}
	var heads []*ml.Obj
	for _, c := range chords {
		heads = append(heads, c.Heads...)
	}
	beam := r.BeamValid

	dotComps, _ := ml.CompsOf(cls, []uint8{ml.ClassDot}, 20)
	var dcs []ml.Component
	for _, d := range dotComps {
		h, w := float64(d.Y1-d.Y0), float64(d.X1-d.X0)
		if h >= 0.25*ml.IL && h <= 0.9*ml.IL && w >= 0.25*ml.IL && w <= 0.9*ml.IL {
			dcs = append(dcs, d)
		}
	}

	type best struct {
		sc, yc, cx, tip float64
		st              *ml.MLStaff
		k               int
		up              bool
	}
	found := 0
	for _, s := range r.Stems {
		if used[s.ID] || s.Y1-s.Y0 < 2.5*ml.IL {
			continue
		}
		var bst *best
		trials := [2]struct {
			up bool
			ye float64
			dx float64
		}{{true, s.Y1, -1}, {false, s.Y0, 1}}
		for _, tr := range trials {
			st := ml.NearestStaff(r.Staves, s.Cx, tr.ye)
			if st == nil {
				continue
			}
			cx := s.Cx + tr.dx*0.62*ml.IL
			for k := -7; k <= 7; k++ {
				yc := st.LineY(2, cx) + float64(k)*st.Interline(cx)/2
				target := tr.ye - 0.35*ml.IL
				if !tr.up {
					target = tr.ye + 0.35*ml.IL
				}
				if absf(yc-target) > 0.55*ml.IL {
					continue
				}
				boxY0, boxX0 := yc-0.5*ml.IL, cx-0.65*ml.IL
				boxY1, boxX1 := yc+0.5*ml.IL, cx+0.65*ml.IL
				tooClose := false
				for _, h := range heads {
					if absf(h.Cx-cx) < 0.9*ml.IL && absf(h.Cy-yc) < 0.8*ml.IL {
						tooClose = true
						break
					}
				}
				if tooClose {
					continue
				}
				nPix, inkf := boxFrac(gn, int(boxY0), int(boxX0), int(boxY1)+1, int(boxX1)+1,
					func(v uint8) bool { return float64(v) < lvl })
				if nPix == 0 {
					continue
				}
				hole := float64(enclosedArea(gn, boxY0, boxX0, boxY1, boxX1, lvl, false))
				coreN, coreFrac := boxFrac(gn, int(yc-0.12*ml.IL), int(cx-0.15*ml.IL), int(yc+0.12*ml.IL)+1, int(cx+0.15*ml.IL)+1,
					func(v uint8) bool { return float64(v) >= lvl })
				_, txtFrac := boxFrac(cls, int(boxY0), int(boxX0), int(boxY1)+1, int(boxX1)+1,
					func(v uint8) bool { return v == ml.ClassText })
				if hole < 0.04*ml.IL*ml.IL || hole > 0.5*ml.IL*ml.IL || inkf < 0.3 || coreN == 0 || coreFrac < 0.5 || txtFrac > 0.2 {
					continue
				}
				tip := s.Y0
				if !tr.up {
					tip = s.Y1
				}
				if beam != nil {
					xs := roundToInt(s.Cx)
					if gridAnyBool(beam, int(tip-1.5*ml.IL), int(tip+1.5*ml.IL), xs-6, xs+7) {
						continue
					}
				}
				sc := hole + 100*inkf
				if bst == nil || sc > bst.sc {
					bst = &best{sc, yc, cx, tip, st, k, tr.up}
				}
			}
		}
		if bst == nil {
			continue
		}
		h := ml.NewObj("head", bst.yc-ml.IL/2, bst.cx-0.65*ml.IL, bst.yc+ml.IL/2, bst.cx+0.65*ml.IL)
		h.Staff = bst.st.ID
		h.Step = bst.k
		h.Hk = "half"
		h.Pitch = float64(bst.k)
		h.Shape = "NOTEHEAD_VOID"
		dots := 0
		for _, d := range dcs {
			dmid := (float64(d.X0) + float64(d.X1)) / 2
			dcy := (float64(d.Y0) + float64(d.Y1)) / 2
			if h.X1-2 < dmid && dmid < h.X1+2.2*ml.IL && absf(dcy-h.Cy) < 0.8*ml.IL {
				dots = 1
				break
			}
		}
		stemX, tip, up, stemID := s.Cx, bst.tip, bst.up, s.ID
		nc := &ml.Chord{
			X: h.Cx, StemX: &stemX, Tip: &tip, Up: &up, Heads: []*ml.Obj{h},
			Flags: 0, Beams: 0, Stem: &stemID, Dots: dots, Void: true,
			BeamIDs: map[int]bool{}, Alters: map[int]string{}, Recovered: true,
		}
		if dots > 0 {
			nc.DotHeads = map[int]bool{h.ID: true}
		}
		r.Chords[bst.st.ID] = append(r.Chords[bst.st.ID], nc)
		heads = append(heads, h)
		found++
	}
	for sid, lst := range r.Chords {
		sorted := append([]*ml.Chord{}, lst...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].X < sorted[j].X })
		r.Chords[sid] = sorted
	}
	return found
}
