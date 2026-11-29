package dieza

import (
	"math"
	"math/big"
	"sort"
	"strconv"
)

// item — элемент в такте: аккорд (c) либо пауза (r).
type item struct {
	kind  string // "c" | "r"
	chord *Chord
	rest  *Sym
	heads []*Sym
	X     float64
	// shared — аккорд положен в оба голоса сразу (voiceSplit): лигу тогда получает один из них по направлению.
	// Аккорд ровно в одном голосе (например, целая нота без штиля) оставляет себе все лиги.
	shared bool
}

// subChord — _sub(score.py:38): копия аккорда, ограниченная головками (точки per-head).
func subChord(c *Chord, heads []*Sym) *Chord {
	if c.DotHeads == nil {
		return c
	}
	d := *c
	d.Dots = 0
	for _, h := range heads {
		if c.DotHeads[h.ID] {
			d.Dots = 1
			break
		}
	}
	return &d
}

// itemDur — dur(obj, kind) внутри _voice_split (score.py:78-81): для хода часов голоса
// используется ТОЛЬКО номинальная длительность по форме паузы (REST_DUR.get(shape) or F(0)),
// dur_override здесь не учитывается — в отличие от events()/_events, где override имеет приоритет.
func itemDur(it item) F {
	if it.kind == "r" {
		if d, ok := RestDur[it.rest.Shape]; ok {
			return d
		}
		return nil
	}
	_, d := ChordDuration(it.chord.Void, it.chord.Whole, it.chord.Flags, it.chord.Beams, it.chord.Dots)
	return d
}

func restPitch(r *Sym) float64 {
	if r.Pitch != nil {
		return *r.Pitch
	}
	return 0
}

// headStep — stp = staff.step(h.cx, h.cy) if h.pitch is None else h.pitch.
func headStep(h *Sym, st *Staff) float64 {
	if h.Pitch != nil {
		return *h.Pitch
	}
	return st.Step(h.CX, h.CY)
}

var restHome = map[string]float64{"WHOLE_REST": -1.5, "HALF_REST": -0.5}

