package dieza

import (
	"sort"
	"strconv"

	"dieza-omr/internal/ml"
)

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
