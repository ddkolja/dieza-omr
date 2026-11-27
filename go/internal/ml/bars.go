package ml

import (
	"math"
	"sort"
)

// Перенос dieza_ml/bars.py: жирные тактовые черты, репризы, вольты, пропущенные тактовые линии.

// SysBar — тактовая черта системы: x и число станов, на которых она найдена.
type SysBar struct {
	X float64
	N int
}

// Repeat — знак репризы: Kind = "forward" | "backward" | "final".
type Repeat struct {
	X    float64
	Kind string
}

// Volta — скобка вольты над верхним станом.
type Volta struct {
	X0, X1 float64
	Closed bool
}

const barIL = 20.0

type inkMap struct {
	g    *Grid8
	W, H int
}

func newInk(gray *Grid8) inkMap { return inkMap{gray, gray.W, gray.H} }

func (m inkMap) at(y, x int) bool {
	return y >= 0 && y < m.H && x >= 0 && x < m.W && m.g.Pix[y*m.W+x] < 128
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

// rowMean — ink[y, a:b].mean(); NaN для пустого среза.
func (m inkMap) rowMean(y, a, b int) float64 {
	if y < 0 || y >= m.H {
		return math.NaN()
	}
	a, b = clampI(a, 0, m.W), clampI(b, 0, m.W)
	if b <= a {
		return math.NaN()
	}
	n := 0
	for x := a; x < b; x++ {
		if m.at(y, x) {
			n++
		}
	}
	return float64(n) / float64(b-a)
}

// colMean — ink[t:b, x].mean().
func (m inkMap) colMean(t, b, x int) float64 {
	t, b = clampI(t, 0, m.H), clampI(b, 0, m.H)
	if b <= t || x < 0 || x >= m.W {
		return math.NaN()
	}
	n := 0
	for y := t; y < b; y++ {
		if m.at(y, x) {
			n++
		}
	}
	return float64(n) / float64(b-t)
}

// rowsAnyMean — ink[t:b, xa:xb].any(1).mean(): доля строк с чернилами.
func (m inkMap) rowsAnyMean(t, b, xa, xb int) float64 {
	t, b = clampI(t, 0, m.H), clampI(b, 0, m.H)
	xa, xb = clampI(xa, 0, m.W), clampI(xb, 0, m.W)
	if b <= t {
		return math.NaN()
	}
	n := 0
	for y := t; y < b; y++ {
		for x := xa; x < xb; x++ {
			if m.at(y, x) {
				n++
				break
			}
		}
	}
	return float64(n) / float64(b-t)
}

func (m inkMap) sum(y0, y1, xa, xb int) int {
	y0, y1 = clampI(y0, 0, m.H), clampI(y1, 0, m.H)
	xa, xb = clampI(xa, 0, m.W), clampI(xb, 0, m.W)
	n := 0
	for y := y0; y < y1; y++ {
		for x := xa; x < xb; x++ {
			if m.at(y, x) {
				n++
			}
		}
	}
	return n
}

func barRuns(cols []int) [][2]int {
	var out [][2]int
	for _, x := range cols {
		if n := len(out); n > 0 && x == out[n-1][1]+1 {
			out[n-1][1] = x
		} else {
			out = append(out, [2]int{x, x})
		}
	}
	return out
}

func repeatDots(ink inkMap, st *MLStaff, xa, xb float64) bool {
	ia, ib := int(math.Max(0, xa)), int(math.Min(float64(ink.W), xb))
	if ib-ia < 3 {
		return false
	}
	xm := float64(ia+ib) / 2
	var ys [5]float64
	for i := range ys {
		ys[i] = st.LineY(i, xm)
	}
	space := func(i int) int {
		y0, y1 := ys[i], ys[i+1]
		pad := 0.25 * (y1 - y0)
		return ink.sum(int(y0+pad), int(y1-pad)+1, ia, ib)
	}
	a, b, outer := space(1), space(2), space(0)+space(3)
	need := 0.06 * barIL * barIL
	mn := a
	if b < mn {
		mn = b
	}
	return float64(a) >= need && float64(b) >= need && float64(outer) < 0.5*float64(mn)
}

type repFound struct {
	x      float64
	kind   string
	sa, sb float64
	st     *MLStaff
}

// FindRepeats — bars.find_repeats.
func FindRepeats(gray, cls *Grid8, res *Result) {
	ink := newInk(gray)
	isStem := func(y, x int) bool {
		if y < 0 || y >= cls.H || x < 0 || x >= cls.W {
			return false
		}
		switch cls.Pix[y*cls.W+x] {
		case ClassStem, ClassHeadBlack, ClassHeadHalf, ClassHeadWhole:
			return true
		}
		return false
	}
	res.Repeats = map[int][]Repeat{}
	for _, system := range res.Systems {
		var found []repFound
		for _, st := range system {
			x0, x1 := st.Left, int(math.Min(float64(ink.W), float64(st.Right)+barIL))
			var full []int
			for x := x0; x < x1; x++ {
				t, b := int(st.LineY(0, float64(x))), int(st.LineY(4, float64(x)))+1
				if b <= t {
					continue
				}
				stemN := 0
				lo, hi := clampI(t, 0, cls.H), clampI(b, 0, cls.H)
				for y := lo; y < hi; y++ {
					if isStem(y, x) {
						stemN++
					}
				}
				if hi > lo && ink.colMean(t, b, x) >= 0.95 && float64(stemN)/float64(hi-lo) < 0.3 {
					full = append(full, x)
				}
			}
			runs := barRuns(full)
			for i, r := range runs {
				a, b := r[0], r[1]
				w := float64(b - a + 1)
				if w < 0.35*barIL || w > 1.0*barIL {
					continue
				}
				var left, right *[2]int
				if i > 0 && float64(a-runs[i-1][1]) < 1.0*barIL {
					left = &runs[i-1]
				}
				if i+1 < len(runs) && float64(runs[i+1][0]-b) < 1.0*barIL {
					right = &runs[i+1]
				}
				var kind string
				var sa, sb float64
				switch {
				case right != nil:
					if repeatDots(ink, st, float64(right[1]+2), float64(right[1])+1.1*barIL) {
						kind = "forward"
					}
					sa, sb = float64(a), float64(right[1])+1.1*barIL
				case left != nil:
					if repeatDots(ink, st, float64(left[0])-1.1*barIL, float64(left[0]-2)) {
						kind = "backward"
					} else {
						kind = "final"
					}
					sa, sb = float64(left[0])-1.1*barIL, float64(b)
				default:
					continue
				}
				found = append(found, repFound{float64(a+b) / 2, kind, sa, sb, st})
			}
		}
		sort.SliceStable(found, func(i, j int) bool { return found[i].x < found[j].x })
		var groups [][]repFound
		for _, f := range found {
			if n := len(groups); n > 0 && f.x-groups[n-1][len(groups[n-1])-1].x < barIL {
				groups[n-1] = append(groups[n-1], f)
			} else {
				groups = append(groups, []repFound{f})
			}
		}
		var reps []Repeat
		sid := system[0].System
		for _, g := range groups {
			need := math.Max(1, 0.5*float64(len(system)))
			if float64(len(g)) < need {
				continue
			}
			x := 0.0
			for _, f := range g {
				x += f.x
			}
			x /= float64(len(g))
			cnt := map[string]int{}
			var order []string
			for _, f := range g {
				if f.kind != "" {
					if _, ok := cnt[f.kind]; !ok {
						order = append(order, f.kind)
					}
					cnt[f.kind]++
				}
			}
			kind := ""
			for _, k := range order {
				if kind == "" || cnt[k] > cnt[kind] {
					kind = k
				}
			}
			for _, f := range g {
				st := f.st
				if kind == "forward" || kind == "backward" {
					var kept []*Obj
					for _, r := range res.Rests[st.ID] {
						if !(f.sa-0.3*barIL <= r.Cx && r.Cx <= f.sb+0.3*barIL && (r.Shape == "EIGHTH_REST" || r.Shape == "ONE_16TH_REST")) {
							kept = append(kept, r)
						}
					}
					res.Rests[st.ID] = kept
					if kind == "backward" {
						dropRepeatDots(res, st, f.sa, f.sa+1.1*barIL)
					}
				}
				near := false
				for _, bx := range res.Bars[st.ID] {
					if math.Abs(bx-x) < barIL {
						near = true
					}
				}
				if !near {
					res.Bars[st.ID] = append(res.Bars[st.ID], x)
				}
			}
			dup := false
			for _, sbar := range res.Sysbars[sid] {
				if math.Abs(sbar.X-x) < barIL {
					dup = true
				}
			}
			if !dup {
				res.Sysbars[sid] = append(res.Sysbars[sid], SysBar{x, len(system)})
			}
			if kind != "" {
				reps = append(reps, Repeat{x, kind})
			}
		}
		res.Repeats[sid] = reps
	}
}

func dropRepeatDots(res *Result, st *MLStaff, sa, sb float64) {
	ym := [2]float64{(st.LineY(1, sa) + st.LineY(2, sa)) / 2, (st.LineY(2, sa) + st.LineY(3, sa)) / 2}
	for _, c := range res.Chords[st.ID] {
		if len(c.DotHeads) == 0 {
			continue
		}
		for _, h := range c.Heads {
			if c.DotHeads[h.ID] && sa-2.4*barIL < h.X1 && h.X1 < sb &&
				math.Min(math.Abs(h.Cy-ym[0]), math.Abs(h.Cy-ym[1])) < 0.4*barIL && h.X1+2.2*barIL > sa {
				delete(c.DotHeads, h.ID)
			}
		}
		if len(c.DotHeads) == 0 {
			c.Dots = 0
		}
	}
}

// FindVoltas — bars.find_voltas.
func FindVoltas(gray *Grid8, res *Result) {
	ink := newInk(gray)
	res.Voltas = map[int][]Volta{}
	for _, system := range res.Systems {
		st := system[0]
		type fv struct {
			a, b   int
			closed bool
			y      int
		}
		var found []fv
		x0s, x1s := st.Left, int(math.Min(float64(ink.W), float64(st.Right+2)))
		top := st.LineY(0, float64(st.Left+st.Right)/2)
		ya, yb := int(math.Max(0, top-5*barIL)), int(top-0.8*barIL)
		for y := ya; y < yb; y++ {
			var cols []int
			for x := x0s; x < x1s; x++ {
				if ink.at(y, x) {
					cols = append(cols, x-x0s)
				}
			}
			for _, r := range barRuns(cols) {
				a, b := r[0], r[1]
				if float64(b-a) < 3*barIL {
					continue
				}
				a += x0s
				b += x0s
				if ink.rowMean(maxI(0, y-4), a, b) > 0.3 || (ink.rowMean(y+4, a, b) > 0.3 && ink.rowMean(y+5, a, b) > 0.3) {
					continue
				}
				hook := func(x int) bool {
					return ink.rowsAnyMean(y+1, int(float64(y)+0.9*barIL), maxI(0, x-3), x+4) > 0.85
				}
				if !hook(a) {
					continue
				}
				dup := false
				for _, f := range found {
					if math.Abs(float64(a-f.a)) < barIL && math.Abs(float64(y-f.y)) < 0.5*barIL {
						dup = true
					}
				}
				if dup {
					continue
				}
				found = append(found, fv{a, b, hook(b), y})
			}
		}
		sort.Slice(found, func(i, j int) bool {
			if found[i].a != found[j].a {
				return found[i].a < found[j].a
			}
			if found[i].b != found[j].b {
				return found[i].b < found[j].b
			}
			if found[i].closed != found[j].closed {
				return !found[i].closed
			}
			return found[i].y < found[j].y
		})
		var out []Volta
		for _, f := range found {
			out = append(out, Volta{float64(f.a), float64(f.b), f.closed})
		}
		res.Voltas[st.System] = out
	}
}

// darkCol — доля строк, где столбец x — чернила: чёрный или заметно темнее обеих сторон.
func darkCol(gray *Grid8, t, btm, x int) float64 {
	t, btm = clampI(t, 0, gray.H), clampI(btm, 0, gray.H)
	if btm <= t || x-6 < 0 || x+6 >= gray.W {
		return 0
	}
	n := 0
	for y := t; y < btm; y++ {
		c := int(gray.Pix[y*gray.W+x])
		l, r := int(gray.Pix[y*gray.W+x-6]), int(gray.Pix[y*gray.W+x+6])
		side := l
		if r < side {
			side = r
		}
		if c < 128 || c < side-50 {
			n++
		}
	}
	return float64(n) / float64(btm-t)
}

func overshoots(ink inkMap, staves []*MLStaff, x float64) bool {
	xi := int(x)
	win := func(y int) bool {
		if y < 0 || y >= ink.H {
			return false
		}
		for xx := maxI(0, xi-2); xx < xi+3; xx++ {
			if ink.at(y, xx) {
				return true
			}
		}
		return false
	}
	up := 0
	y := int(staves[0].LineY(0, x)) - 2
	for win(y-up) && float64(up) < 3*barIL {
		up++
	}
	down := 0
	y = int(staves[len(staves)-1].LineY(4, x)) + 2
	for win(y+down) && float64(down) < 3*barIL {
		down++
	}
	return float64(maxI(up, down)) >= 0.5*barIL
}

func dropArpeggios(ink inkMap, res *Result, system []*MLStaff) {
	if len(system) != 3 {
		return
	}
	top, low := system[0], system[1:]
	var heads []*Obj
	for _, st := range low {
		for _, c := range res.Chords[st.ID] {
			heads = append(heads, c.Heads...)
		}
	}
	solid := func(x float64) float64 {
		xi := int(x)
		v := ink.rowsAnyMean(int(top.LineY(0, x)), int(top.LineY(4, x)), maxI(0, xi-8), xi+9)
		if math.IsNaN(v) {
			return 0
		}
		return v
	}
	var own []float64
	for _, bx := range res.Bars[top.ID] {
		own = append(own, solid(bx))
	}
	if len(own) < 2 {
		return
	}
	sorted := append([]float64{}, own...)
	sort.Float64s(sorted)
	if sorted[len(sorted)/2] < 0.9 {
		return
	}
	var fake []float64
	for _, sb := range res.Sysbars[top.System] {
		x := sb.X
		hasHead := false
		for _, h := range heads {
			if x < h.X0 && h.X0 < x+1.6*barIL {
				hasHead = true
			}
		}
		onBar := false
		for _, bx := range res.Bars[top.ID] {
			if math.Abs(x-bx) < barIL {
				onBar = true
			}
		}
		if !hasHead || onBar {
			continue
		}
		dbl := false
		for _, o := range res.Sysbars[top.System] {
			if d := math.Abs(x - o.X); 0.2*barIL < d && d < 1.2*barIL {
				dbl = true
			}
		}
		if dbl {
			continue
		}
		if solid(x) < 0.7 && overshoots(ink, low, x) {
			fake = append(fake, x)
		}
	}
	if len(fake) == 0 {
		return
	}
	res.FakeBars[top.System] = fake
	isFake := func(bx float64) bool {
		for _, f := range fake {
			if bx == f {
				return true
			}
		}
		return false
	}
	var kept []SysBar
	for _, sb := range res.Sysbars[top.System] {
		if !isFake(sb.X) {
			kept = append(kept, sb)
		}
	}
	res.Sysbars[top.System] = kept
	for _, st := range system {
		var nb []float64
		for _, bx := range res.Bars[st.ID] {
			near := false
			for _, f := range fake {
				if math.Abs(bx-f) < barIL {
					near = true
				}
			}
			if !near {
				nb = append(nb, bx)
			}
		}
		res.Bars[st.ID] = nb
	}
}

func headNear(res *Result, st *MLStaff, x, pad float64) bool {
	for _, c := range res.Chords[st.ID] {
		for _, h := range c.Heads {
			if h.X0-pad < x && x < h.X1+pad {
				return true
			}
		}
	}
	return false
}

// FindSystemBars — bars.find_system_bars: тактовые линии, пропущенные сегментацией.
func FindSystemBars(gray *Grid8, res *Result) {
	ink := newInk(gray)
	for _, system := range res.Systems {
		sid := system[0].System
		bad := map[float64]bool{}
		for _, st := range system {
			for _, bx := range res.Bars[st.ID] {
				if headNear(res, st, bx, 0.3*barIL) {
					bad[bx] = true
				}
			}
		}
		inSys := map[float64]bool{}
		for _, sb := range res.Sysbars[sid] {
			inSys[sb.X] = true
		}
		for bx := range bad {
			if !inSys[bx] {
				delete(bad, bx)
			}
		}
		if len(bad) > 0 {
			var kept []SysBar
			for _, sb := range res.Sysbars[sid] {
				if !bad[sb.X] {
					kept = append(kept, sb)
				}
			}
			res.Sysbars[sid] = kept
			for _, st := range system {
				var nb []float64
				for _, bx := range res.Bars[st.ID] {
					if !bad[bx] {
						nb = append(nb, bx)
					}
				}
				res.Bars[st.ID] = nb
			}
		}
		dropArpeggios(ink, res, system)
		if len(system) < 2 {
			continue
		}
		a, b := system[0], system[len(system)-1]
		x0 := int(math.Max(float64(a.Left), float64(b.Left)))
		x1 := int(math.Min(math.Min(float64(a.Right), float64(b.Right)), float64(ink.W-1)))
		var full []int
		for x := x0; x < x1; x++ {
			t, btm := int(a.LineY(0, float64(x))), int(b.LineY(4, float64(x)))+1
			if ink.rowsAnyMean(t, btm, maxI(0, x-1), x+2) >= 0.97 {
				full = append(full, x)
			}
		}
		for _, r := range barRuns(full) {
			if float64(r[1]-r[0]+1) > 0.5*barIL {
				continue
			}
			x := float64(r[0]+r[1]) / 2
			dup := false
			for _, sb := range res.Sysbars[sid] {
				if math.Abs(sb.X-x) < barIL {
					dup = true
				}
			}
			if dup {
				continue
			}
			aligned := false
			for _, st := range system {
				if headNear(res, st, x, 0.5*barIL) {
					aligned = true
				}
			}
			if aligned {
				continue
			}
			res.Sysbars[sid] = append(res.Sysbars[sid], SysBar{x, len(system)})
			for _, st := range system {
				res.Bars[st.ID] = append(res.Bars[st.ID], x)
			}
		}
		entries := res.Sysbars[sid]
		seen := map[int]bool{}
		var xsSeen []int
		for _, sb := range entries {
			r := int(math.RoundToEven(sb.X))
			if !seen[r] {
				seen[r] = true
				xsSeen = append(xsSeen, r)
			}
		}
		sort.Ints(xsSeen)
		for _, ibx := range xsSeen {
			bx := float64(ibx)
			near := 0
			for _, e := range entries {
				if math.Abs(e.X-bx) < barIL {
					near += e.N
				}
			}
			if near >= len(system) {
				continue
			}
			extra := 0
			for _, st := range system {
				has := false
				for _, b_ := range res.Bars[st.ID] {
					if math.Abs(b_-bx) < 0.6*barIL {
						has = true
					}
				}
				if has {
					continue
				}
				t, btm := int(st.LineY(0, bx)), int(st.LineY(4, bx))+1
				var cols []int
				for x := int(bx - 0.5*barIL); x <= int(bx+0.5*barIL); x++ {
					if 6 <= x && x < ink.W-6 && darkCol(gray, t, btm, x) >= 0.95 {
						cols = append(cols, x)
					}
				}
				if len(cols) == 0 {
					continue
				}
				sum, mn, mx := 0, cols[0], cols[0]
				for _, c := range cols {
					sum += c
					if c < mn {
						mn = c
					}
					if c > mx {
						mx = c
					}
				}
				x_ := float64(sum) / float64(len(cols))
				if float64(mx-mn) <= 0.3*barIL && !headNear(res, st, x_, 0.5*barIL) {
					res.Bars[st.ID] = append(res.Bars[st.ID], x_)
					extra++
				}
			}
			if extra > 0 {
				entries = append(entries, SysBar{bx, extra})
			}
		}
		res.Sysbars[sid] = entries
	}
}