// voiceSplit — _voice_split(score.py:50). Распределение по голосам.
func voiceSplit(chords []*Chord, rests []*Sym, il float64, single, chordal bool) map[int][]item {
	out := map[int][]item{}
	if single {
		for _, c := range chords {
			out[1] = append(out[1], item{kind: "c", chord: c, heads: sortByCY(c.Heads), X: c.X})
		}
		for _, r := range rests {
			out[1] = append(out[1], item{kind: "r", rest: r, X: r.CX})
		}
		return out
	}

	items := make([]item, 0, len(chords)+len(rests))
	for _, c := range chords {
		items = append(items, item{kind: "c", chord: c, X: c.X})
	}
	for _, r := range rests {
		items = append(items, item{kind: "r", rest: r, X: r.CX})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].X < items[j].X })

	var cols [][]item
	for _, it := range items {
		same := false
		if len(cols) > 0 {
			col := cols[len(cols)-1]
			last := col[len(col)-1]
			if it.X-last.X < 1.0*il {
				same = true
			} else {
				for _, o := range col {
					if it.kind == "c" && o.kind == "c" && it.chord.StemX != nil && o.chord.StemX != nil &&
						absf(*it.chord.StemX-*o.chord.StemX) < 0.3*il {
						same = true
						break
					}
				}
			}
			if same {
				cols[len(cols)-1] = append(col, it)
			} else {
				cols = append(cols, []item{it})
			}
		} else {
			cols = append(cols, []item{it})
		}
	}

	t := map[int]F{1: RF(0), 2: RF(0)}
	var loneRests []*Sym
	for _, r := range rests {
		lone := true
		for _, c := range chords {
			if absf(c.X-r.CX) < 1.0*il {
				lone = false
				break
			}
		}
		if lone {
			loneRests = append(loneRests, r)
		}
	}
	hasTwo := false
	for _, c := range chords {
		if c.Up != nil && *c.Up {
			for _, d := range chords {
				if d.Up != nil && !*d.Up {
					hasTwo = true
				}
			}
		}
	}

	for _, col := range cols {
		var csIdx, rsIdx []int
		for i, it := range col {
			if it.kind == "c" {
				csIdx = append(csIdx, i)
			} else {
				rsIdx = append(rsIdx, i)
			}
		}
		adv := map[int]F{1: RF(0), 2: RF(0)}
		put := func(v int, it item, heads []*Sym) F {
			it.heads = heads
			out[v] = append(out[v], it)
			return itemDur(it)
		}
		maxAd := func(v int, d F) {
			if d != nil && d.Cmp(adv[v]) > 0 {
				adv[v] = d
			}
		}

		var ups, downs, free []int
		for _, i := range csIdx {
			c := col[i].chord
			if c.Up == nil {
				free = append(free, i)
			} else if *c.Up {
				ups = append(ups, i)
			} else {
				downs = append(downs, i)
			}
		}

		if (len(ups) > 0 && (len(downs) > 0 || len(free) > 0)) || (len(downs) > 0 && len(free) > 0) {
			for _, i := range ups {
				c := col[i].chord
				maxAd(1, put(1, col[i], sortByCY(c.Heads)))
			}
			for _, i := range downs {
				c := col[i].chord
				maxAd(2, put(2, col[i], sortByCY(c.Heads)))
			}
			for _, i := range free {
				c := col[i].chord
				hs := sortByCY(c.Heads)
				ref := ups
				if len(ref) == 0 {
					ref = downs
				}
				ytopSet := false
				ytop := 0.0
				for _, j := range ref {
					for _, h := range col[j].chord.Heads {
						if !ytopSet || h.CY < ytop {
							ytop = h.CY
							ytopSet = true
						}
					}
				}
				v := 1
				if (len(ups) > 0 && len(downs) == 0) || (len(hs) > 0 && hs[0].CY > ytop && !(len(downs) > 0 && len(ups) == 0)) {
					v = 2
				}
				if len(downs) > 0 && len(ups) == 0 {
					v = 1
				}
				maxAd(v, put(v, col[i], hs))
			}
		} else {
			for _, i := range csIdx {
				c := col[i].chord
				heads := sortByCY(c.Heads)
				own := 0
				if c.Up != nil {
					if *c.Up {
						own = 1
					} else {
						own = 2
					}
				}
				if len(heads) >= 2 && !(chordal && own != 0) && (own == 0 || !hasTwo || t[1].Cmp(t[2]) == 0) {
					c1 := subChord(c, heads[:1])
					c2 := subChord(c, heads[1:])
					maxAd(1, put(1, item{kind: "c", chord: c1, X: c.X}, heads[:1]))
					maxAd(2, put(2, item{kind: "c", chord: c2, X: c.X}, heads[1:]))
					continue
				}
				otherBusy := map[int]bool{1: t[2].Cmp(t[1]) > 0, 2: t[1].Cmp(t[2]) > 0}
				if own != 0 && (len(rsIdx) > 0 || otherBusy[own]) {
					maxAd(own, put(own, col[i], heads))
				} else if own == 0 && t[1].Cmp(t[2]) != 0 {
					v := 1
					if t[1].Cmp(t[2]) > 0 {
						v = 2
					}
					maxAd(v, put(v, col[i], heads))
				} else {
					// только пауза, сдвинутая со своего места, принадлежит одному голосу;
					// пауза по центру общая
					var far []*Sym
					for _, r := range loneRests {
						if absf(r.CY-heads[0].CY) >= 2*il && absf(restPitch(r)-restHome[r.Shape]) >= 2 {
							far = append(far, r)
						}
					}
					if len(far) > 0 {
						mean := 0.0
						for _, r := range far {
							mean += r.CY
						}
						mean /= float64(len(far))
						v := 1
						if heads[0].CY >= mean {
							v = 2
						}
						maxAd(v, put(v, col[i], heads))
						continue
					}
					d := itemDur(col[i])
					it := col[i]
					it.heads = heads // Python: out[v].append((c, heads)) в обе голоса
					it.shared = true
					out[1] = append(out[1], it)
					out[2] = append(out[2], it)
					maxAd(1, d)
					maxAd(2, d)
				}
			}
		}
		for _, i := range rsIdx {
			it := col[i]
			if len(csIdx) > 0 {
				v := 0
				if len(ups) > 0 && len(downs) == 0 {
					v = 2
				} else if len(downs) > 0 && len(ups) == 0 {
					v = 1
				} else if restPitch(it.rest) < 0 {
					v = 1
				} else {
					v = 2
				}
				maxAd(v, put(v, it, nil))
			} else if t[1].Cmp(t[2]) != 0 {
				v := 1
				if t[1].Cmp(t[2]) > 0 {
					v = 2
				}
				maxAd(v, put(v, it, nil))
			} else {
				d := itemDur(it)
				out[1] = append(out[1], it)
				out[2] = append(out[2], it)
				maxAd(1, d)
				maxAd(2, d)
			}
		}
		t[1] = rfAdd(t[1], adv[1])
		t[2] = rfAdd(t[2], adv[2])
	}
	return out
}

