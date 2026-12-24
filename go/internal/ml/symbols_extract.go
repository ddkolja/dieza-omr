package ml

// Перенос symbols.py extract: карта классов → Result (станы, системы, аккорды, паузы, ключи).

import "sort"

// Extract — symbols.py extract.
func Extract(cls *Grid8, probs *ProbMap, gray []uint8) *Result {
	staves := StavesFrom(cls, gray)
	res := &Result{
		Staves:     staves,
		Chords:     map[int][]*Chord{},
		Rests:      map[int][]*Obj{},
		Bars:       map[int][]float64{},
		Keys:       map[int][]*Obj{},
		Clefs:      map[int][]*Obj{},
		Timesig:    map[int][]*Obj{},
		Sysbars:    map[int][]SysBar{},
		Repeats:    map[int][]Repeat{},
		Voltas:     map[int][]Volta{},
		FakeBars:   map[int][]float64{},
		Meters:     map[int][]Meter{},
		Directions: map[int][]Direction{},
	}
	if len(staves) == 0 {
		return res
	}
	extractSystemsAndBars(cls, gray, staves, res)
	heads := extractHeads(cls, probs, staves)
	res = extractChords(cls, staves, heads, res)
	var dots []Component
	var accs []*Obj
	res, dots, accs = extractDotsAndAccidentals(cls, staves, res)
	extractRests(cls, staves, dots, res)
	extractClefsAndTimesig(cls, staves, res)
	res.Accs = accs
	return res
}

func extractRests(cls *Grid8, staves []*MLStaff, dots []Component, res *Result) {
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
}

func extractClefsAndTimesig(cls *Grid8, staves []*MLStaff, res *Result) {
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
}
