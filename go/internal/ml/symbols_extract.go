package ml

// Перенос symbols.py extract: карта классов → Result (станы, системы, аккорды, паузы, ключи).

import (
	"fmt"
	"math"
	"os"
	"sort"
)


// Extract — symbols.py extract.
func Extract(cls *Grid8, probs *ProbMap, gray []uint8) *Result {
	W, H := cls.W, cls.H
	staves := StavesFrom(cls, gray)
	res := &Result{
		Staves:  staves,
		Chords:  map[int][]*Chord{},
		Rests:   map[int][]*Obj{},
		Bars:    map[int][]float64{},
		Keys:    map[int][]*Obj{},
		Clefs:   map[int][]*Obj{},
		Timesig: map[int][]*Obj{},
		Sysbars: map[int][]SysBar{},
		Repeats: map[int][]Repeat{},
		Voltas: map[int][]Volta{},
		FakeBars: map[int][]float64{},
		Meters:  map[int][]Meter{},
		Directions: map[int][]Direction{},
	}
	if len(staves) == 0 {
		return res
	}

	// --- barlines -> systems
	bcs, _ := CompsOf(cls, []uint8{ClassBarline}, 20)
	type bar struct {
		x, y0, y1 float64
		hit       []*MLStaff
	}
	var barlines []bar
	for _, c := range bcs {
		y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		if y1-y0 < 2.5*IL || x1-x0 > 0.8*IL {
			continue
		}
		var hit []*MLStaff
		for _, s := range staves {
			if y0-0.6*IL <= s.lineY(0, x0) && s.lineY(4, x0) <= y1+0.6*IL {
				hit = append(hit, s)
			}
		}
		barlines = append(barlines, bar{(x0 + x1) / 2, y0, y1, hit})
	}
	link := map[[2]int]int{}
	for _, b := range barlines {
		ids := make([]int, 0, len(b.hit))
		for _, s := range b.hit {
			ids = append(ids, s.ID)
		}
		sort.Ints(ids)
		for i := 0; i+1 < len(ids); i++ {
			if ids[i+1] == ids[i]+1 {
				link[[2]int{ids[i], ids[i+1]}]++
			}
		}
	}
	maxLink := 0
	for _, v := range link {
		if v > maxLink {
			maxLink = v
		}
	}
	// Python: need = max(1, 0.3*max(link.values(), default=1)) — ОСТАЁТСЯ float и используется
	// как float до конца (link[k] < need, link[a,b] >= need); только при присвоении берётся
	// int(np.ceil(need)). Go раньше усекал need до int сразу (floor), меняя сравнения по границе.
	need := linkThreshold(maxLink)
	// ink_any: gray < 160, либо cls > 0 если gray нет
	var inkAny *GridB
	if gray != nil {
		inkAny = NewGridB(W, H)
		for i, v := range gray {
			inkAny.Pix[i] = v < 160
		}
	} else {
		inkAny = NewGridB(W, H)
		for i, v := range cls.Pix {
			inkAny.Pix[i] = v > 0
		}
	}
	var goodLeft []int
	for _, s := range staves {
		if s.Left > int(2*IL) {
			goodLeft = append(goodLeft, s.Left)
		}
	}
	cover := map[[2]int][2]float64{}
	prevX := -1
	for ai := 0; ai+1 < len(staves); ai++ {
		a, b := staves[ai], staves[ai+1]
		candSet := map[int]bool{}
		if a.Left > int(2*IL) {
			candSet[a.Left] = true
		}
		if b.Left > int(2*IL) {
			candSet[b.Left] = true
		}
		if len(goodLeft) > 0 {
			candSet[MedianI(goodLeft)] = true
		}
		if prevX >= 0 {
			candSet[prevX] = true
		}
		var xs []int
		for c := range candSet {
			for x := maxI(1, c-int(2*IL)); x < minI(inkAny.W-1, c+int(IL)); x++ {
				xs = append(xs, x)
			}
		}
		sort.Ints(xs)
		// убрать дубли
		xs = dedupInts(xs)
		best, bx := 0.0, -1
		endsAtStaves := func(x int, yMid float64) bool {
			col := make([]bool, inkAny.H)
			for y := 0; y < inkAny.H; y++ {
				for xx := maxI(0, x-1); xx < minI(inkAny.W, x+2); xx++ {
					if inkAny.At(y, xx) {
						col[y] = true
						break
					}
				}
			}
			gapTol := int(0.5 * IL)
			run := func(dir int) int {
				y, miss, last := int(yMid), 0, int(yMid)
				for y >= 0 && y < inkAny.H && miss <= gapTol {
					if col[y] {
						last, miss = y, 0
					} else {
						miss++
					}
					y += dir
				}
				return last
			}
			top, bot := run(-1), run(1)
			nearTop := 1e9
			nearBot := 1e9
			for _, st := range staves {
				nt := absf(float64(top) - st.lineY(0, float64(x)))
				if nt < nearTop {
					nearTop = nt
				}
				nb := absf(float64(bot) - st.lineY(4, float64(x)))
				if nb < nearBot {
					nearBot = nb
				}
			}
			return nearTop <= 5*IL && nearBot <= 5*IL
		}
		for _, x := range xs {
			ya := int(a.lineY(4, float64(x))) + 2
			yb := int(b.lineY(0, float64(x))) - 2
			if yb-ya < int(IL) {
				continue
			}
			cnt := 0
			tot := 0
			for y := ya; y < yb; y++ {
				tot++
				for xx := maxI(0, x-1); xx < minI(inkAny.W, x+2); xx++ {
					if inkAny.At(y, xx) {
						cnt++
						break
					}
				}
			}
			v := 0.0
			if tot > 0 {
				v = float64(cnt) / float64(tot)
			}
			if v > best && v >= 0.7 && !endsAtStaves(x, float64(ya+yb)/2) {
				continue
			}
			if v > best {
				best, bx = v, x
			}
		}
		xr := bx
		if xr < 0 {
			mxc := -1
			for c := range candSet {
				if c > mxc {
					mxc = c
				}
			}
			if mxc >= 0 {
				xr = mxc
			} else {
				xr = a.Left
			}
		}
		if best >= 0.7 {
			prevX = bx
		} else {
			prevX = -1
		}
		cover[[2]int{a.ID, b.ID}] = [2]float64{best, b.lineY(0, float64(xr)) - a.lineY(4, float64(xr))}
	}
	var sure []float64
	for _, cv := range cover {
		if cv[0] >= 0.95 {
			sure = append(sure, cv[1])
		}
	}
	gapMax := 0.0
	if len(sure) > 0 {
		gapMax = 1.3 * maxSlice(sure)
	}
	for k, cv := range cover {
		if float64(link[k]) < need && cv[0] >= 0.7 && cv[1] <= gapMax {
			v := int(math.Ceil(need))
			if link[k] > v {
				v = link[k]
			}
			link[k] = v
		}
	}
	systems := [][]*MLStaff{}
	cur := []*MLStaff{staves[0]}
	for ai := 0; ai+1 < len(staves); ai++ {
		a, b := staves[ai], staves[ai+1]
		if float64(link[[2]int{a.ID, b.ID}]) >= need {
			cur = append(cur, b)
		} else {
			systems = append(systems, cur)
			cur = []*MLStaff{b}
		}
	}
	systems = append(systems, cur)

	// clef pattern
	clefAt := func(st *MLStaff) string {
		best := ""
		bestN := 0
		for _, p := range [][2]uint8{{ClassClefG, 'G'}, {ClassClefF, 'F'}} {
			cid, kind := p[0], p[1]
			y0 := int(st.lineY(0, float64(st.Left)) - IL)
			y1 := int(st.lineY(4, float64(st.Left)) + IL)
			x0 := st.Left
			x1 := st.Left + int(5*IL)
			n := 0
			for y := maxI(0, y0); y < minI(cls.H, y1); y++ {
				for x := maxI(0, x0); x < minI(cls.W, x1); x++ {
					if cls.At(y, x) == cid {
						n++
					}
				}
			}
			if n > 40 && (best == "" || n > bestN) {
				best = string(kind)
				bestN = n
			}
		}
		return best
	}
	clefs := make([]string, len(staves))
	for i, s := range staves {
		clefs[i] = clefAt(s)
	}
	byClef := [][]*MLStaff{}
	cur = []*MLStaff{staves[0]}
	for i := 1; i < len(staves); i++ {
		if clefs[i-1] == "F" && clefs[i] == "G" {
			byClef = append(byClef, cur)
			cur = []*MLStaff{staves[i]}
		} else {
			cur = append(cur, staves[i])
		}
	}
	byClef = append(byClef, cur)
	anySystemLarge := false
	lensOf := func(ss [][]*MLStaff) map[int]bool {
		m := map[int]bool{}
		for _, s := range ss {
			m[len(s)] = true
		}
		return m
	}
	for _, s := range systems {
		if len(s) > 6 {
			anySystemLarge = true
		}
	}
	weak := maxLink < 2 || anySystemLarge || (len(lensOf(systems)) > 1 && len(lensOf(byClef[:len(byClef)-1])) == 1)
	if os.Getenv("OMR_DEBUG_STAVES") != "" {
		bcl := make([]int, len(byClef))
		for i, s := range byClef {
			bcl[i] = len(s)
		}
		fmt.Fprintf(os.Stderr, "DEBUG maxLink=%d anySystemLarge=%t weak=%t clefs=%v byClefLens=%v\n",
			maxLink, anySystemLarge, weak, clefs, bcl)
	}
	if weak && len(byClef) > 1 && !containsStr(clefs, "") && len(lensOf(byClef[:len(byClef)-1])) == 1 {
		systems = byClef
	}
	if allLen1(systems) && len(staves)%2 == 0 {
		systems = [][]*MLStaff{}
		for i := 0; i < len(staves); i += 2 {
			systems = append(systems, []*MLStaff{staves[i], staves[i+1]})
		}
	}
	for si, ss := range systems {
		for k, s := range ss {
			s.System = si
			s.IndexInSystem = k
		}
	}
	res.Systems = systems
	for _, b := range barlines {
		for _, s := range b.hit {
			res.Bars[s.ID] = append(res.Bars[s.ID], b.x)
		}
		if len(b.hit) > 0 {
			res.Sysbars[b.hit[0].System] = append(res.Sysbars[b.hit[0].System], SysBar{X: b.x, N: len(b.hit)})
		}
	}

	// Fallback: бары по бинарным чернилам — вертикаль, закрывающая весь стан и
	// вылезющая в межстанный разрыв. Работает и для полных баров, и для Mensurstrich
	// (как в хоровых гарнитурах: бар через верхний стан + кусок разрыва). Стебель не
	// закрывает весь стан (>=0.9 по высоте) и не вылезает в разрыв на 3+ интерлайна.
	{
		closeTo := func(xs []float64, x float64) bool {
			for _, v := range xs {
				if v-x < 3 && x-v < 3 {
					return true
				}
			}
			return false
		}
		inkAt := func(y, x int) bool {
			return inkAny.At(y, x) || inkAny.At(y, x-1) || inkAny.At(y, x+1)
		}
		for _, sys := range systems {
			x0 := int(float64(sys[0].Left) + 0.5*IL)
			x1 := int(float64(sys[0].Right) - 0.5*IL)
			var found []float64
			for _, s := range sys {
				for x := x0; x < x1; x++ {
					top := s.lineY(0, float64(x))
					bot := s.lineY(4, float64(x))
					ilEff := (bot - top) / 4
					// покрытие всего стана (top-2 .. bot+2)
					sCnt, sTot := 0, 0
					for y := int(top) - 2; y <= int(bot)+2; y++ {
						if y < 0 || y >= inkAny.H {
							continue
						}
						sTot++
						if inkAt(y, x) {
							sCnt++
						}
					}
					if sTot == 0 || float64(sCnt)/float64(sTot) < 0.9 {
						continue
					}
					// вылезание в разрыв: первые 3 интерлайна под нижней линией
					gCnt, gTot := 0, 0
					yGapEnd := int(bot) + 3 + int(3*ilEff)
					for y := int(bot) + 3; y <= yGapEnd; y++ {
						if y < 0 || y >= inkAny.H {
							continue
						}
						gTot++
						if inkAt(y, x) {
							gCnt++
						}
					}
					if gTot == 0 || float64(gCnt)/float64(gTot) < 0.3 {
						continue
					}
					if !closeTo(found, float64(x)) {
						found = append(found, float64(x))
					}
				}
			}
			for _, s := range sys {
				res.Bars[s.ID] = append(res.Bars[s.ID], float64(s.Left), float64(s.Right))
				for _, fx := range found {
					res.Bars[s.ID] = append(res.Bars[s.ID], fx)
				}
			}
		}
		for id, xs := range res.Bars {
			sort.Float64s(xs)
			var ded []float64
			for _, x := range xs {
				if !closeTo(ded, x) {
					ded = append(ded, x)
				}
			}
			res.Bars[id] = ded
		}
	}

	// --- heads
	hid := []uint8{ClassHeadBlack, ClassHeadHalf, ClassHeadWhole}
	var hcs []Component
	var hlab []int32
	if probs != nil && probs.Head != nil {
		HM := NewGridB(W, H)
		for i, v := range cls.Pix {
			hm := v == ClassHeadBlack || v == ClassHeadHalf || v == ClassHeadWhole
			if !hm && probs.Head[i] > 0.3 {
				hm = true
			}
			HM.Pix[i] = hm
		}
		all, l := Components(HM)
		hlab = l
		hcs = all[:0]
		for _, c := range all {
			if c.Cnt >= 25 {
				hcs = append(hcs, c)
			}
		}
	} else {
		hcs, hlab = CompsOf(cls, hid, 25)
	}
	var heads []*Obj
	for _, c := range hcs {
		y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		w, h := x1-x0, y1-y0
		if w < 0.7*IL || h < 0.5*IL {
			continue
		}
		// sub = cls[y0:y1, x0:x1][hlab == n]
		var counts [256]int
		for y := c.Y0; y < c.Y1; y++ {
			for x := c.X0; x < c.X1; x++ {
				if hlab[y*W+x] == int32(c.Label) {
					counts[cls.At(y, x)]++
				}
			}
		}
		if counts[ClassHeadBlack]+counts[ClassHeadHalf]+counts[ClassHeadWhole] == 0 {
			continue
		}
		kind := []string{"black", "half", "whole"}[ArgmaxI([]int{counts[ClassHeadBlack], counts[ClassHeadHalf], counts[ClassHeadWhole]})]
		st := NearestStaff(staves, (x0+x1)/2, (y0+y1)/2)
		if st == nil {
			continue
		}
		hw := 1.3 * IL
		if kind != "whole" {
			hw = 1.3 * IL
		} else {
			hw = 1.8 * IL
		}
		cols := [][2]float64{{x0, x1}}
		if w > 1.6*hw {
			// prof = (hlab==n).sum(0)
			prof := make([]int, int(x1-x0))
			for x := c.X0; x < c.X1; x++ {
				cnt := 0
				for y := c.Y0; y < c.Y1; y++ {
					if hlab[y*W+x] == int32(c.Label) {
						cnt++
					}
				}
				prof[x-c.X0] = cnt
			}
			lo, hi := int(0.3*w), int(0.7*w)
			mid := lo + ArgminI(prof[lo:hi])
			cols = [][2]float64{{x0, x0 + float64(mid)}, {x0 + float64(mid), x1}}
		}
		for _, col := range cols {
			a, b := col[0], col[1]
			// patch = hlab[y0:y1, a:b] == n
			var rows []int
			for y := c.Y0; y < c.Y1; y++ {
				any := false
				for x := int(a); x < int(b); x++ {
					if x >= W || hlab[y*W+x] == int32(c.Label) {
						if x < W {
							any = true
							break
						}
					}
				}
				if any {
					rows = append(rows, y)
				}
			}
			if len(rows) == 0 {
				continue
			}
			ty, by := float64(rows[0]), float64(rows[len(rows)-1]+1)
			xc := (a + b) / 2
			// M = fill_holes_box(patch[rows[0]:rows[-1]+1])
			subH := rows[len(rows)-1] - rows[0] + 1
			subW := int(b - a)
			P := NewGridB(subW, subH)
			for yy := 0; yy < subH; yy++ {
				for xx := 0; xx < subW; xx++ {
					if hlab[(rows[0]+yy)*W+int(a)+xx] == int32(c.Label) {
						P.Pix[yy*subW+xx] = true
					}
				}
			}
			M := FillHolesBox(P)
			// Mfull
			mfullH := int(y1-y0) + 2*ILI
			mfullW := subW
			Mfull := NewGridB(mfullW, mfullH)
			for yy := 0; yy < subH; yy++ {
				for xx := 0; xx < subW; xx++ {
					if M.At(yy, xx) {
						Mfull.Pix[(ILI+rows[0]-c.Y0+yy)*mfullW+xx] = true
					}
				}
			}
			// ellipse template 19 x ww
			ww := subW
			ellH := int(0.95 * IL)
			ell := NewGridB(ww, ellH)
			for ey := 0; ey < ellH; ey++ {
				for ex := 0; ex < ww; ex++ {
					dx := (float64(ex) - float64(ww-1)/2) / (float64(ww) / 2)
					dy := (float64(ey) - float64(ellH-1)/2) / (float64(ellH) / 2)
					if dx*dx+dy*dy <= 1 {
						ell.Pix[ey*ww+ex] = true
					}
				}
			}
			sLo := int(floorF(st.Step(xc, ty)))
			sHi := int(ceilF(st.Step(xc, by)))
			type candT struct {
				sc   float64
				step int
				yc   float64
			}
			var cand []candT
			for s := sLo; s <= sHi; s++ {
				yc := st.lineY(2, xc) + float64(s)*st.Interline(xc)/2
				r0 := int(roundF(yc-0.475*IL)) - int(y0) + ILI
				if r0 < 0 || r0+ellH > mfullH {
					continue
				}
				// sc = Mfull[r0:r0+19][ell].mean()
				scNum, scDen := 0.0, 0.0
				for ey := 0; ey < ellH; ey++ {
					for ex := 0; ex < ww; ex++ {
						if ell.At(ey, ex) {
							scDen++
							if Mfull.At(r0+ey, ex) {
								scNum++
							}
						}
					}
				}
				sc := 0.0
				if scDen > 0 {
					sc = scNum / scDen
				}
				cand = append(cand, candT{sc, s, yc})
			}
			hh := by - ty
			nh := maxI(1, int(floorF((hh-0.9*IL)/IL+0.3))+1)
			sort.SliceStable(cand, func(i, j int) bool { return cand[i].step < cand[j].step })
			// combinations
			best := -1.0
			var bestCombo []int
			k := nh
			if k > len(cand) {
				k = len(cand)
			}
			combos := combinationsOf(len(cand), k)
			for _, combo := range combos {
				ok := true
				for i := 1; i < len(combo); i++ {
					if cand[combo[i]].step-cand[combo[i-1]].step < 2 {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
				tot := 0.0
				for _, i := range combo {
					tot += cand[i].sc
				}
				if tot > best {
					best = tot
					bestCombo = combo
				}
			}
			var picked []candT
			if bestCombo != nil {
				for _, i := range bestCombo {
					if cand[i].sc >= 0.45 {
						picked = append(picked, cand[i])
					}
				}
			}
			sort.SliceStable(picked, func(i, j int) bool { return picked[i].yc < picked[j].yc })
			for _, pc := range picked {
				step := roundI(st.Step(xc, pc.yc))
				kindH := kind
				if len(picked) > 1 {
					ra, rb := int(pc.yc-0.45*IL), int(pc.yc+0.45*IL)
					var kk [3]int
					for y := maxI(int(y0), ra); y < minI(int(y1), rb); y++ {
						for x := int(a); x < int(b); x++ {
							if x >= W || hlab[y*W+x] != int32(c.Label) {
								continue
							}
							v := cls.At(y, x)
							if v == ClassHeadBlack {
								kk[0]++
							} else if v == ClassHeadHalf {
								kk[1]++
							} else if v == ClassHeadWhole {
								kk[2]++
							}
						}
					}
					if kk[0]+kk[1]+kk[2] > 0 {
						kindH = []string{"black", "half", "whole"}[ArgmaxI(kk[:])]
					}
				}
				if absI(step) > 6 {
					ya, yb := int(pc.yc), int(st.lineY(0, xc))
					if step >= 0 {
						ya, yb = int(st.lineY(4, xc)), int(pc.yc)
					}
					led := 0
					led = countLedgerRows(cls, ya, yb, int(a)-4, int(b)+4)
					if led < 2 {
						continue
					}
					// Далёкая от стана голова обязана опираться на цепочку добавочных линий,
					// идущих от стана с шагом в интерлайн. Случайные «ledger»-пиксели рядом с
					// глифом (штиль и флажок ноты из обозначения темпа, текст) её не образуют.
					if !ledgerChainSupports(cls, ya, yb, int(a)-4, int(b)+4, step >= 0, absI(step)) {
						continue
					}
				}
				shape := map[string]string{"black": "NOTEHEAD_BLACK", "half": "NOTEHEAD_VOID", "whole": "NOTEHEAD_WHOLE"}[kindH]
				o := NewObj("head", pc.yc-IL/2, a, pc.yc+IL/2, b)
				o.Staff = st.ID
				o.Step = step
				o.Hk = kindH
				o.Pitch = float64(step)
				o.Shape = shape
				o.Cx, o.Cy = (a+b)/2, pc.yc
				heads = append(heads, o)
			}
		}
	}

	// --- stems
	scs, _ := CompsOf(cls, []uint8{ClassStem}, 15)
	var stems []*Obj
	for _, c := range scs {
		y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		if y1-y0 < 1.5*IL || x1-x0 > 0.5*IL {
			continue
		}
		stems = append(stems, NewObj("stem", y0, x0, y1, x1))
	}
	// --- beams / flags
	beamMask := maskOf(cls, ClassBeam)
	bcsBeam, blab := Components(beamMask)
	keep := make([]bool, len(bcsBeam)+2)
	for _, c := range bcsBeam {
		y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		hit := 0
		for _, s := range stems {
			if x0-3 <= s.Cx && s.Cx <= x1+3 && (absf(s.Y0-y0) < 1.5*IL || absf(s.Y1-y1) < 1.5*IL || s.Y0-3 <= (y0+y1)/2 && (y0+y1)/2 <= s.Y1+3) {
				hit++
			}
		}
		// толщина луча
		var colSums []float64
		for x := c.X0; x <= c.X1; x++ {
			cnt := 0
			for y := c.Y0; y <= c.Y1; y++ {
				if y < H && x < W && blab[y*W+x] == int32(c.Label) {
					cnt++
				}
			}
			if cnt > 0 {
				colSums = append(colSums, float64(cnt))
			}
		}
		thick := 0.0
		if len(colSums) > 0 {
			thick = MedianF(colSums)
		}
		keep[c.Label] = hit >= 2 && x1-x0 >= 1.0*IL && thick >= 0.3*IL
	}
	for i, v := range beamMask.Pix {
		if v {
			beamMask.Pix[i] = keep[blab[i]] && v
		}
	}
	res.BeamValid = beamMask
	res.Stems = stems
	fcs, _ := CompsOf(cls, []uint8{ClassFlag}, 30)
	var flags []*Obj
	for _, c := range fcs {
		if float64(c.Y1-c.Y0) >= 1.3*IL {
			flags = append(flags, NewObj("flag", float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)))
		}
	}

	// --- attach heads to stems
	used := map[int]bool{}
	touches := func(s *Obj, h *Obj) bool {
		return (h.X0-0.45*IL <= s.Cx && s.Cx <= h.X1+0.45*IL) && (s.Y0-0.7*IL <= h.Cy && h.Cy <= s.Y1+0.7*IL)
	}
	direct := map[int]map[int]bool{}
	for _, s := range stems {
		for _, h := range heads {
			if touches(s, h) {
				if direct[h.ID] == nil {
					direct[h.ID] = map[int]bool{}
				}
				direct[h.ID][s.ID] = true
			}
		}
	}
	for _, s := range stems {
		var att []*Obj
		for _, h := range heads {
			if !used[h.ID] && touches(s, h) {
				att = append(att, h)
			}
		}
		if len(att) == 0 {
			continue
		}
		grow := true
		for grow {
			grow = false
			for _, h := range heads {
				// Python: `direct[h.id] - {s.id}` — множественная разность, истинна, если у головы есть
				// СВОЙ штиль, отличный от s (даже если среди прочих там и сам s — голова, касающаяся
				// одновременно s и чужого штиля, всё равно "занята" другим голосом). Старая проверка
				// `len(direct[h.ID])>0 && !direct[h.ID][s.ID]` пропускала этот случай: она требовала
				// ОТСУТСТВИЯ s.ID в direct[h.ID], поэтому голова, касающаяся s И другого штиля,
				// ошибочно прирастала к аккорду s (путая голоса/аккорды на плотных партиях).
				if containsObj(att, h) || used[h.ID] || hasOtherStem(direct[h.ID], s.ID) || h.Hk == "whole" {
					continue
				}
				ok := false
				for _, a := range att {
					if (absf(h.Cy-a.Cy) <= 1.3*IL && absf(h.Cx-a.Cx) <= 1.4*IL) ||
						(absf(h.Cy-a.Cy) <= 3.2*IL && absf(h.Cx-a.Cx) <= 0.5*IL) {
						ok = true
						break
					}
				}
				if ok && h.X0-1.5*IL <= s.Cx && s.Cx <= h.X1+1.5*IL {
					att = append(att, h)
					grow = true
				}
			}
		}
		topH, botH := att[0].Cy, att[0].Cy
		for _, h := range att {
			if h.Cy < topH {
				topH = h.Cy
			}
			if h.Cy > botH {
				botH = h.Cy
			}
		}
		up := (topH - s.Y0) > (s.Y1 - botH)
		tip := s.Y0
		if !up {
			tip = s.Y1
		}
		x := int(roundF(s.Cx))
		// лучи у кончика
		col := make([]bool, H)
		for y := 0; y < H; y++ {
			for xx := maxI(0, x-6); xx < minI(W, x+7); xx++ {
				if beamMask.At(y, xx) {
					col[y] = true
					break
				}
			}
		}
		var ya, yb int
		if up {
			ya, yb = int(tip-0.7*IL), int(tip+3*IL)
		} else {
			ya, yb = int(tip-3*IL), int(tip+0.7*IL)
		}
		beamIDs := map[int]bool{}
		if yb >= ya {
			for yy := maxI(0, ya); yy < minI(H, yb); yy++ {
				for xx := maxI(0, x-6); xx < minI(W, x+7); xx++ {
					if beamMask.At(yy, xx) && blab[yy*W+xx] != 0 {
						beamIDs[int(blab[yy*W+xx])] = true
					}
				}
			}
		}
		// число лучей по runs
		nb := beamRunsInWindow(col, ya, yb, H, int(0.3*IL))
		nf := 0
		for _, f := range flags {
			if absf(f.X0-s.Cx) < 0.8*IL && f.Y0-0.5*IL <= tip && tip <= f.Y1+0.5*IL {
				v := 1 + int(maxf(0, f.H-3.2*IL)/(0.9*IL))
				if v > nf {
					nf = v
				}
			}
		}
		if nf > 0 {
			nb = 0
		}
		if nb == 0 && nf == 0 {
			// through-поиск вдоль штиля
			yy := int(tip)
			gap := 0
			dirn := -1
			if !up {
				dirn = 1
			}
			reach := int(9 * IL)
			for i := 0; i < reach; i++ {
				yy += dirn
				if yy < 0 || yy >= H {
					break
				}
				rowAny := false
				for xx := maxI(0, x-2); xx < minI(W, x+3); xx++ {
					if beamMask.At(yy, xx) {
						rowAny = true
						break
					}
				}
				if rowAny {
					run := 0
					for yy >= 0 && yy < H {
						any := false
						for xx := maxI(0, x-2); xx < minI(W, x+3); xx++ {
							if beamMask.At(yy, xx) {
								any = true
								break
							}
						}
						if !any {
							break
						}
						run++
						yy += dirn
					}
					if run >= int(0.3*IL) {
						nb = 1
						tip = float64(yy)
						// bwin = (slice(min(yy, yy-dirn*run), max(yy, yy-dirn*run)+1), slice(max(0,x-6), x+7))
						// beam_ids пересчитывается по ОКНУ НАЙДЕННОГО ЛУЧА, а не по исходному ya/yb-окну
						// (которое для through-поиска вообще не содержало луч — иначе nb был бы != 0).
						beamIDs = beamIDsInRun(beamMask, blab, x, yy, dirn, run, W, H)
					}
					break
				}
				through := false
				for xx := maxI(0, x-2); xx < minI(W, x+3); xx++ {
					v := cls.At(maxI(0, minI(H-1, yy)), xx)
					if v == ClassStem || v == ClassStaff || v == ClassLedger || v == ClassBarline {
						through = true
						break
					}
				}
				if through {
					gap = 0
				} else {
					gap++
					if gap > 3 {
						break
					}
				}
			}
		}
		st := NearestStaff(staves, s.Cx, (topH+botH)/2)
		if st == nil {
			continue
		}
		void := true
		for _, h := range att {
			if h.Hk == "black" {
				void = false
				break
			}
		}
		void = void && !(nb > 0 || nf > 0)
		ch := &Chord{
			X:       meanObjCx(att),
			StemX:   FP(s.Cx),
			Tip:     FP(tip),
			Up:      BP(up),
			Heads:   att,
			Flags:   nf,
			Beams:   minI(nb, 3),
			Stem:    IP(s.ID),
			Void:    void,
			BeamIDs: beamIDs,
			Alters:  map[int]string{},
		}
		if nb == 0 {
			ch.BeamIDs = map[int]bool{}
		}
		res.Chords[st.ID] = append(res.Chords[st.ID], ch)
		for _, h := range att {
			used[h.ID] = true
		}
	}
	res = mergeDuplicateStems(res)
	res = splitSeconds(res)
	res = mergeInvertedOctaveSplit(res)
	// stemless heads
	for _, h := range heads {
		if used[h.ID] {
			continue
		}
		// полая голова без штиля прямо под аккордом полых нот со штилем вниз — нижняя нота октавного удвоения
		// (бас-divisi: B♭2 и B♭1 на одном штиле); штиль до неё не дотянулся (его рвёт слог текста или леджер)
		if h.Hk == "half" {
			var owner *Chord
			for _, c := range res.Chords[h.Staff] {
				if c.StemX == nil || c.Up == nil || *c.Up || !c.Void || len(c.Heads) == 0 || absf(*c.StemX-h.Cx) > 0.9*IL {
					continue
				}
				low := c.Heads[0].Cy
				for _, ch := range c.Heads {
					if ch.Cy > low {
						low = ch.Cy
					}
				}
				if d := h.Cy - low; d >= 2.5*IL && d <= 3.8*IL {
					owner = c
					break
				}
			}
			if owner != nil {
				owner.Heads = append(owner.Heads, h)
				continue
			}
		}
		var grp *Chord
		for _, c := range res.Chords[h.Staff] {
			if c.StemX == nil && absf(c.X-h.Cx) < IL {
				grp = c
				break
			}
		}
		if grp != nil {
			grp.Heads = append(grp.Heads, h)
			continue
		}
		ch := &Chord{
			X: h.Cx, StemX: nil, Tip: nil, Up: nil, Heads: []*Obj{h},
			Flags: 0, Beams: 0, Stem: nil, Void: h.Hk != "black",
			Whole: h.Hk == "whole", StemlessKind: h.Hk,
			Alters: map[int]string{},
		}
		res.Chords[h.Staff] = append(res.Chords[h.Staff], ch)
	}
	// cue-size notes
	var widths []float64
	for _, lst := range res.Chords {
		for _, c := range lst {
			for _, h := range c.Heads {
				widths = append(widths, h.X1-h.X0)
			}
		}
	}
	if len(widths) >= 20 {
		wMed := MedianF(widths)
		for sid := range res.Chords {
			var kept []*Chord
			for _, c := range res.Chords[sid] {
				drop := true
				for _, h := range c.Heads {
					if !((h.X1-h.X0 < 0.72*wMed && (h.Pitch <= -9)) || h.X1-h.X0 < 0.6*wMed) {
						drop = false
						break
					}
				}
				if !drop {
					kept = append(kept, c)
				}
			}
			res.Chords[sid] = kept
		}
	}

	// --- dots, accidentals
	dcs, _ := CompsOf(cls, []uint8{ClassDot}, 20)
	var dots []Component
	for _, d := range dcs {
		h := float64(d.Y1 - d.Y0)
		w := float64(d.X1 - d.X0)
		if 0.25*IL <= h && h <= 0.9*IL && 0.25*IL <= w && w <= 0.9*IL {
			dots = append(dots, d)
		}
	}
	accIDs := []uint8{ClassSharp, ClassFlat, ClassNatural, ClassKeySharp, ClassKeyFlat}
	AM := Isin(cls, accIDs)
	AMc := Closing(Closing(AM, 5, 0), 3, 1)
	acs, alab := Components(AMc)
	firstX := map[int]float64{}
	for sid, lst := range res.Chords {
		mn := 1e9
		for _, c := range lst {
			if c.X < mn {
				mn = c.X
			}
		}
		firstX[sid] = mn
	}
	var accs []*Obj
	type glyphT struct {
		o        *Obj
		st       *MLStaff
		eligible bool
		nearHead bool
	}
	var glyphs []glyphT
	for _, c := range acs {
		y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		if y1-y0 < 1.3*IL || x1-x0 < 0.3*IL || x1-x0 > 1.6*IL || y1-y0 > 4.5*IL {
			continue
		}
		var counts [256]int
		for y := c.Y0; y < c.Y1; y++ {
			for x := c.X0; x < c.X1; x++ {
				if alab[y*W+x] == int32(c.Label) && AM.At(y, x) {
					counts[cls.At(y, x)]++
				}
			}
		}
		subSize := counts[ClassSharp] + counts[ClassFlat] + counts[ClassNatural] + counts[ClassKeySharp] + counts[ClassKeyFlat]
		if subSize < 25 {
			continue
		}
		votes := []int{
			counts[ClassSharp] + counts[ClassKeySharp],
			counts[ClassFlat] + counts[ClassKeyFlat],
			counts[ClassNatural],
		}
		shape := []string{"SHARP", "FLAT", "NATURAL"}[ArgmaxI(votes)]
		cy := accidentalCy(shape, y0, y1, c, alab, AM, W)
		st := NearestStaff(staves, (x0+x1)/2, cy)
		nearHead := false
		for _, lst := range res.Chords {
			for _, ch := range lst {
				for _, h := range ch.Heads {
					if h.X0-3.0*IL < x1 && x1 <= h.X0+4 && absf(cy-h.Cy) < 0.75*IL {
						nearHead = true
					}
				}
			}
		}
		fx := 1e9
		if st != nil {
			if v, ok := firstX[st.ID]; ok {
				fx = v
			}
		}
		eligible := st != nil && x1 < fx-0.6*IL && x0 < float64(st.Left)+12*IL && shape != "NATURAL"
		nearClef := st != nil && x0 < float64(st.Left)+12*IL && shape != "NATURAL"
		o := NewObj("alter", y0, x0, y1, x1)
		o.Shape = shape
		o.Acy = cy
		o.NearClef = nearClef
		glyphs = append(glyphs, glyphT{o, st, eligible, nearHead})
	}
	// key runs near clef
	keyRun := map[int]bool{}
	{
		runs := map[[2]int][]*Obj{} // (sid, shape) -> glyphs
		runKey := func(sid int, shape string) [2]int { return [2]int{sid, len(shape)} }
		for _, g := range glyphs {
			if g.o.NearClef {
				k := [2]int{g.st.ID, len(g.o.Shape)}
				_ = runKey
				runs[k] = append(runs[k], g.o)
			}
		}
		for k, lst := range runs {
			sort.SliceStable(lst, func(i, j int) bool { return lst[i].X0 < lst[j].X0 })
			st := staffByID(staves, k[0])
			if len(lst) >= 2 && lst[0].X0 < float64(st.Left)+8*IL {
				all := true
				for i := 1; i < len(lst); i++ {
					if lst[i].X0-lst[i-1].X1 >= 2.0*IL {
						all = false
						break
					}
				}
				if all {
					for _, o := range lst {
						keyRun[o.ID] = true
					}
					// удалить головы внутри боксов ключа
					var boxes [][4]float64
					for _, o := range lst {
						boxes = append(boxes, [4]float64{o.X0 - 0.3*IL, o.X1 + 0.3*IL, o.Y0 - 0.3*IL, o.Y1 + 0.3*IL})
					}
					var kept []*Chord
					for _, ch := range res.Chords[k[0]] {
						drop := true
						for _, h := range ch.Heads {
							inside := false
							for _, bx := range boxes {
								if bx[0] <= h.Cx && h.Cx <= bx[1] && bx[2] <= h.Cy && h.Cy <= bx[3] {
									inside = true
									break
								}
							}
							if !inside {
								drop = false
								break
							}
						}
						if !drop {
							kept = append(kept, ch)
						}
					}
					res.Chords[k[0]] = kept
				}
			}
		}
	}
	var glyphs2 []glyphT
	for _, g := range glyphs {
		g.eligible = g.eligible || keyRun[g.o.ID]
		glyphs2 = append(glyphs2, g)
	}
	glyphs = glyphs2
	// runs of eligible glyphs before first note
	inRun := map[int]bool{}
	{
		runs := map[[2]int][]*Obj{}
		for _, g := range glyphs {
			if g.eligible && g.st != nil {
				k := [2]int{g.st.ID, len(g.o.Shape)}
				runs[k] = append(runs[k], g.o)
			}
		}
		for _, lst := range runs {
			sort.SliceStable(lst, func(i, j int) bool { return lst[i].X0 < lst[j].X0 })
			if len(lst) >= 2 {
				all := true
				for i := 1; i < len(lst); i++ {
					if lst[i].X0-lst[i-1].X1 >= 2.0*IL {
						all = false
						break
					}
				}
				if all {
					for _, o := range lst {
						inRun[o.ID] = true
					}
				}
			}
		}
	}
	// same glyphs at same x on every staff of a system
	for _, system := range res.Systems {
		if len(system) < 2 {
			continue
		}
		var per [][]*Obj
		for _, st := range system {
			var lst []*Obj
			for _, g := range glyphs {
				if g.eligible && g.st != nil && g.st.ID == st.ID {
					lst = append(lst, g.o)
				}
			}
			sort.SliceStable(lst, func(i, j int) bool { return lst[i].X0 < lst[j].X0 })
			per = append(per, lst)
		}
		if len(per[0]) == 0 {
			continue
		}
		same := true
		for q := 1; q < len(per); q++ {
			if len(per[q]) != len(per[0]) {
				same = false
				break
			}
			for i := range per[0] {
				if absf(per[0][i].X0-per[q][i].X0) >= IL || per[0][i].Shape != per[q][i].Shape {
					same = false
					break
				}
			}
			if !same {
				break
			}
		}
		if same {
			for _, lst := range per {
				for _, o := range lst {
					inRun[o.ID] = true
				}
			}
		}
	}
	for _, g := range glyphs {
		if g.eligible && g.st != nil && (inRun[g.o.ID] || !g.nearHead) {
			o := NewObj("key", g.o.Y0, g.o.X0, g.o.Y1, g.o.X1)
			o.Sign = 1
			if g.o.Shape == "FLAT" {
				o.Sign = -1
			}
			res.Keys[g.st.ID] = append(res.Keys[g.st.ID], o)
		} else {
			accs = append(accs, g.o)
		}
	}
	// attach dots to heads
	for _, lst := range res.Chords {
		for _, ch := range lst {
			for _, h := range ch.Heads {
				for _, d := range dots {
					dx := float64(d.X0+d.X1) / 2
					dy := float64(d.Y0+d.Y1) / 2
					if h.X1-2 < dx && dx < h.X1+2.2*IL && absf(dy-h.Cy) < 0.8*IL {
						ch.Dots = 1
						if ch.DotHeads == nil {
							ch.DotHeads = map[int]bool{}
						}
						ch.DotHeads[h.ID] = true
					}
				}
			}
		}
	}
	// key signature consistency
	for _, system := range res.Systems {
		var counts []int
		for _, st := range system {
			counts = append(counts, len(res.Keys[st.ID]))
		}
		uniq := map[int]bool{}
		for _, c := range counts {
			uniq[c] = true
		}
		if len(system) > 1 && len(uniq) > 1 {
			for _, st := range system {
				for _, kobj := range res.Keys[st.ID] {
					shp := "SHARP"
					if kobj.Sign < 0 {
						shp = "FLAT"
					}
					o := NewObj("alter", kobj.Y0, kobj.X0, kobj.Y1, kobj.X1)
					o.Shape = shp
					o.Acy = kobj.Cy
					if shp == "FLAT" {
						o.Acy = kobj.Cy + 0.35*kobj.H/2
					}
					accs = append(accs, o)
				}
				delete(res.Keys, st.ID)
			}
		}
	}
	// read_key_signatures
	res, accs = applyKeySignatures(cls, res, accs)
	// attach accidentals to heads
	{
		var allHeads []struct {
			ch *Chord
			h  *Obj
		}
		for _, lst := range res.Chords {
			for _, ch := range lst {
				for _, h := range ch.Heads {
					allHeads = append(allHeads, struct {
						ch *Chord
						h  *Obj
					}{ch, h})
				}
			}
		}
		var remaining []*Obj
		for _, a := range accs {
			type candT struct {
				d  float64
				ch *Chord
				h  *Obj
			}
			var cand []candT
			for _, ah := range allHeads {
				if ah.h.X0-3.0*IL < a.X1 && a.X1 <= ah.h.X0+4 && absf(a.Acy-ah.h.Cy) < 1.0*IL {
					cand = append(cand, candT{absf(a.Acy - ah.h.Cy), ah.ch, ah.h})
				}
			}
			if len(cand) == 0 {
				remaining = append(remaining, a)
				continue
			}
			sort.SliceStable(cand, func(i, j int) bool { return cand[i].d < cand[j].d })
			if len(cand) > 1 && cand[1].d-cand[0].d < 0.4*IL && cand[1].h.ID != cand[0].h.ID {
				res.Amb = append(res.Amb, Amb{Shape: a.Shape, Pairs: [][2]any{{cand[0].ch, cand[0].h}, {cand[1].ch, cand[1].h}}})
			} else {
				cand[0].ch.Alters[cand[0].h.ID] = a.Shape
			}
		}
		accs = remaining
	}

	// --- rests
	restDefs := [][2]any{{uint8(ClassRestLong), "long"}, {uint8(ClassRestQuarter), "QUARTER_REST"}, {uint8(ClassRestShort), "short"}}
	for _, rd := range restDefs {
		cid, kind := rd[0].(uint8), rd[1].(string)
		rcs, _ := CompsOf(cls, []uint8{cid}, 15)
		for _, c := range rcs {
			y0, x0, y1, x1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
			st := NearestStaff(staves, (x0+x1)/2, (y0+y1)/2)
			if st == nil {
				continue
			}
			off := absf((y0+y1)/2 - st.lineY(2, (x0+x1)/2))
			if off > (ternaryF(kind == "long", 1.6*IL, 2.5*IL)) || (x1-x0) > 2*IL {
				continue
			}
			shape := kind
			if kind == "long" {
				if !(0.8*IL <= x1-x0 && x1-x0 <= 1.8*IL && 0.3*IL <= y1-y0 && y1-y0 <= 0.8*IL) {
					continue
				}
				xm := (x0 + x1) / 2
				top := st.lineY(0, xm)
				gap := (st.lineY(4, xm) - st.lineY(0, xm)) / 4
				offF := func(y float64) float64 {
					t := (y - top) / gap
					return absf(t - roundF(t))
				}
				if offF(y0) < offF(y1) {
					shape = "WHOLE_REST"
				} else {
					shape = "HALF_REST"
				}
			} else if kind == "QUARTER_REST" {
				if !(1.8*IL <= y1-y0 && y1-y0 <= 3.6*IL) {
					continue
				}
			} else if kind == "short" {
				if y1-y0 < 2.6*IL {
					shape = "EIGHTH_REST"
				} else {
					shape = "ONE_16TH_REST"
				}
			}
			o := NewObj("rest", y0, x0, y1, x1)
			o.Shape = shape
			o.Staff = st.ID
			o.Pitch = st.Step((x0+x1)/2, (y0+y1)/2)
			res.Rests[st.ID] = append(res.Rests[st.ID], o)
		}
	}
	// слитные фрагменты пауз
	for sid, lst := range res.Rests {
		sort.SliceStable(lst, func(i, j int) bool {
			return (lst[i].X1-lst[i].X0)*(lst[i].Y1-lst[i].Y0) > (lst[j].X1-lst[j].X0)*(lst[j].Y1-lst[j].Y0)
		})
		var kept []*Obj
		for _, o := range lst {
			var twin *Obj
			for _, k := range kept {
				if k.Shape == o.Shape && (minf(k.X1, o.X1)-maxf(k.X0, o.X0) > 0.5*minf(k.X1-k.X0, o.X1-o.X0) ||
					(maxf(k.X0, o.X0)-minf(k.X1, o.X1) < 0.3*IL && maxf(k.X1, o.X1)-minf(k.X0, o.X0) < 1.0*IL)) {
					twin = k
					break
				}
			}
			if twin != nil {
				twin.X0, twin.X1 = minf(twin.X0, o.X0), maxf(twin.X1, o.X1)
				twin.Y0, twin.Y1 = minf(twin.Y0, o.Y0), maxf(twin.Y1, o.Y1)
				twin.Cx, twin.Cy = (twin.X0+twin.X1)/2, (twin.Y0+twin.Y1)/2
				continue
			}
			kept = append(kept, o)
		}
		res.Rests[sid] = kept
	}
	// dotted rests
	headDots := map[[2]int]bool{}
	for _, lst := range res.Chords {
		for _, ch := range lst {
			for _, h := range ch.Heads {
				if ch.DotHeads != nil && ch.DotHeads[h.ID] {
					for _, d := range dots {
						dx := float64(d.X0+d.X1) / 2
						dy := float64(d.Y0+d.Y1) / 2
						if h.X1-2 < dx && dx < h.X1+2.2*IL && absf(dy-h.Cy) < 0.8*IL {
							headDots[[2]int{d.X0, d.Y0}] = true
						}
					}
				}
			}
		}
	}
	for _, lst := range res.Rests {
		for _, o := range lst {
			if o.Shape != "EIGHTH_REST" && o.Shape != "ONE_16TH_REST" && o.Shape != "QUARTER_REST" && o.Shape != "HALF_REST" {
				continue
			}
			for _, d := range dots {
				if headDots[[2]int{d.X0, d.Y0}] {
					continue
				}
				dx := float64(d.X0+d.X1) / 2
				dy := float64(d.Y0+d.Y1) / 2
				if o.X1-2 < dx && dx < o.X1+1.3*IL && o.Y0-0.6*IL < dy && dy < o.Cy+0.3*IL {
					o.Dots = 1
					break
				}
			}
		}
	}

	// --- clefs and time sig
	for _, p := range [][2]any{{uint8(ClassClefG), "TREBLE"}, {uint8(ClassClefF), "BASS"}} {
		cid, kind := p[0].(uint8), p[1].(string)
		ccs, _ := CompsOf(cls, []uint8{cid}, 40)
		for _, c := range ccs {
			st := NearestStaff(staves, float64(c.X0+c.X1)/2, float64(c.Y0+c.Y1)/2)
			if st != nil {
				o := NewObj("clef", float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1))
				o.Kindc = kind
				res.Clefs[st.ID] = append(res.Clefs[st.ID], o)
			}
		}
	}
	tcs, _ := CompsOf(cls, []uint8{ClassTimesig}, 30)
	for _, c := range tcs {
		st := NearestStaff(staves, float64(c.X0+c.X1)/2, float64(c.Y0+c.Y1)/2)
		if st != nil {
			res.Timesig[st.ID] = append(res.Timesig[st.ID], NewObj("time", float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)))
		}
	}
	// common/cut time
	var sym []string
	for sid, ts := range res.Timesig {
		var st *MLStaff
		for _, s := range staves {
			if s.ID == sid {
				st = s
				break
			}
		}
		if st == nil {
			continue
		}
		var ts0 []*Obj
		for _, t := range ts {
			if t.X0 < float64(st.Left)+15*IL {
				ts0 = append(ts0, t)
			}
		}
		if len(ts0) > 0 {
			y0, y1, x0, x1 := ts0[0].Y0, ts0[0].Y1, ts0[0].X0, ts0[0].X1
			for _, t := range ts0 {
				y0 = minf(y0, t.Y0)
				y1 = maxf(y1, t.Y1)
				x0 = minf(x0, t.X0)
				x1 = maxf(x1, t.X1)
			}
			if y1-y0 < 2.8*IL && x1-x0 < 2.0*IL {
				sym = append(sym, "common")
			} else {
				sym = append(sym, "digits")
			}
		}
	}
	if len(sym) > 0 {
		cnt := map[string]int{}
		for _, s := range sym {
			cnt[s]++
		}
		best, bestN := "", -1
		for s, n := range cnt {
			if n > bestN {
				best, bestN = s, n
			}
		}
		res.TimeSymbol = best
	}
	// stemless heads inside time signature
	for sid, ts := range res.Timesig {
		var kept []*Chord
		for _, ch := range res.Chords[sid] {
			if ch.StemX != nil {
				kept = append(kept, ch)
				continue
			}
			inside := false
			for _, t := range ts {
				if len(ch.Heads) > 0 && t.X0-0.5*IL <= ch.X && ch.X <= t.X1+0.5*IL && t.Y0-IL <= ch.Heads[0].Cy && ch.Heads[0].Cy <= t.Y1+IL {
					inside = true
					break
				}
			}
			if !inside {
				kept = append(kept, ch)
			}
		}
		res.Chords[sid] = kept
	}
	res.Accs = accs
	return res
}

