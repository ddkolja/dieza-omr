package ml

func extractChords(cls *Grid8, staves []*MLStaff, heads []*Obj, res *Result) *Result {
	W, H := cls.W, cls.H
	// --- stems
	scs, _ := CompsOf(cls, []uint8{ClassStem}, 15)
	scs = restoreFlaggedStems(cls, scs)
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
	return res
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
