package ml

import "sort"

func extractHeads(cls *Grid8, probs *ProbMap, staves []*MLStaff) []*Obj {
	W, H := cls.W, cls.H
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
					if led < 2 && !hasThinLedgerLine(cls, ya, yb, int(a)-4, int(b)+4, step >= 0) {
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
	return heads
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

// hasThinLedgerLine — добавочная линия толщиной в один ряд пикселей: в ряду есть ledger, а вместе со
// staff (модель иногда размечает так середину той же линии) они занимают не меньше 0,8 интерлайна.
// ya..yb — диапазон между головой и крайней линией стана, below — голова под станом. Ряды у самой
// линии стана не считаются: там сплошной staff, и одного случайного пикселя ledger хватило бы.
func hasThinLedgerLine(cls *Grid8, ya, yb, xa, xb int, below bool) bool {
	margin := int(0.4 * IL)
	if below {
		ya += margin
	} else {
		yb -= margin
	}
	need := int(0.8 * IL)
	for y := maxI(0, ya); y < minI(cls.H, yb); y++ {
		ledger, line := 0, 0
		for x := maxI(0, xa); x < minI(cls.W, xb); x++ {
			switch cls.At(y, x) {
			case ClassLedger:
				ledger++
				line++
			case ClassStaff:
				line++
			}
		}
		if ledger > 0 && line >= need {
			return true
		}
	}
	return false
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