// accidentalCy — symbols.py extract: вертикальный центр акциденции (строки ~511-516).
//
//	cy = (y0+y1)/2 + (0.35*(y1-y0)/2 if shape == 'FLAT' else 0)
//	if shape in ('SHARP', 'NATURAL'):
//	    widths = reg.sum(1)                                   # reg — локальный вырез компоненты, y0-based
//	    wide = np.nonzero(widths >= 0.7*widths.max())[0]       # индексы ОТНОСИТЕЛЬНО y0, не абсолютные
//	    if len(wide) >= 2 and wide[-1]-wide[0] >= 0.5*IL:
//	        cy = y0 + (wide[0]+wide[-1])/2
func accidentalCy(shape string, y0, y1 float64, c Component, alab []int32, am *GridB, w int) float64 {
	cy := (y0 + y1) / 2
	if shape == "FLAT" {
		cy = (y0+y1)/2 + 0.35*(y1-y0)/2
	}
	if shape == "SHARP" || shape == "NATURAL" {
		var wide []int
		maxw := 0
		for y := c.Y0; y < c.Y1; y++ {
			wcnt := 0
			for x := c.X0; x < c.X1; x++ {
				if alab[y*w+x] == int32(c.Label) && am.At(y, x) {
					wcnt++
				}
			}
			if wcnt > maxw {
				maxw = wcnt
			}
		}
		for y := c.Y0; y < c.Y1; y++ {
			wcnt := 0
			for x := c.X0; x < c.X1; x++ {
				if alab[y*w+x] == int32(c.Label) && am.At(y, x) {
					wcnt++
				}
			}
			// индекс ОТНОСИТЕЛЬНО y0=c.Y0 (как np.nonzero на локальном reg), не абсолютный y
			if float64(wcnt) >= 0.7*float64(maxw) {
				wide = append(wide, y-c.Y0)
			}
		}
		if len(wide) >= 2 && wide[len(wide)-1]-wide[0] >= int(0.5*IL) {
			cy = y0 + float64(wide[0]+wide[len(wide)-1])/2
		}
	}
	return cy
}

