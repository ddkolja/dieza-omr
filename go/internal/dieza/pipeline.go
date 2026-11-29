package dieza

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"dieza-omr/internal/ml"
)

// Перенос dieza_ml/pipeline.py: build_measures, split_by_x, repair_rhythm, align_rhythm,
// mark_pickup, full_measure_rests, resolve_ambiguous. Подключает parts.go/pagekeys.go
// (StaffClefs/PartMaps/PartLabels/ChordalStaves/TwoVoiceRatio, HeaderEnd/SystemKey/PieceKeys)
// к сборке тактов напрямую из ml.Result — без промежуточного Sheet (тот путь — для старого
// движка, читающего .omr-проекты; см. ml_adapter.go/run.go/events.go: buildScore).
//
// Время (меняющийся размер посередине системы, res['meters']) перенесено задачей 4/9
// (timesig.go/carry ниже); подписи аккордов (res['directions'] — marks.py) ещё не
// перенесены (задача 6/9 плана): Dirs остаются пустыми. Там, где чтение размера по
// глифам не нашло явного значения, InferMeters по-прежнему определяет его по длительностям,
// как и в Python при отсутствии явного time_sig/time_symbol.

// ------------------------------------------------------------------ ml → dieza адаптеры

// mlStaffToStaff — тот же сэмплинг линий, что и в ml_adapter.go:resultToSheet, но для
// одного стана без построения целого Sheet (используется при сборке такта напрямую из
// ml.Result).
func mlStaffToStaff(mls *ml.MLStaff) *Staff {
	s := &Staff{ID: mls.ID, Left: mls.Left, Right: mls.Right, System: mls.System, IndexInSystem: mls.IndexInSystem}
	const nPoints = 10
	for line := 0; line < 5; line++ {
		for px := 0; px < nPoints; px++ {
			x := float64(mls.Left) + float64(mls.Right-mls.Left)*float64(px)/(nPoints-1)
			if x < float64(mls.Left) {
				x = float64(mls.Left)
			}
			if x > float64(mls.Right) {
				x = float64(mls.Right)
			}
			s.Lines[line] = append(s.Lines[line], StaffPoint{X: x, Y: mls.LineY(line, x)})
		}
	}
	return s
}

// mlHeadShape — ml.Obj.Hk ('black'|'half'|'whole') → форма головки движка.
var mlHeadShape = map[string]string{"black": "BLACK", "half": "HALF", "whole": "WHOLE"}

// mlObjToSym — конвертирует ml.Obj (головка/пауза/слог) в dieza.Sym для voiceSplit/events.
func mlObjToSym(o *ml.Obj, kind string) *Sym {
	s := &Sym{ID: o.ID, Kind: kind, Shape: o.Shape, X: o.X0, Y: o.Y0, W: o.W, H: o.H,
		CX: o.Cx, CY: o.Cy, Staff: o.Staff, Attrs: map[string]any{}}
	if kind == "head" {
		shape := mlHeadShape[o.Hk]
		if shape == "" {
			shape = "BLACK"
		}
		s.Shape = shape
		// symbols.py: heads.append(Obj(..., pitch=step, ...)) — pitch всегда задан (int),
		// а head_pitch/score.py читают его через `if h.pitch is None`, не через truthy-проверку.
		// `step=0` (нота точно на средней линии стана, напр. си4 в скрипичном ключе) — валидное
		// и ЧАСТОЕ значение; `o.Pitch != 0` здесь трактовал его как "не задано" и откатывался на
		// st.Step(h.CX, h.CY) — пересчёт по загрублённой 10-точечной аппроксимации стана
		// (mlStaffToStaff), а не по точной top_fn/bot_fn, которой уже посчитан o.Pitch в symbols_extract.go.
		p := o.Pitch
		s.Pitch = &p
	}
	if o.Dots > 0 {
		s.Attrs["dots"] = o.Dots
	}
	if o.Fermata != nil {
		s.Attrs["fermata"] = o.Fermata
	}
	if kind == "lyric-item" {
		// lyrics.py: obj.attrs['text']/['syllabic'], obj.where/obj.verse — events.go
		// (symWhere/symVerse) и score.py:205-211 читают ровно эти четыре ключа.
		s.Attrs["text"] = o.LyricText
		s.Attrs["syllabic"] = o.LyricSyllabic
		s.Attrs["where"] = o.LyricWhere
		s.Attrs["verse"] = o.LyricVerse
	}
	return s
}

// mlChordToChord — конвертирует ml.Chord в dieza.Chord, включая лиги/завязки, найденные
// curves.go (задача 5/9: SlurStart/SlurStop/TieHeads/TieStopHeads) — events() (events.go)
// уже умеет читать их с dieza.Chord (общий код со старым движком).
func mlChordToChord(c *ml.Chord) *Chord {
	heads := make([]*Sym, len(c.Heads))
	for i, h := range c.Heads {
		heads[i] = mlObjToSym(h, "head")
	}
	var syll []*Sym
	for _, sy := range c.Syll {
		syll = append(syll, mlObjToSym(sy, "lyric-item"))
	}
	beamIDs := map[any]bool{}
	for k, v := range c.BeamIDs {
		beamIDs[k] = v
	}
	alters := c.Alters
	if alters == nil {
		alters = map[int]string{}
	}
	return &Chord{
		X: c.X, StemX: c.StemX, Tip: c.Tip, Up: c.Up, Heads: heads,
		Flags: c.Flags, Beams: c.Beams, Stem: c.Stem, Dots: c.Dots,
		Void: c.Void, Whole: c.Whole, Syll: syll, Fermata: c.Fermata, Accent: c.Accent,
		Alters: alters, DotHeads: c.DotHeads, BeamIDs: beamIDs,
		SlurStart: c.SlurStart, SlurStop: c.SlurStop,
		TieHeads: c.TieHeads, TieStopHeads: c.TieStopHeads,
	}
}

// ------------------------------------------------------------------ вспомогательные счётчики