// staffAccidental — (x, step, octave, alter) для staff_acc.
type staffAccidental struct {
	X      float64
	Step   string
	Octave int
	Alter  int
}

// staffAccidentals — staff_accidentals(score.py:155).
func staffAccidentals(chords []*Chord, staff *Staff, ctx *StaffContext) []staffAccidental {
	var out []staffAccidental
	for _, c := range chords {
		for _, h := range c.Heads {
			a, ok := c.Alters[h.ID]
			if !ok {
				continue
			}
			alt, inSet := ALTER[a]
			if !inSet {
				continue
			}
			stp := headStep(h, staff)
			step, octv := HeadPitch(stp, ctx.Clef)
			out = append(out, staffAccidental{c.X, step, octv, alt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].X < out[j].X })
	return out
}

// events — _events(score.py:168): строит нотные события из столбиков.
func events(items []item, staff *Staff, ctx *StaffContext, acc map[[2]any]int, staffAcc []staffAccidental, voice int) []*Event {
	sort.SliceStable(items, func(i, j int) bool { return items[i].X < items[j].X })
	evs := []*Event{}
	for _, it := range items {
		if it.kind == "r" {
			r := it.rest
			// score.py:172 — dur_override (если задан и парсится) имеет приоритет над
			// номинальной длительностью по форме; в events() порядок обратный itemDur.
			var d F
			if v, ok := r.Attrs["dur_override"].(string); ok {
				if nd, good := bigRatSetString(v); good {
					d = nd
				}
			}
			if d == nil {
				d = RestDur[r.Shape]
			}
			if d == nil {
				continue
			}
			dots := symDots(r)
			dd := d
			if dots > 0 {
				dd = rfMul(d, RF(3, 2))
			}
			ferm := r.Attrs["fermata"]
			ev := &Event{X: r.CX, Dur: dd, Base: dd, Notes: nil, Dots: dots,
				Hidden: symHidden(r), Fermata: ferm,
				Src: []int{r.ID}}
			evs = append(evs, ev)
			continue
		}
		c := it.chord
		base, dur := ChordDuration(c.Void, c.Whole, c.Flags, c.Beams, c.Dots)
		var notes []Note
		for _, h := range it.heads {
			stp := headStep(h, staff)
			step, octv := HeadPitch(stp, ctx.Clef)
			a, hasA := c.Alters[h.ID]
			if hasA {
				if alt, ok := ALTER[a]; ok {
					acc[[2]any{step, octv}] = alt
				}
			}
			alt, ok := acc[[2]any{step, octv}]
			if !ok {
				alt = ctx.KeyAlter(step)
			}
			if staffAcc != nil {
				for i := len(staffAcc) - 1; i >= 0; i-- {
					sa := staffAcc[i]
					if sa.X <= c.X+1 && sa.Step == step && sa.Octave == octv {
						alt = sa.Alter
						break
					}
				}
			}
			n := Note{Step: step, Octave: octv, Alter: alt, ExplicitAlter: hasA, HeadID: h.ID}
			n.TieStart = c.TieHeads[h.ID]
			n.TieStop = c.TieStopHeads[h.ID]
			notes = append(notes, n)
		}
		ev := &Event{X: c.X, Dur: dur, Base: base, Notes: notes, Dots: c.Dots,
			Fermata: c.Fermata, Accent: c.Accent, Src: headIDs(it.heads)}
		if c.Stem != nil {
			ev.ChordKey = *c.Stem
		} else {
			// score.py:198 — ('x', round(x)), не голый int: иначе числовое совпадение со
			// stem-id другого аккорда (int) ложно сочтётся равным ключом в divisi-слиянии.
			ev.ChordKey = [2]any{"x", roundToInt(c.X)}
		}
		own := voice == 0 ||
			(c.Up != nil && ((*c.Up && voice == 1) || (!*c.Up && voice == 2)))
		if !it.shared {
			own = true
		}
		// аккорд разделён по голосам (в событие вошла только часть голов, например целые ноты D3 и D2 басов-divisi):
		// каждая лига принадлежит одному голосу по месту — над нотами верхнему, под нотами нижнему; иначе оба
		// голоса получают обе лиги, начал выходит больше, чем концов, и «лишняя» лига тянется до следующего стопа
		if !it.shared && voice != 0 && len(it.heads) > 0 && len(it.heads) < len(c.Heads) {
			own = false
		}
		keep := func(plc string) bool {
			if own {
				return true
			}
			return (plc == "above") == (voice == 1)
		}
		for _, p := range c.SlurStart {
			if keep(p) {
				ev.SlurStart = append(ev.SlurStart, p)
			}
		}
		for _, p := range c.SlurStop {
			if keep(p) {
				ev.SlurStop = append(ev.SlurStop, p)
			}
		}
		ev.BeamIDs = c.BeamIDs
		ev.Beams = c.Beams
		syll := append([]*Sym(nil), c.Syll...)
		sort.Slice(syll, func(i, j int) bool { return syll[i].CY < syll[j].CY })
		if len(syll) > 0 {
			s := syll[0]
			ev.Lyric, _ = s.Attrs["text"].(string)
			ev.Syllabic, _ = s.Attrs["syllabic"].(string)
			ev.LyricWhere = symWhere(s)
			sorted := append([]*Sym(nil), c.Syll...)
			sort.SliceStable(sorted, func(i, j int) bool {
				wi, wj := symWhere(sorted[i]), symWhere(sorted[j])
				if (wi == "above") != (wj == "above") {
					return wj == "above"
				}
				return sorted[i].CY < sorted[j].CY
			})
			for _, t := range sorted {
				where := symWhere(t)
				verse := symVerse(t)
				text, _ := t.Attrs["text"].(string)
				syl, _ := t.Attrs["syllabic"].(string)
				ev.Lyrics = append(ev.Lyrics, Verse{verse, where, text, syl})
			}
		}
		evs = append(evs, ev)
	}
	return evs
}

// symWhere — getattr(t, 'where', 'below').
func symWhere(t *Sym) string {
	if w, ok := t.Attrs["where"].(string); ok && w != "" {
		return w
	}
	return "below"
}

// symVerse — getattr(t, 'verse', 1).
func symVerse(t *Sym) int {
	switch v := t.Attrs["verse"].(type) {
	case int:
		if v > 0 {
			return v
		}
	case float64:
		if v > 0 {
			return int(v)
		}
	case string:
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 1
}

func headIDs(heads []*Sym) []int {
	out := make([]int, 0, len(heads))
	for _, h := range heads {
		out = append(out, h.ID)
	}
	return out
}

func roundToInt(f float64) int {
	// Python round(): округление к чётному (banker's rounding)
	return int(math.RoundToEven(f))
}

func sortByCY(heads []*Sym) []*Sym {
	out := append([]*Sym(nil), heads...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CY < out[j].CY })
	return out
}

func symDots(r *Sym) int {
	if r.Attrs == nil {
		return 0
	}
	switch v := r.Attrs["dots"].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

func symHidden(r *Sym) bool {
	v, ok := r.Attrs["hidden"].(bool)
	return ok && v
}

func bigRatSetString(s string) (F, bool) {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, false
	}
	return r, true
}

// buildScore — build_score(score.py:216). Строит список тактов по страницам.
func buildScore(sheets []*Sheet, clefsDefault []string, ownHeads bool) ([]*Measure, map[string]any) {
	if len(clefsDefault) < 2 {
		clefsDefault = []string{"TREBLE", "BASS"}
	}
	var measures []*Measure
	report := map[string]any{"sheets": len(sheets), "systems": 0, "warnings": []string{}}
	for _, sh := range sheets {
		var chords map[int][]*Chord
		if ownHeads {
			// build_chords_stem из chords.py портирован отдельно; fallback:
			chords = BuildChords(sh)
		} else {
			chords = BuildChords(sh)
		}
		restsByStaff := map[int][]*Sym{}
		for _, r := range sh.Of("rest") {
			restsByStaff[r.Staff] = append(restsByStaff[r.Staff], r)
		}
		clefsByStaff := map[int][]*Sym{}
		for _, c := range sh.Of("clef") {
			clefsByStaff[c.Staff] = append(clefsByStaff[c.Staff], c)
		}
		for si, staffIDs := range sh.Systems {
			report["systems"] = report["systems"].(int) + 1
			// системы по листам — для статистики страниц (вне Python-отчёта, не влияет на XML)
			if report["sheet_systems"] == nil {
				report["sheet_systems"] = make([]int, len(sheets))
			}
			report["sheet_systems"].([]int)[sh.Number-1]++
			var stacks [][2]int
			if si < len(sh.Stacks) {
				stacks = sh.Stacks[si]
			}
			if len(stacks) == 0 {
				continue
			}
			// staff contexts (clef, key) from header
			ctxs := map[int]*StaffContext{}
			for k, sid := range staffIDs {
				st := sh.StaffOf(sid)
				if st == nil {
					st = &Staff{ID: sid}
				}
				var cl []*Sym
				for _, c := range clefsByStaff[sid] {
					if c.CX < float64(stacks[0][0])+3*sh.Interline {
						cl = append(cl, c)
					}
				}
				clef := clefsDefault[minIdx(k, 1)]
				if len(cl) > 0 {
					if kind, ok := cl[0].Attrs["kind"].(string); ok && kind != "" {
						clef = kind
					}
				}
				firstChord := float64(stacks[0][1])
				firstSet := false
				for _, c := range chords[sid] {
					if !firstSet || c.X < firstChord {
						firstChord, firstSet = c.X, true
					}
				}
				kx0 := float64(st.Left) + 3*sh.Interline
				if len(cl) > 0 {
					mx := 0.0
					for _, c := range cl {
						if c.X+c.W > mx {
							mx = c.X + c.W
						}
					}
					kx0 = mx + 2
				}
				fifths, _ := DetectKey(sh, st, kx0, minf(firstChord-1.2*sh.Interline, kx0+8*sh.Interline))
				ctxs[k] = &StaffContext{Clef: clef, Fifths: fifths}
			}
			// unify key across staves of the system (choral: same key)
			// max(set(vals), key=lambda v: (vals.count(v), abs(v)))
			vals := make([]int, 0, len(ctxs))
			for _, c := range ctxs {
				vals = append(vals, c.Fifths)
			}
			best, bestCount, bestAbs := 0, -1, -1
			for i, v := range vals {
				cnt := 0
				for _, w := range vals {
					if w == v {
						cnt++
					}
				}
				abs := v
				if abs < 0 {
					abs = -abs
				}
				if cnt > bestCount || (cnt == bestCount && abs > bestAbs) {
					best, bestCount, bestAbs = v, cnt, abs
					_ = i
				}
			}
			for _, c := range ctxs {
				c.Fifths = best
			}
			for _, span := range stacks {
				left, right := span[0], span[1]
				m := &Measure{Sheet: sh.Number, System: si, Left: float64(left), Right: float64(right),
					Voices: map[[2]int][]*Event{}, Fifths: map[int]int{}, Clefs: map[int]string{}}
				for k, sid := range staffIDs {
					st := sh.StaffOf(sid)
					if st == nil {
						st = &Staff{ID: sid}
					}
					var cs []*Chord
					for _, c := range chords[sid] {
						if float64(left) <= c.X && c.X < float64(right) {
							cs = append(cs, c)
						}
					}
					var rs []*Sym
					for _, r := range restsByStaff[sid] {
						if float64(left) <= r.CX && r.CX < float64(right) {
							rs = append(rs, r)
						}
					}
					split := voiceSplit(cs, rs, sh.Interline, false, false)
					for _, v := range []int{1, 2} {
						acc := map[[2]any]int{}
						m.Voices[[2]int{k, v}] = events(split[v], st, ctxs[k], acc, nil, 0)
					}
					m.Fifths[k] = ctxs[k].Fifths
				}
				measures = append(measures, m)
			}
		}
	}
	return measures, report
}

func minIdx(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