// beamRunsInWindow — symbols.py extract: nb-часть (строки ~366-373).
//
//	seg = col[max(0,ya):max(0,yb)]
//	edges_ = np.diff(np.concatenate([[0], seg.astype(np.int8), [0]]))
//	runs_ = np.nonzero(edges_ == -1)[0] - np.nonzero(edges_ == 1)[0]
//	nb = int(np.sum(runs_ >= 0.3*IL))
//
// numpy-срез клиппирует ОБЕ границы молча (col[a:b] при b>len(col) не падает, просто
// обрезается до len(col)) — здесь это воспроизведено явно через min(H, yb), а не только max(0, ya).
func beamRunsInWindow(col []bool, ya, yb, h, thresh int) int {
	if yb < ya {
		return 0
	}
	yLo := maxI(0, ya)
	yHi := minI(h, yb)
	seg := make([]int, maxI(0, yHi-yLo))
	for i := range seg {
		if col[yLo+i] {
			seg[i] = 1
		}
	}
	return countRuns(seg, thresh)
}

// beamIDsInRun — symbols.py extract (строка 398): bwin для through-поиска луча.
//
//	bwin = (slice(min(yy, yy-dirn*run), max(yy, yy-dirn*run)+1), slice(max(0,x-6), x+7))
//	beam_ids = set(int(v) for v in np.unique(blab[bwin][beam_mask[bwin]]) if v)
//
// yy — позиция ПОСЛЕ последнего совпавшего ряда (цикл уже сделал yy += dirn на выходе),
// yy-dirn*run — позиция ПЕРВОГО совпавшего ряда.
func beamIDsInRun(beamMask *GridB, blab []int32, x, yy, dirn, run, w, h int) map[int]bool {
	yStart := yy - dirn*run
	lo := minI(yy, yStart)
	hi := maxI(yy, yStart) + 1
	out := map[int]bool{}
	for byy := maxI(0, lo); byy < minI(h, hi); byy++ {
		for bxx := maxI(0, x-6); bxx < minI(w, x+7); bxx++ {
			if beamMask.At(byy, bxx) && blab[byy*w+bxx] != 0 {
				out[int(blab[byy*w+bxx])] = true
			}
		}
	}
	return out
}