// strCounter — Counter из Python: most_common(1) при равенстве выбирает первый по порядку
// добавления (важно для детерминизма voting-логики).
type strCounter struct {
	order []string
	n     map[string]int
}

func newStrCounter() *strCounter { return &strCounter{n: map[string]int{}} }

func (c *strCounter) add(s string) {
	if _, ok := c.n[s]; !ok {
		c.order = append(c.order, s)
	}
	c.n[s]++
}

func (c *strCounter) top() (string, int) {
	if len(c.order) == 0 {
		return "", 0
	}
	best := c.order[0]
	for _, s := range c.order[1:] {
		if c.n[s] > c.n[best] {
			best = s
		}
	}
	return best, c.n[best]
}

func (c *strCounter) total() int {
	t := 0
	for _, v := range c.n {
		t += v
	}
	return t
}

// mostCommonF — most_common(1)[0][0] для списка дробей: первый по порядку появления
// побеждает при равенстве частот.
func mostCommonF(xs []F) F {
	if len(xs) == 0 {
		return nil
	}
	freq := map[string]int{}
	first := map[string]F{}
	var order []string
	for _, x := range xs {
		k := x.RatString()
		if _, ok := freq[k]; !ok {
			order = append(order, k)
			first[k] = x
		}
		freq[k]++
	}
	best := order[0]
	for _, k := range order[1:] {
		if freq[k] > freq[best] {
			best = k
		}
	}
	return first[best]
}

