package ml

import (
	"fmt"
	"math"
	"os"
	"sort"
)

func extractSystemsAndBars(cls *Grid8, gray []uint8, staves []*MLStaff, res *Result) {
	W, H := cls.W, cls.H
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