// linkThreshold — symbols.py extract (строка 131): need = max(1, 0.3*max(link.values(), default=1)).
// Остаётся float64 — вызывающий код сравнивает его с int (link[k] < need, >= need) напрямую,
// без округления до int на входе (Go раньше делал int(0.3*maxLink), теряя дробную часть).
func linkThreshold(maxLink int) float64 {
	need := 0.3 * float64(maxLink)
	if need < 1 {
		need = 1
	}
	return need
}

// countLedgerRows — symbols.py extract (строка 309):
//
//	led = (cls[max(0, ya_):yb_, int(a)-4:int(b)+4] == CID['ledger']).any(1).sum()
//
// numpy-срез клиппирует ОБЕ границы молча (и по y, и по x), даже если ya_<0, yb_>H,
// a-4<0 или b+4>W. Без явного min(..., H)/min(..., W) здесь Go паниковал бы index out of
// range на голове под станом у нижнего/правого края страницы.
func countLedgerRows(cls *Grid8, ya, yb, xa, xb int) int {
	led := 0
	for y := maxI(0, ya); y < minI(cls.H, yb); y++ {
		any := false
		for x := maxI(0, xa); x < minI(cls.W, xb); x++ {
			if cls.At(y, x) == ClassLedger {
				any = true
				break
			}
		}
		if any {
			led++
		}
	}
	return led
}