func medianFloat(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64{}, xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func intIn(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ resolve_ambiguous

// resolveAmbiguous — pipeline.resolve_ambiguous: неоднозначную акциденцию (равноудалённую
// от двух головок) отдаёт головке с самым частым в пьесе альтерированным классом высоты.
func resolveAmbiguous(pages []*PageInfo) {
	type histKey struct{ step, shape string }
	hist := map[histKey]int{}
	type staffKey struct{ page, staff int }
	staffClef := map[staffKey]string{}
	for pi, p := range pages {
		for _, system := range p.Res.Systems {
			clefs := StaffClefs(p, system)
			for k, s := range system {
				staffClef[staffKey{pi, s.ID}] = clefs[k]
				for _, c := range p.Res.Chords[s.ID] {
					for _, h := range c.Heads {
						a, ok := c.Alters[h.ID]
						if !ok || a == "" {
							continue
						}
						step, _ := HeadPitch(h.Pitch, clefs[k])
						hist[histKey{step, a}]++
					}
				}
			}
		}
	}
	for pi, p := range pages {
		for _, amb := range p.Res.Amb {
			best := -1
			var bestPair [2]any
			for _, opt := range amb.Pairs {
				h, ok := opt[1].(*ml.Obj)
				if !ok {
					continue
				}
				clef := staffClef[staffKey{pi, h.Staff}]
				if clef == "" {
					clef = "TREBLE"
				}
				step, _ := HeadPitch(h.Pitch, clef)
				sc := hist[histKey{step, amb.Shape}]
				if best == -1 || sc > best {
					best, bestPair = sc, opt
				}
			}
			if best < 0 {
				continue
			}
			c, ok1 := bestPair[0].(*ml.Chord)
			h, ok2 := bestPair[1].(*ml.Obj)
			if !ok1 || !ok2 {
				continue
			}
			if c.Alters == nil {
				c.Alters = map[int]string{}
			}
			c.Alters[h.ID] = amb.Shape
		}
	}
}

// ------------------------------------------------------------------ build_measures

// SystemLog — одна запись лога сборки (log.append(dict(...)) в Python).
type SystemLog struct {
	Page, System, Staves, Measures, Fifths int
}

// lastVoltaEnd — (page,system) последней закрытой вольты и её правая граница: нумерация
// вольт продолжается на соседних скобках без разрыва.
type lastVoltaEnd struct {
	key sysKey
	x   float64
}

type voltaEntry struct {
	a, b   float64
	closed bool
	no     int
}

// chordsInRange/restsInRange — символы стана в границах такта [left, right).
func chordsInRange(all []*ml.Chord, left, right float64) []*ml.Chord {
	var out []*ml.Chord
	for _, c := range all {
		if left <= c.X && c.X < right {
			out = append(out, c)
		}
	}
	return out
}

func restsInRange(all []*ml.Obj, left, right float64) []*ml.Obj {
	var out []*ml.Obj
	for _, r := range all {
		if left <= r.Cx && r.Cx < right {
			out = append(out, r)
		}
	}
	return out
}

// filterFakeWholes — «целая нота» без штиля, не пересекающаяся с другими символами на
// своей позиции, при двух и более штилевых нотах после неё — это ложно читанный глиф
// (C/cut-C смены размера, ключ...), не нота. glyphHint взводится, если такой ложный глиф
// стоит у самого начала такта (знак размера "C"/"cut-C" сразу после тактовой черты).
func filterFakeWholes(cs []*ml.Chord, left float64) (filtered []*ml.Chord, glyphHint bool) {
	var fake []*ml.Chord
	for _, c := range cs {
		if !c.Whole || c.StemX != nil {
			continue
		}
		overlap := false
		for _, o := range cs {
			if o != c && absf(o.X-c.X) < ml.IL {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		stemmedAfter := 0
		for _, o := range cs {
			if o.X > c.X+ml.IL && o.StemX != nil {
				stemmedAfter++
			}
		}
		if stemmedAfter >= 2 {
			fake = append(fake, c)
		}
	}
	for _, c := range fake {
		if c.X-left < 3*ml.IL {
			glyphHint = true
		}
	}
	isFake := func(c *ml.Chord) bool {
		for _, f := range fake {
			if f == c {
				return true
			}
		}
		return false
	}
	for _, c := range cs {
		if !isFake(c) {
			filtered = append(filtered, c)
		}
	}
	return
}

// BuildMeasuresFromPages — pipeline.build_measures: части и голоса по системам, тактовые
// границы (sysbars/вольты/репризы), сборка голосов через существующие voiceSplit/events
// (score.py-эквиваленты в events.go, общие со старым движком). single/chordal — индексы
// партий из TwoVoiceRatio/ChordalStaves (pipeline.run оборачивает их перед вызовом).
func BuildMeasuresFromPages(pages []*PageInfo, single, chordal []int, keyHint *int) ([]*Measure, []SystemLog) {
	var measures []*Measure
	var log []SystemLog
	resolveAmbiguous(pages)
	keys := PieceKeys(pages, keyHint)
	maps := PartMaps(pages)

	votes := map[int]*strCounter{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			kmap := maps.kmap(pno+1, system)
			for k_, c := range StaffClefs(p, system) {
				k := kmap[k_]
				if votes[k] == nil {
					votes[k] = newStrCounter()
				}
				votes[k].add(c)
			}
		}
	}
	nParts := 0
	for _, v := range maps.Maps {
		for _, idx := range v {
			if idx+1 > nParts {
				nParts = idx + 1
			}
		}
	}
	majorClef := map[int]string{}
	for p_, cnt := range votes {
		c, n_ := cnt.top()
		total := cnt.total()
		if total >= 4 && float64(n_) >= 0.75*float64(total) {
			majorClef[p_] = c
		}
	}

	hasRepeat := false
	for _, p := range pages {
		for _, reps := range p.Res.Repeats {
			for _, r := range reps {
				if r.Kind == "backward" {
					hasRepeat = true
				}
			}
		}
	}

	voltaNo := 0
	var lastEnd *lastVoltaEnd

	// carry — размер, напечатанный после последней тактовой черты системы: он открывает
	// следующую (pipeline.py build_measures: "carry = time signature printed after the
	// last barline of a system: it opens the next one").
	type meterCarry struct {
		sig [2]int
		sym string
	}
	var carry *meterCarry

	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			sid := system[0].System

			var voltas []voltaEntry
			if hasRepeat {
				for _, vt := range p.Res.Voltas[sid] {
					key := sysKey{pno + 1, sid}
					if lastEnd != nil && lastEnd.key == key && vt.X0-lastEnd.x < 1.5*ml.IL {
						voltaNo++
					} else {
						voltaNo = 1
					}
					lastEnd = &lastVoltaEnd{key, vt.X1}
					voltas = append(voltas, voltaEntry{vt.X0, vt.X1, vt.Closed, voltaNo})
				}
			}

			hx := HeaderEnd(p.Res, system)
			fifths := keys[sysKey{pno + 1, sid}]
			need := len(system)
			if need > 2 {
				need = 2
			}

			type sbTuple struct {
				x float64
				n int
			}
			raw := make([]sbTuple, 0, len(p.Res.Sysbars[sid]))
			for _, sb := range p.Res.Sysbars[sid] {
				raw = append(raw, sbTuple{sb.X, sb.N})
			}
			sort.Slice(raw, func(i, j int) bool {
				if raw[i].x != raw[j].x {
					return raw[i].x < raw[j].x
				}
				return raw[i].n < raw[j].n
			})
			var groups [][]sbTuple
			for _, t := range raw {
				if n := len(groups); n > 0 {
					last := groups[n-1]
					if t.x-last[len(last)-1].x < 1.0*ml.IL {
						groups[n-1] = append(last, t)
						continue
					}
				}
				groups = append(groups, []sbTuple{t})
			}
			var bars []float64
			for _, g := range groups {
				sumN := 0
				for _, t := range g {
					sumN += t.n
				}
				if sumN >= need && g[0].x > hx-0.2*ml.IL {
					sum := 0.0
					for _, t := range g {
						sum += t.x
					}
					bars = append(bars, sum/float64(len(g)))
				}
			}
			var merged []float64
			for _, x := range bars {
				if n := len(merged); n > 0 && x-merged[n-1] < 1.0*ml.IL {
					continue
				}
				merged = append(merged, x)
			}
			right := 0.0
			for i, s := range system {
				rv := float64(s.Right)
				if i == 0 || rv > right {
					right = rv
				}
			}
			edges := []float64{hx}
			for _, x := range merged {
				if x > hx+ml.IL {
					edges = append(edges, x)
				}
			}
			if len(edges) == 0 || right-edges[len(edges)-1] > 2*ml.IL {
				edges = append(edges, right)
			}

			kmap := maps.kmap(pno+1, system)
			cl_ := StaffClefs(p, system)
			for k_, c := range cl_ {
				if maj, ok := majorClef[kmap[k_]]; ok && maj != "" && c != maj {
					cl_[k_] = maj
				}
			}
			ctxs := map[int]*StaffContext{}
			for k_, c := range cl_ {
				ctxs[k_] = &StaffContext{Clef: c, Fifths: fifths}
			}

			measuresBefore := len(measures)
			for ei := 0; ei+1 < len(edges); ei++ {
				left, rgt := edges[ei], edges[ei+1]
				m := &Measure{Sheet: pno + 1, System: sid, Left: left, Right: rgt,
					Voices: map[[2]int][]*Event{}, Fifths: map[int]int{}, Clefs: map[int]string{}, Dirs: map[int][]Dir{}}
				for pIdx := 0; pIdx < nParts; pIdx++ {
					m.Fifths[pIdx] = fifths
				}
				for k_, s := range system {
					k := kmap[k_]
					cs := chordsInRange(p.Res.Chords[s.ID], left, rgt)
					fakeFiltered, glyph := filterFakeWholes(cs, left)
					if glyph {
						if m.TimeSymbol == "" {
							m.TimeSymbol = "glyph"
						}
					}
					for _, c := range fakeFiltered {
						if c.StemX == nil && !c.Whole {
							c.Void = c.StemlessKind != "black"
						}
					}
					rs := restsInRange(p.Res.Rests[s.ID], left, rgt)
					staffObj := mlStaffToStaff(s)
					split := voiceSplit(convertChords(fakeFiltered), convertRests(rs), ml.IL, intIn(single, k), intIn(chordal, k))
					sacc := staffAccidentals(convertChords(fakeFiltered), staffObj, ctxs[k_])
					for _, v := range [2]int{1, 2} {
						acc := map[[2]any]int{}
						m.Voices[[2]int{k, v}] = events(split[v], staffObj, ctxs[k_], acc, sacc, v)
					}
					m.Fifths[k] = fifths
					m.Clefs[k] = ctxs[k_].Clef
					// pipeline.build_measures: m.directions[k] = sorted(d for d in
					// res['directions'].get(s.id, []) if (left if left != edges[0] else
					// s.left) <= d[0] < rgt) — первый сегмент такта берёт направления от
					// самого начала стана (до hx), не от hx, чтобы не терять подпись темпа
					// перед первой тактовой чертой.
					lo := left
					if left == edges[0] {
						lo = float64(s.Left)
					}
					for _, d := range p.Res.Directions[s.ID] {
						if lo <= d.X && d.X < rgt {
							m.Dirs[k] = append(m.Dirs[k], Dir{X: d.X, XML: d.XML})
						}
					}
					sort.Slice(m.Dirs[k], func(i, j int) bool { return m.Dirs[k][i].X < m.Dirs[k][j].X })
				}
				for _, vt := range voltas {
					if absf(vt.a-left) < 1.5*ml.IL || (left == edges[0] && vt.a < left) {
						m.EndingStart = strconv.Itoa(vt.no)
					}
					if absf(vt.b-rgt) < 2.0*ml.IL {
						kind := "stop"
						if !vt.closed {
							kind = "discontinue"
						}
						m.EndingStop = &[2]any{vt.no, kind}
					}
				}
				for _, rep := range p.Res.Repeats[sid] {
					if rep.Kind == "forward" && absf(rep.X-left) < 1.5*ml.IL {
						m.BarLeft = "forward"
					} else if (rep.Kind == "backward" || rep.Kind == "final") && absf(rep.X-rgt) < 1.5*ml.IL {
						m.BarRight = rep.Kind
					}
				}
				// res['meters'] (чтение смены размера посередине системы) — timesig.go,
				// задача 4/9 плана: carry от предыдущей системы открывает первый такт, затем
				// подставляем чтения, попавшие в диапазон [left,rgt) этого такта.
				if carry != nil && left == edges[0] {
					sig := carry.sig
					m.TimeSig = &sig
					m.TimeSymbol = carry.sym
				}
				for _, mt := range p.Res.Meters[sid] {
					lo := left
					if left == edges[0] {
						lo = 0
					}
					if lo <= mt.X && mt.X < rgt && mt.X < edges[len(edges)-1]-1.5*ml.IL {
						sig := mt.Sig
						m.TimeSig = &sig
						m.TimeSymbol = mt.Sym
					}
				}
				tacet := rgt-left >= 4*ml.IL
				if tacet {
					for _, k := range kmap {
						if len(m.Voices[[2]int{k, 1}]) == 0 {
							tacet = false
							break
						}
					}
				}
				hasNotes := false
				for _, evs := range m.Voices {
					for _, e := range evs {
						if len(e.Notes) > 0 {
							hasNotes = true
							break
						}
					}
					if hasNotes {
						break
					}
				}
				if hasNotes || tacet {
					m.PianoParts = maps.PianoParts
					measures = append(measures, m)
				}
			}
			carry = nil
			for _, mt := range p.Res.Meters[sid] {
				if mt.X >= edges[len(edges)-1]-1.5*ml.IL {
					sig := mt.Sig
					carry = &meterCarry{sig: sig, sym: mt.Sym}
					break
				}
			}
			log = append(log, SystemLog{Page: pno + 1, System: sid, Staves: len(system),
				Measures: len(measures) - measuresBefore, Fifths: fifths})
		}
	}
	return measures, log
}

func convertChords(cs []*ml.Chord) []*Chord {
	out := make([]*Chord, len(cs))
	for i, c := range cs {
		out[i] = mlChordToChord(c)
	}
	return out
}

func convertRests(rs []*ml.Obj) []*Sym {
	out := make([]*Sym, len(rs))
	for i, r := range rs {
		out[i] = mlObjToSym(r, "rest")
	}
	return out
}

// ------------------------------------------------------------------ split_by_x

// SplitByX — pipeline.split_by_x: разрезает слитые такты по x, согласованным голосами,
// чья длина — точное кратное доминирующей длине такта.
func SplitByX(measures []*Measure) []*Measure {
	var lens []F
	for _, m := range measures {
		l := m.Length()
		if l.Cmp(RF(1, 2)) >= 0 {
			lens = append(lens, l)
		}
	}
	Mg := mostCommonF(lens)

	var widths []float64
	for _, m := range measures {
		if m.Right > m.Left {
			widths = append(widths, m.Right-m.Left)
		}
	}
	hasMed := len(widths) >= 6
	var wMed float64
	if hasMed {
		wMed = medianFloat(widths)
	}

	var out []*Measure
	var cur F
	for _, m := range measures {
		if m.TimeSig != nil {
			sig := RF(int64(m.TimeSig[0]), int64(m.TimeSig[1]))
			k := rfDiv(m.Length(), sig)
			if k.IsInt() && k.Cmp(RF(1)) >= 0 {
				cur = sig
			}
		}
		M := cur
		if M == nil {
			M = Mg
		}
		narrow := hasMed && (m.Right-m.Left) < 1.35*wMed
		hasNotes := false
		for _, evs := range m.Voices {
			for _, e := range evs {
				if len(e.Notes) > 0 {
					hasNotes = true
				}
			}
		}
		if M == nil || narrow || m.Length().Cmp(rfMul(RF(3, 2), M)) < 0 || !hasNotes {
			out = append(out, m)
			continue
		}
		var cuts [][]float64
		for _, evs := range m.Voices {
			tot := RF(0)
			for _, e := range evs {
				tot = rfAdd(tot, e.Dur)
			}
			if tot.Sign() == 0 {
				continue
			}
			kk := rfDiv(tot, M)
			if !kk.IsInt() || kk.Cmp(RF(2)) < 0 {
				continue
			}
			t := RF(0)
			var xs []float64
			for i := 0; i+1 < len(evs); i++ {
				a, b := evs[i], evs[i+1]
				t = rfAdd(t, a.Dur)
				if rfDiv(t, M).IsInt() {
					xs = append(xs, (a.X+b.X)/2)
				}
			}
			cuts = append(cuts, xs)
		}
		if len(cuts) == 0 {
			var ratios []float64
			for _, evs := range m.Voices {
				if len(evs) == 0 {
					continue
				}
				s := RF(0)
				for _, e := range evs {
					s = rfAdd(s, e.Dur)
				}
				ratios = append(ratios, ratFloat(rfDiv(s, M)))
			}
			kk := 1
			if len(ratios) > 0 {
				kk = int(math.RoundToEven(medianFloat(ratios)))
			}
			if kk < 2 {
				out = append(out, m)
				continue
			}
			for _, evs := range m.Voices {
				if len(evs) < kk {
					continue
				}
				tot := RF(0)
				for _, e := range evs {
					tot = rfAdd(tot, e.Dur)
				}
				scale := RF(1)
				if tot.Sign() != 0 {
					scale = rfDiv(rfMul(RF(int64(kk)), M), tot)
				}
				var bnd []F
				for i := 1; i < kk; i++ {
					bnd = append(bnd, rfMul(RF(int64(i)), M))
				}
				type timeX struct {
					t F
					x float64
				}
				var times []timeX
				t := RF(0)
				for i := 0; i+1 < len(evs); i++ {
					a, b := evs[i], evs[i+1]
					t = rfAdd(t, rfMul(a.Dur, scale))
					times = append(times, timeX{t, (a.X + b.X) / 2})
				}
				if len(times) < kk-1 {
					continue
				}
				var xs []float64
				for _, bb := range bnd {
					bestI := 0
					bestD := math.Abs(ratFloat(rfSub(times[0].t, bb)))
					for i := 1; i < len(times); i++ {
						d := math.Abs(ratFloat(rfSub(times[i].t, bb)))
						if d < bestD {
							bestD, bestI = d, i
						}
					}
					xs = append(xs, times[bestI].x)
				}
				cuts = append(cuts, xs)
			}
			if len(cuts) == 0 {
				out = append(out, m)
				continue
			}
		}
		k := 0
		for _, c := range cuts {
			if len(c) > k {
				k = len(c)
			}
		}
		var cutX []float64
		for i := 0; i < k; i++ {
			var vals []float64
			for _, c := range cuts {
				if len(c) == k {
					vals = append(vals, c[i])
				}
			}
			cutX = append(cutX, medianFloat(vals))
		}
		edges := append([]float64{m.Left}, cutX...)
		edges = append(edges, m.Right)
		for ei := 0; ei+1 < len(edges); ei++ {
			a, b := edges[ei], edges[ei+1]
			n := &Measure{Sheet: m.Sheet, System: m.System, Left: a, Right: b,
				Voices: map[[2]int][]*Event{}, Fifths: m.Fifths, Clefs: m.Clefs, PianoParts: m.PianoParts}
			if a == m.Left {
				n.TimeSig, n.TimeSymbol, n.BarLeft, n.EndingStart = m.TimeSig, m.TimeSymbol, m.BarLeft, m.EndingStart
			}
			if b == m.Right {
				n.BarRight, n.EndingStop = m.BarRight, m.EndingStop
			}
			n.Dirs = map[int][]Dir{}
			for kk_, v := range m.Dirs {
				for _, d := range v {
					if a <= d.X && d.X < b {
						n.Dirs[kk_] = append(n.Dirs[kk_], d)
					}
				}
			}
			for key, evs := range m.Voices {
				var kept []*Event
				for _, e := range evs {
					if a <= e.X && e.X < b {
						kept = append(kept, e)
					}
				}
				n.Voices[key] = kept
			}
			hasNotes2 := false
			for _, evs := range n.Voices {
				for _, e := range evs {
					if len(e.Notes) > 0 {
						hasNotes2 = true
					}
				}
			}
			if hasNotes2 {
				out = append(out, n)
			}
		}
	}
	return out
}

// ------------------------------------------------------------------ mark_pickup / full_measure_rests

// MarkPickup — pipeline.mark_pickup: вступительный такт короче размера, где не менее 2/3
// поющих голосов согласны о его длине, — затакт.
func MarkPickup(measures []*Measure) {
	if len(measures) < 2 {
		return
	}
	m := measures[0]
	if m.Meter == nil || measures[1].Meter == nil {
		return
	}
	var sums []F
	for _, evs := range m.Voices {
		has := false
		for _, e := range evs {
			if len(e.Notes) > 0 {
				has = true
			}
		}
		if !has {
			continue
		}
		s := RF(0)
		for _, e := range evs {
			s = rfAdd(s, e.Dur)
		}
		sums = append(sums, s)
	}
	if len(sums) == 0 {
		return
	}
	// Консенсус, а не единогласие: один голос-выброс (лишняя нота, ложная голова вне стана,
	// ошибка ритма) не должен лишать такт статуса затакта. Нужно, чтобы длину s разделяли
	// не менее 2/3 поющих голосов (и хотя бы два, если голосов больше одного).
	mode, modeN := sums[0], 0
	for _, c := range sums {
		n := 0
		for _, o := range sums {
			if o.Cmp(c) == 0 {
				n++
			}
		}
		if n > modeN || (n == modeN && c.Cmp(mode) < 0) {
			mode, modeN = c, n
		}
	}
	if len(sums) > 1 && modeN < 2 {
		return
	}
	if 3*modeN >= 2*len(sums) && mode.Sign() > 0 && mode.Cmp(m.Meter) < 0 && measures[1].Meter.Cmp(m.Meter) == 0 {
		m.Pickup = true
		m.Meter = mode
	}
}

// FullMeasureRests — pipeline.full_measure_rests: одиночная пауза в такте означает паузу
// на весь такт (whole-rest семантика).
func FullMeasureRests(measures []*Measure) {
	for _, m := range measures {
		for _, evs := range m.Voices {
			if len(evs) == 1 && len(evs[0].Notes) == 0 {
				evs[0].Dur = m.Meter
				evs[0].Base = m.Meter
			}
		}
	}
}

// ------------------------------------------------------------------ repair_rhythm

type repairOpt struct {
	d    F
	cost float64
}

// repairOpts — варианты длительности события с ценой правки (меньше — правдоподобнее).
func repairOpts(evs []*Event, i int) []repairOpt {
	e := evs[i]
	var opts []repairOpt
	has := func(d F) bool {
		for _, o := range opts {
			if o.d.Cmp(d) == 0 {
				return true
			}
		}
		return false
	}
	add := func(d F, c float64) {
		if !has(d) {
			opts = append(opts, repairOpt{d, c})
		}
	}
	add(e.Dur, 0)
	if e.Dur.Cmp(RF(1, 8)) == 0 && len(e.Notes) > 0 {
		prevDotted := i > 0 && evs[i-1].Dur.Cmp(RF(3, 16)) == 0
		c := 1.3
		if prevDotted {
			c = 0.6
		}
		add(RF(1, 16), c)
	}
	if len(e.Notes) == 0 {
		add(RF(0), 1.5)
	}
	if e.Dots > 0 {
		add(rfDiv(rfMul(e.Dur, RF(2)), RF(3)), 1)
	}
	if e.Dur.Cmp(RF(1, 4)) < 0 {
		add(RF(1, 4), 1)
		add(RF(3, 8), 2)
	}
	if e.Dur.Cmp(RF(1, 4)) == 0 {
		add(RF(1, 2), 1.2)
		add(RF(1, 8), 1.5)
		add(RF(3, 8), 1.6)
	}
	if e.Dur.Cmp(RF(1, 2)) == 0 {
		add(RF(1, 4), 1.2)
		add(RF(3, 4), 1.4)
	}
	if e.Dur.Cmp(RF(3, 8)) == 0 {
		add(RF(1, 4), 1)
		add(RF(1, 2), 1.5)
	}
	sort.SliceStable(opts, func(a, b int) bool { return opts[a].cost < opts[b].cost })
	return opts
}

type repairState struct {
	t    F
	cost float64
	path []F
}

// RepairRhythm — pipeline.repair_rhythm: минимальной правкой (снять точку, снять флаг,
// четверть↔половина...) выравнивает сумму длительностей голоса с размером такта.
func RepairRhythm(measures []*Measure) int {
	fixed := 0
	for _, m := range measures {
		M := m.Meter
		if M == nil {
			continue
		}
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			tot := RF(0)
			for _, e := range evs {
				tot = rfAdd(tot, e.Dur)
			}
			if tot.Cmp(M) == 0 {
				continue
			}
			best := []repairState{{RF(0), 0, nil}}
			for i := range evs {
				opts := repairOpts(evs, i)
				var nb []repairState
				find := func(t F) int {
					for j, s := range nb {
						if s.t.Cmp(t) == 0 {
							return j
						}
					}
					return -1
				}
				for _, st := range best {
					for _, o := range opts {
						nt := rfAdd(st.t, o.d)
						if nt.Cmp(M) > 0 {
							continue
						}
						cost := st.cost + o.cost
						if idx := find(nt); idx >= 0 {
							if cost < nb[idx].cost {
								path := append(append([]F{}, st.path...), o.d)
								nb[idx] = repairState{nt, cost, path}
							}
						} else {
							path := append(append([]F{}, st.path...), o.d)
							nb = append(nb, repairState{nt, cost, path})
						}
					}
				}
				best = nb
				if len(best) > 400 {
					sort.SliceStable(best, func(a, b int) bool { return best[a].cost < best[b].cost })
					best = best[:400]
				}
			}
			var final *repairState
			for i := range best {
				if best[i].t.Cmp(M) == 0 {
					final = &best[i]
					break
				}
			}
			if final != nil && final.cost <= 3 {
				var newEvs []*Event
				for i, d := range final.path {
					if d.Sign() == 0 {
						continue
					}
					e := evs[i]
					if d.Cmp(e.Dur) != 0 {
						e.Dur = d
						e.Dots = 0
						fixed++
					}
					newEvs = append(newEvs, e)
				}
				m.Voices[key] = newEvs
			}
		}
	}
	return fixed
}

