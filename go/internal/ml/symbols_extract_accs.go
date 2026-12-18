package ml

import "sort"

func extractDotsAndAccidentals(cls *Grid8, staves []*MLStaff, res *Result) (*Result, []Component, []*Obj) {
	W := cls.W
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
	return res, dots, accs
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