// ledgerChainSupports проверяет, что между станом и головой на шаге |step| (>6) есть цепочка
// из отдельных добавочных линий: число различных линий не меньше (|step|-4)/2-1 (допуск на
// одну потерянную линию), а ближайшая к стану линия начинается не дальше 2 интерлайнов от неё.
// ya..yb — вертикальный диапазон между головой и крайней линией стана (как в countLedgerRows),
// below — голова под станом (стан сверху диапазона).
func ledgerChainSupports(cls *Grid8, ya, yb, xa, xb int, below bool, absStep int) bool {
	need := (absStep-4)/2 - 1
	if need < 1 {
		return true
	}
	var runs [][2]int // [начало, конец) подряд идущих строк с ledger-пикселями
	in := false
	start := 0
	for y := maxI(0, ya); y < minI(cls.H, yb); y++ {
		any := false
		for x := maxI(0, xa); x < minI(cls.W, xb); x++ {
			if cls.At(y, x) == ClassLedger {
				any = true
				break
			}
		}
		if any && !in {
			in, start = true, y
		} else if !any && in {
			in = false
			runs = append(runs, [2]int{start, y})
		}
	}
	if in {
		runs = append(runs, [2]int{start, minI(cls.H, yb)})
	}
	if len(runs) < need {
		return false
	}
	// Ближайшая к стану линия: стан сверху диапазона, если голова под ним, иначе снизу.
	near := runs[len(runs)-1]
	gap := float64(yb - near[1])
	if below {
		near = runs[0]
		gap = float64(near[0] - ya)
	}
	return gap <= 2*IL
}