// ------------------------------------------------------------------ align_rhythm

var alignValues = func() map[string]bool {
	out := map[string]bool{}
	for _, v := range []F{RF(1, 16), RF(1, 8), RF(3, 16), RF(1, 4), RF(3, 8), RF(1, 2), RF(3, 4), RF(1), RF(3, 2)} {
		out[v.RatString()] = true
	}
	return out
}()

func isDottedValue(d F) bool {
	for _, v := range []F{RF(3, 16), RF(3, 8), RF(3, 4), RF(3, 2)} {
		if d.Cmp(v) == 0 {
			return true
		}
	}
	return false
}

func eventSig(evs []*Event) string {
	var b strings.Builder
	for _, e := range evs {
		fmt.Fprintf(&b, "%d|%s|%v;", roundToInt(e.X), e.Dur.RatString(), len(e.Notes) > 0)
	}
	return b.String()
}

type onset struct {
	x float64
	t F
}

func onsets(evs []*Event) []onset {
	t := RF(0)
	out := make([]onset, 0, len(evs))
	for _, e := range evs {
		out = append(out, onset{e.X, t})
		t = rfAdd(t, e.Dur)
	}
	return out
}

// AlignRhythm — pipeline.align_rhythm: ноты, напечатанные на одной вертикали, звучат
// вместе. Голоса, чей такт сходится, задают карту x → начало; несогласный голос получает
// длительности по этой карте, если они — обычные ноты.
func AlignRhythm(measures []*Measure) int {
	tol := 0.8 * ml.IL
	changed := 0
	for _, m := range measures {
		M := m.Meter
		if M == nil {
			continue
		}
		var keys [][2]int
		for k := range m.Voices {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i][0] != keys[j][0] {
				return keys[i][0] < keys[j][0]
			}
			return keys[i][1] < keys[j][1]
		})
		type voiceEntry struct {
			key [2]int
			evs []*Event
		}
		var voices []voiceEntry
		seen := map[string]bool{}
		for _, k := range keys {
			evs := m.Voices[k]
			if len(evs) == 0 {
				continue
			}
			s := eventSig(evs)
			if seen[s] {
				continue
			}
			seen[s] = true
			voices = append(voices, voiceEntry{k, evs})
		}
		if len(voices) < 2 {
			continue
		}

		type col struct {
			x     float64
			cnt   map[string]int
			order []string
			vals  map[string]F
			total int
		}
		var cols []*col
		for _, ve := range voices {
			s := RF(0)
			for _, e := range ve.evs {
				s = rfAdd(s, e.Dur)
			}
			if s.Cmp(M) != 0 {
				continue
			}
			for _, on := range onsets(ve.evs) {
				var found *col
				for _, c := range cols {
					if math.Abs(c.x-on.x) < tol {
						found = c
						break
					}
				}
				if found == nil {
					found = &col{x: on.x, cnt: map[string]int{}, vals: map[string]F{}}
					cols = append(cols, found)
				}
				key := on.t.RatString()
				if _, ok := found.cnt[key]; !ok {
					found.order = append(found.order, key)
					found.vals[key] = on.t
				}
				found.cnt[key]++
				found.total++
			}
		}
		if len(cols) == 0 {
			continue
		}
		type cmapEntry struct {
			x        float64
			t        F
			winCount int
			total    int
		}
		var cmap []cmapEntry
		for _, c := range cols {
			best := c.order[0]
			for _, k := range c.order[1:] {
				if c.cnt[k] > c.cnt[best] {
					best = k
				}
			}
			cmap = append(cmap, cmapEntry{c.x, c.vals[best], c.cnt[best], c.total})
		}
		sort.Slice(cmap, func(i, j int) bool {
			if cmap[i].x != cmap[j].x {
				return cmap[i].x < cmap[j].x
			}
			if cmp := cmap[i].t.Cmp(cmap[j].t); cmp != 0 {
				return cmp < 0
			}
			if cmap[i].winCount != cmap[j].winCount {
				return cmap[i].winCount < cmap[j].winCount
			}
			return cmap[i].total < cmap[j].total
		})
		at := func(x float64) *cmapEntry {
			for i := range cmap {
				if math.Abs(cmap[i].x-x) < tol {
					return &cmap[i]
				}
			}
			return nil
		}

		for _, ve := range voices {
			evs := ve.evs
			on := onsets(evs)
			sSum := RF(0)
			for _, e := range evs {
				sSum = rfAdd(sSum, e.Dur)
			}
			okSum := sSum.Cmp(M) == 0
			bad := false
			for _, o := range on {
				c := at(o.x)
				if c != nil && c.total >= 2 && float64(c.winCount) > float64(c.total)/2 && c.t.Cmp(o.t) != 0 {
					bad = true
					break
				}
			}
			if okSum && !bad {
				continue
			}
			target := make([]F, len(on))
			for i, o := range on {
				c := at(o.x)
				if c != nil && (c.total >= 2 || !okSum) {
					target[i] = c.t
				}
			}
			if target[0] == nil {
				target[0] = RF(0)
			}
			allSet := true
			for _, t := range target {
				if t == nil {
					allSet = false
					break
				}
			}
			if !allSet {
				continue
			}
			var durs []F
			durSum := RF(0)
			valid := true
			for i := range target {
				var b F
				if i+1 < len(target) {
					b = target[i+1]
				} else {
					b = M
				}
				d := rfSub(b, target[i])
				if !alignValues[d.RatString()] {
					valid = false
					break
				}
				durs = append(durs, d)
				durSum = rfAdd(durSum, d)
			}
			if !valid || durSum.Cmp(M) != 0 {
				continue
			}
			n := 0
			for i, d := range durs {
				if d.Cmp(evs[i].Dur) != 0 {
					n++
				}
			}
			if n == 0 || n > 3 {
				continue
			}
			before := eventSig(evs)
			var twins [][]*Event
			for _, k2 := range keys {
				if k2 == ve.key {
					continue
				}
				v2 := m.Voices[k2]
				if len(v2) == 0 {
					continue
				}
				if eventSig(v2) == before {
					twins = append(twins, v2)
				}
			}
			apply := func(lst []*Event) {
				for i, d := range durs {
					e := lst[i]
					if d.Cmp(e.Dur) != 0 {
						e.Dur = d
						e.Base = d
						if isDottedValue(d) {
							e.Dots = 1
						} else {
							e.Dots = 0
						}
					}
				}
			}
			apply(evs)
			for _, t := range twins {
				apply(t)
			}
			changed += n
		}
	}
	return changed
}

