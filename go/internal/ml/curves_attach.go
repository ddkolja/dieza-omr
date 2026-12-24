package ml

import (
	"fmt"
	"math"
)

// ------------------------------------------------------------------ attach_curves

// twoVoiceStaff — curves._two_voice_staff: на стане достаточно пар (вверх/вниз рядом по x),
// чтобы считать его двухголосным.
func twoVoiceStaff(chords []*Chord) bool {
	var cs []*Chord
	for _, c := range chords {
		if c.Up != nil {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return false
	}
	pair := 0
	for _, c := range cs {
		for _, o := range cs {
			if *o.Up != *c.Up && math.Abs(o.X-c.X) < 1.3*IL {
				pair++
				break
			}
		}
	}
	return float64(pair)/float64(len(cs)) >= 0.15
}

// anchorY — curves._anchor: верхняя/нижняя головка аккорда, либо (если штиль торчит ещё
// дальше в сторону лиги) кончик штиля.
func anchorY(c *Chord, above bool) float64 {
	if above {
		y := c.Heads[0].Cy
		for _, h := range c.Heads[1:] {
			if h.Cy < y {
				y = h.Cy
			}
		}
		if c.Up != nil && *c.Up && c.Tip != nil && *c.Tip < y {
			return *c.Tip
		}
		return y
	}
	y := c.Heads[0].Cy
	for _, h := range c.Heads[1:] {
		if h.Cy > y {
			y = h.Cy
		}
	}
	if c.Up != nil && !*c.Up && c.Tip != nil && *c.Tip > y {
		return *c.Tip
	}
	return y
}

type slurEnd struct {
	sc    float64
	chord *Chord
	st    *MLStaff
}

// AttachCurves — curves.attach_curves (single=None: единственный путь вызова в
// продукте — single_k всегда вычисляется автоматически через twoVoiceStaff).
// Концы лиг -> аккорды (above: верхний голос, below: нижний); завязки (ties) между
// головками той же высоты без ноты между ними на том же стане; клинья -> res.Directions.
func AttachCurves(res *Result, slurs []Slur, hairpins []Hairpin) {
	for _, system := range res.Systems {
		singleK := map[int]bool{}
		for k, st := range system {
			if !twoVoiceStaff(res.Chords[st.ID]) {
				singleK[k] = true
			}
		}
		top := system[0].LineY(0, float64(system[0].Left)) - 4*IL
		bot := system[len(system)-1].LineY(4, float64(system[len(system)-1].Left)) + 4*IL
	slurLoop: // переход к следующей лиге той же системы (раньше метка стояла на цикле по системам, и первая же
		// завязка в системе отбрасывала все остальные её лиги)
		for _, sl := range slurs {
			ym := (sl.Y0 + sl.Y1) / 2
			if !(top <= ym && ym <= bot) {
				continue
			}
			var ends [2]*slurEnd
			for side := 0; side < 4; side++ {
				// стороны 2 и 3 — запасной поиск конца без учёта направления штиля (унисон двух голосов: общая нота
				// нарисована одним штилем, и конец дуги второго голоса лежит на аккорде «чужого» направления)
				if ends[side-side/2*2] != nil && side >= 2 {
					continue
				}
				anyDir := side >= 2
				var ex, ey float64
				if side%2 == 0 {
					ex, ey = sl.X0, sl.Y0
				} else {
					ex, ey = sl.X1, sl.Y1
				}
				var best *slurEnd
				for k, st := range system {
					for _, c := range res.Chords[st.ID] {
						if len(c.Heads) == 0 {
							continue
						}
						if !anyDir && !singleK[k] && c.Up != nil && *c.Up != sl.Above {
							continue
						}
						var d float64
						if side%2 == 0 {
							d = ex - c.X
						} else {
							d = c.X - ex
						}
						if !(d >= -1.2*IL && d <= 4.5*IL) || (anyDir && d > 2.0*IL) {
							continue
						}
						var hy float64
						if sl.Above {
							hy = c.Heads[0].Cy
							for _, h := range c.Heads[1:] {
								if h.Cy < hy {
									hy = h.Cy
								}
							}
						} else {
							hy = c.Heads[0].Cy
							for _, h := range c.Heads[1:] {
								if h.Cy > hy {
									hy = h.Cy
								}
							}
						}
						dy := math.Abs(hy - ey)
						if d2 := math.Abs(anchorY(c, sl.Above) - ey); d2 < dy {
							dy = d2
						}
						if dy > 3.5*IL {
							continue
						}
						sc := 0.6 * dy
						if d >= 0 {
							sc += d
						} else {
							sc += -3.0 * d
						}
						if best == nil || sc < best.sc {
							best = &slurEnd{sc, c, st}
						}
					}
				}
				if side < 2 {
					ends[side] = best
				} else if best != nil {
					ends[side-2] = best
				}
			}
			a, b := ends[0], ends[1]
			var xsSys []float64
			for _, st_ := range system {
				for _, c := range res.Chords[st_.ID] {
					if len(c.Heads) > 0 {
						xsSys = append(xsSys, c.X)
					}
				}
			}
			if len(xsSys) > 0 {
				mn, mx := xsSys[0], xsSys[0]
				for _, v := range xsSys {
					if v < mn {
						mn = v
					}
					if v > mx {
						mx = v
					}
				}
				if sl.X0 < mn-0.3*IL {
					a = nil // продолжение лиги с предыдущей системы
				}
				if sl.X1 > mx+1.0*IL {
					b = nil // лига уходит в следующую систему
				}
			}
			if a != nil && b != nil && a.chord == b.chord {
				continue
			}
			plc := "below"
			if sl.Above {
				plc = "above"
			}
			if a != nil && b != nil && a.st == b.st {
				st := a.st
				var same []*Chord
				for _, c := range res.Chords[st.ID] {
					if a.chord.X < c.X && c.X < b.chord.X &&
						(c.Up == nil || (a.chord.Up != nil && *c.Up == *a.chord.Up)) {
						same = append(same, c)
					}
				}
				pitchesA := map[float64]*Obj{}
				for _, h := range a.chord.Heads {
					pitchesA[h.Pitch] = h
				}
				var common []*Obj
				for _, h := range b.chord.Heads {
					if _, ok := pitchesA[h.Pitch]; ok {
						common = append(common, h)
					}
				}
				if len(same) == 0 && len(common) > 0 && b.chord.X-a.chord.X < 12*IL {
					var ha *Obj
					if !sl.Above {
						ha = pitchesA[common[0].Pitch]
					} else {
						minP := common[0].Pitch
						for _, h := range common[1:] {
							if h.Pitch < minP {
								minP = h.Pitch
							}
						}
						ha = pitchesA[minP]
					}
					var hb *Obj
					for _, h := range common {
						if h.Pitch == ha.Pitch {
							hb = h
							break
						}
					}
					if a.chord.TieHeads == nil {
						a.chord.TieHeads = map[int]bool{}
					}
					a.chord.TieHeads[ha.ID] = true
					if b.chord.TieStopHeads == nil {
						b.chord.TieStopHeads = map[int]bool{}
					}
					b.chord.TieStopHeads[hb.ID] = true
					continue slurLoop
				}
			}
			if a != nil {
				a.chord.SlurStart = append(a.chord.SlurStart, plc)
				if b == nil && len(xsSys) > 0 {
					mx := xsSys[0]
					for _, v := range xsSys {
						if v > mx {
							mx = v
						}
					}
					if sl.X1 > mx-1.0*IL {
						k_ := -1
						for idx, s_ := range system {
							if s_ == a.st {
								k_ = idx
								break
							}
						}
						res.OpenSlurs = append(res.OpenSlurs, OpenSlurRef{System: system[0].System, K: k_, Plc: plc})
					}
				}
			}
			if b != nil {
				b.chord.SlurStop = append(b.chord.SlurStop, plc)
				if a == nil && len(xsSys) > 0 {
					mn := xsSys[0]
					for _, v := range xsSys {
						if v < mn {
							mn = v
						}
					}
					if sl.X0 < mn {
						k_ := -1
						for idx, s_ := range system {
							if s_ == b.st {
								k_ = idx
								break
							}
						}
						res.ClosedOpen = append(res.ClosedOpen, OpenSlurRef{System: system[0].System, K: k_, Plc: plc})
					}
				}
			}
		}
	}

	for _, hp := range hairpins {
		var best *MLStaff
		bestD := math.MaxFloat64
		for _, st := range res.Staves {
			d := math.Min(math.Abs(st.LineY(0, hp.X0)-hp.Y), math.Abs(st.LineY(4, hp.X0)-hp.Y))
			if d < bestD {
				bestD = d
				best = st
			}
		}
		if best == nil {
			continue
		}
		plc := "below"
		if hp.Y < best.LineY(2, hp.X0) {
			plc = "above"
		}
		dy := roundI((best.LineY(0, hp.X0) - hp.Y) / IL * 10)
		if res.Directions == nil {
			res.Directions = map[int][]Direction{}
		}
		res.Directions[best.ID] = append(res.Directions[best.ID],
			Direction{X: hp.X0, XML: fmt.Sprintf(`<direction placement="%s"><direction-type><wedge type="%s" default-y="%d"/></direction-type></direction>`, plc, hp.Kind, dy)},
			Direction{X: hp.X1, XML: `<direction><direction-type><wedge type="stop"/></direction-type></direction>`},
		)
	}
}

// ------------------------------------------------------------------ close_open_slurs

// CloseOpenSlurs — curves.close_open_slurs: лига, уходящая за конец системы, закрывается
// на первой ноте того же голоса в следующей системе (следующей странице, если это была
// последняя система страницы). Лига последней системы последней страницы остаётся
// незакрытой: это единственный легитимный случай — лига обрезана границей всего произведения
// (Chord.SlurStart без Chord.SlurStop), а не потерянный конец посередине.
func CloseOpenSlurs(results []*Result) {
	type seqItem struct {
		pi     int
		system []*MLStaff
	}
	var seq []seqItem
	for pi, res := range results {
		for _, sy := range res.Systems {
			seq = append(seq, seqItem{pi, sy})
		}
	}
	for i, item := range seq {
		res := results[item.pi]
		system := item.system
		for _, os := range res.OpenSlurs {
			if os.System != system[0].System || i+1 >= len(seq) {
				continue
			}
			next := seq[i+1]
			nres := results[next.pi]
			nsys := next.system
			if os.K >= len(nsys) {
				continue
			}
			dup := false
			for _, co := range nres.ClosedOpen {
				if co.System == nsys[0].System && co.K == os.K && co.Plc == os.Plc {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			st := nsys[os.K]
			var cs []*Chord
			for _, c := range nres.Chords[st.ID] {
				if len(c.Heads) == 0 {
					continue
				}
				if c.Up == nil || (*c.Up == (os.Plc == "above")) || !twoVoiceStaff(nres.Chords[st.ID]) {
					cs = append(cs, c)
				}
			}
			if len(cs) > 0 {
				best := cs[0]
				for _, c := range cs[1:] {
					if c.X < best.X {
						best = c
					}
				}
				best.SlurStop = append(best.SlurStop, os.Plc)
			}
		}
	}
}