// mergeInvertedOctaveSplit склеивает октавный аккорд бас-divisi, который разорвался на два аккорда с «перевёрнутыми»
// штилями: сверху аккорд со штилем вниз, прямо под ним (тот же столбец) одиночная голова со штилем вверх. Настоящие
// два голоса устроены наоборот — штиль вверх у верхнего, вниз у нижнего, — так что нижняя голова над которой штиль
// «вверх» — это обрывок общего штиля (его рвёт слог текста или леджер), а не отдельная нота.
func mergeInvertedOctaveSplit(res *Result) *Result {
	for sid, lst := range res.Chords {
		drop := map[*Chord]bool{}
		for _, low := range lst {
			if low.Up == nil || !*low.Up || len(low.Heads) != 1 || low.Beams > 0 || low.Flags > 0 || drop[low] {
				continue
			}
			for _, top := range lst {
				if top == low || top.Up == nil || *top.Up || len(top.Heads) == 0 || drop[top] || absf(top.X-low.X) > 0.6*IL {
					continue
				}
				bot := top.Heads[0].Cy
				for _, h := range top.Heads {
					if h.Cy > bot {
						bot = h.Cy
					}
				}
				d := low.Heads[0].Cy - bot
				if d < 2.5*IL || d > 3.8*IL || top.Void != low.Void || top.Beams != low.Beams || top.Flags != low.Flags {
					continue
				}
				top.Heads = append(top.Heads, low.Heads[0])
				drop[low] = true
				break
			}
		}
		if len(drop) == 0 {
			continue
		}
		var kept []*Chord
		for _, c := range lst {
			if !drop[c] {
				kept = append(kept, c)
			}
		}
		res.Chords[sid] = kept
	}
	return res
}