// ------------------------------------------------------------------ run (pipeline.run)

// RunPages — pipeline.run: от списка ml.Result (по странице) до MusicXML. Полный ML-путь
// без .omr-проекта (конвейер старого движка — Run/RunSheets — остаётся отдельно для чтения
// .omr; см. run.go).
// Отладочные переключатели (только для cmd/dieza-page): пропустить стадии подгонки ритма.
var DebugSkipRepair, DebugSkipAlign bool

func RunPages(results []*ml.Result, outPath, title string) (*RunReport, error) {
	ml.FinalizeSyllabic(results)
	ml.CloseOpenSlurs(results)
	ml.SettleRehearsal(results)
	pages := make([]*PageInfo, len(results))
	for i, r := range results {
		pages[i] = &PageInfo{Res: r, StaffLabels: staffLabelsOf(r), Lyrics: lyricRefsOf(r)}
	}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, log := BuildMeasuresFromPages(pages, single, chordal, nil)
	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	// Сначала согласование по вертикалям (голоса, чей такт сошёлся, задают карту x → начало),
	// затем минимальная правка длительностей. Обратный порядок: repair, не зная о соседних
	// голосах, «чинит» сумму любой правдоподобной заменой и закрепляет ошибку до того, как
	// align успевает исправить её по остальным голосам.
	if !DebugSkipAlign {
		AlignRhythm(measures)
	}
	if !DebugSkipRepair {
		RepairRhythm(measures)
	}

	singleSet := map[int]bool{}
	for _, k := range single {
		singleSet[k] = true
	}
	twoVoiceSet := map[int]bool{}
	for k, v := range ratio {
		if v >= 0.3 {
			twoVoiceSet[k] = true
		}
	}
	var header *Header
	if len(results) > 0 {
		// lyrics.page_header возвращает map (title/composer/lyricist/subtitle) — переносим
		// в Header, как Python assemble()/run(): head = dict(results[0].get('header') or {},
		// time_symbol=results[0].get('time_symbol'), ...). Поля title/composer/lyricist
		// ExportMusicXML кладёт в <identification>/<credit-words> (musicxml.go:889,1456).
		// Без этого OCR'нутый заголовок читался, но тут же выбрасывался — на экспорт всегда
		// уходил только переданный DB title.
		//
		// КРИТИЧНО: Python строит header=dict(..., time_symbol=...) ВСЕГДА, когда results
		// не пуст — независимо от того, нашёлся ли page_header. header.TimeSymbol — это
		// единственный источник символа "C"/"cut" для самого первого такта партитуры, когда
		// его собственный такт не нёс явного совпадения в res['meters'] (musicxml.go:1033-1038,
		// `sym = header.TimeSymbol` при `no == 0` и отсутствии mm.TimeSig/mm.TimeSymbol=="glyph").
		// Раньше header оставался nil, если results[0].Header==nil (нет распознанного
		// титульного блока) — тогда ExportMusicXML получал header=nil -> TimeSymbol="" -> общий
		// такт "C" печатался как голое <time><beats>4</beats><beat-type>4</beat-type></time>
		// вместо <time symbol="common">, хотя symbols.py/symbols_extract.go уже определили
		// res.TimeSymbol="common" по странице (жалоба владельца: "C" читается как цифровое 4/4).
		header = &Header{TimeSymbol: results[0].TimeSymbol}
		if results[0].Header != nil {
			if s, ok := results[0].Header["title"].(string); ok {
				header.Title = s
			}
			if s, ok := results[0].Header["composer"].(string); ok {
				header.Composer = s
			}
			if s, ok := results[0].Header["lyricist"].(string); ok {
				header.Lyricist = s
			}
			if s, ok := results[0].Header["subtitle"].(string); ok {
				header.Subtitle = s
			}
			// lyrics.page_header также строит позиционированные строки заголовка
			// (header['lines'], каждая с ролью title/composer/lyricist/subtitle и
			// координатами как на скане — dieza_engine/score.py:_defaults_and_credits
			// рисует ИМЕННО их как <credit>, не только <identification>). Раньше сюда
			// доходили только скалярные title/composer/lyricist/subtitle строки, а
			// header.Lines оставался пустым -> defaultsAndCredits откатывался на
			// единственную строку-заголовок (musicxml.go:265-267), и композитор/автор
			// слов попадали в <identification>, но никогда не появлялись как видимый
			// <credit> на странице (жалоба владельца: "нет имён композитора и автора").
			if rawLines, ok := results[0].Header["lines"].([]map[string]any); ok {
				for _, rl := range rawLines {
					hl := HeaderLine{}
					if s, ok := rl["text"].(string); ok {
						hl.Text = s
					}
					if s, ok := rl["align"].(string); ok {
						hl.Align = s
					}
					if b, ok := rl["bold"].(bool); ok {
						hl.Bold = b
					}
					if f, ok := rl["size_sp"].(float64); ok {
						hl.SizeSp = f
					}
					if f, ok := rl["top_sp"].(float64); ok {
						hl.TopSp = f
					}
					if s, ok := rl["role"].(string); ok {
						hl.Role = s
					}
					header.Lines = append(header.Lines, hl)
				}
			}
			if rawPage, ok := results[0].Header["page"].(map[string]float64); ok {
				header.Page = &HeaderPage{
					WSp: rawPage["w_sp"], HSp: rawPage["h_sp"], IlMM: rawPage["il_mm"],
					LeftSp: rawPage["left_sp"], RightSp: rawPage["right_sp"],
				}
			}
		}
	}
	if err := ExportMusicXML(measures, outPath, title, false, singleSet, twoVoiceSet, header, "original"); err != nil {
		return nil, err
	}

	bad := 0
	var mismatches []map[string]any
	for i, m := range measures {
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			s := RF(0)
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
			}
			if m.Meter == nil || s.Cmp(m.Meter) != 0 {
				bad++
				mismatches = append(mismatches, map[string]any{
					"measure": i + 1, "staff": key[0] + 1, "voice": key[1],
					"length": s.RatString(), "meter": ratStr(m.Meter),
				})
			}
		}
	}
	if len(mismatches) > 60 {
		mismatches = mismatches[:60]
	}
	var systems int
	for _, l := range log {
		_ = l
		systems++
	}
	return &RunReport{
		Sheets: len(results), Systems: systems, Measures: len(measures),
		DurationMismatch: bad, Mismatches: mismatches,
	}, nil
}

var _ = big.NewRat // держим math/big импорт явно использованным (repairState.t и т.п. уже *big.Rat через F)
