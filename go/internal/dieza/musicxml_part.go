package dieza

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
)

// ------------------------------------------------------------------ beam groups

func beamStates(evs []*Event) map[int][][2]string {
	out := map[int][][2]string{}
	base := func(e *Event) F {
		if e.Base != nil {
			return e.Base
		}
		return e.Dur
	}
	shares := func(a, b *Event) bool {
		if a.BeamIDs == nil || b.BeamIDs == nil {
			return false
		}
		for k := range a.BeamIDs {
			if b.BeamIDs[k] {
				return true
			}
		}
		return false
	}
	i := 0
	for i < len(evs) {
		j := i
		for j+1 < len(evs) && len(evs[j].Notes) > 0 && len(evs[j+1].Notes) > 0 &&
			base(evs[j]).Cmp(RF(1, 8)) <= 0 && base(evs[j+1]).Cmp(RF(1, 8)) <= 0 && shares(evs[j], evs[j+1]) {
			j++
		}
		if j > i {
			for k := i; k <= j; k++ {
				st := "continue"
				if k == i {
					st = "begin"
				} else if k == j {
					st = "end"
				}
				lv := [][2]string{{"1", st}}
				if base(evs[k]).Cmp(RF(1, 16)) <= 0 {
					prev16 := k > i && base(evs[k-1]).Cmp(RF(1, 16)) <= 0
					next16 := k < j && base(evs[k+1]).Cmp(RF(1, 16)) <= 0
					var st2 string
					switch {
					case prev16 && next16:
						st2 = "continue"
					case next16:
						st2 = "begin"
					case prev16:
						st2 = "end"
					case k == i:
						st2 = "forward hook"
					default:
						st2 = "backward hook"
					}
					lv = append(lv, [2]string{"2", st2})
				}
				out[k] = lv
			}
		}
		i = j + 1
	}
	return out
}

func exportPartBody(part Part, measures []*Measure, firstPartID string, header *Header, fullPages, twoVoiceStaves map[int]bool, maxVerse int, inPno func(int) bool) string {
	k := part.Srcs[0][0]
	var ms strings.Builder
	var prevMeter F
	prevSet := false
	prevVal := 0
	prevShown := true
	for no, m := range measures {
		// Нумерация как в печати: затакт (если он есть) — такт 1, дальше 2, 3, … Всегда no+1.
		pickup := no == 0 && measureHasPickup(measures, 0)
		var x []string
		if pickup {
			x = append(x, `<measure number="1" implicit="yes">`)
		} else {
			x = append(x, fmt.Sprintf(`<measure number="%d">`, no+1))
		}
		if no == 0 {
			// Номера тактов проставляет движок (как Sibelius): показывать в начале каждой
			// системы. Печатные номера с листа не читаются — счёт ведётся по тактам.
			x = append(x, `<print><measure-numbering>system</measure-numbering></print>`)
		}
		if no > 0 {
			pm := measures[no-1]
			if pm.Sheet != m.Sheet && fullPages[m.Sheet] {
				x = append(x, `<print new-page="yes"/>`)
			} else if pm.System != m.System {
				x = append(x, `<print new-system="yes"/>`)
			}
		}
		var att []string
		if no == 0 {
			att = append(att, fmt.Sprintf("<divisions>%d</divisions>", DIV))
		}
		// Python: cur = m.fifths.get(k) → None, если стана нет в такте; None != любое число.
		cur, present := m.Fifths[k]
		if present {
			if !prevSet || prevVal != cur {
				att = append(att, fmt.Sprintf("<key><fifths>%d</fifths></key>", cur))
				prevSet, prevVal = true, cur
			}
		} else if prevSet {
			// None != число → перезаписать нулём; prev снова None
			att = append(att, "<key><fifths>0</fifths></key>")
			prevSet = false
		}
		mm := m
		if no == 0 && measureHasPickup(measures, 0) && len(measures) > 1 {
			mm = measures[1]
		}
		skipMeterWrite := prevMeter != nil && prevMeter.Cmp(mm.Meter) == 0
		if no == 1 && prevMeter == nil {
			skipMeterWrite = false
		}
		if !skipMeterWrite {
			b, t := 0, 0
			if mm.TimeSig != nil {
				b, t = mm.TimeSig[0], mm.TimeSig[1]
			} else {
				bs := measureSigKey(mm.Meter)
				b, t = bs[0], bs[1]
			}
			if RF(int64(b), int64(t)).Cmp(mm.Meter) != 0 {
				bs := measureSigKey(mm.Meter)
				b, t = bs[0], bs[1]
			}
			cs := header.MeterSig
			if cs != nil && RF(int64(cs[0]), int64(cs[1])).Cmp(mm.Meter) == 0 {
				if mm.TimeSig == nil || no == 0 {
					b, t = cs[0], cs[1]
				}
			}
			sym := ""
			if mm.TimeSig != nil || mm.TimeSymbol == "glyph" {
				sym = mm.TimeSymbol
			} else if no == 0 {
				sym = header.TimeSymbol
			}
			tsym := ""
			if (sym == "common" || sym == "cut" || sym == "glyph") && b == 4 && t == 4 {
				tsym = ` symbol="common"`
			} else if (sym == "common" || sym == "cut" || sym == "glyph") && b == 2 && t == 2 {
				tsym = ` symbol="cut"`
			}
			att = append(att, fmt.Sprintf("<time%s><beats>%d</beats><beat-type>%d</beat-type></time>", tsym, b, t))
			prevMeter = mm.Meter
		}
		if no == 0 {
			cl := CLEF_XML[part.Clef]
			if cl == "" {
				cl = CLEF_XML["TREBLE"]
			}
			att = append(att, cl)
		}
		if no == 0 || measures[no-1].System != m.System || measures[no-1].Sheet != m.Sheet {
			shown := false
			for _, src := range part.Srcs {
				for key := range m.Voices {
					if key[0] == src[0] {
						shown = true
					}
				}
			}
			if shown != prevShown {
				val := "no"
				if shown {
					val = "yes"
				}
				att = append(att, fmt.Sprintf(`<staff-details print-object="%s"/>`, val))
				prevShown = shown
			}
		}
		if len(att) > 0 {
			x = append(x, "<attributes>"+strings.Join(att, "")+"</attributes>")
		}
		if no == 0 && part.ID == firstPartID && header.TempoBPM > 0 {
			x = append(x, fmt.Sprintf(`<sound tempo="%d"/>`, header.TempoBPM))
		}
		if m.BarLeft == "forward" || m.EndingStart != "" {
			s := "<barline location=\"left\">"
			if m.BarLeft == "forward" {
				s += "<bar-style>heavy-light</bar-style>"
			}
			if m.EndingStart != "" {
				s += fmt.Sprintf(`<ending number="%s" type="start">%s.</ending>`, m.EndingStart, m.EndingStart)
			}
			if m.BarLeft == "forward" {
				s += `<repeat direction="forward"/>`
			}
			s += "</barline>"
			x = append(x, s)
		}

		type vlistT struct {
			idx int
			evs []*Event
		}
		var vl []vlistT
		for i, src := range part.Srcs {
			vl = append(vl, vlistT{i, m.Voices[src]})
		}
		if len(part.Srcs) == 2 && part.Srcs[0][0] == part.Srcs[1][0] && !twoVoiceStaves[k] && len(vl) == 2 {
			e1, e2 := vl[0].evs, vl[1].evs
			same := len(e1) == len(e2)
			if same {
				for i := range e1 {
					if e1[i].Dur.Cmp(e2[i].Dur) != 0 {
						same = false
						break
					}
				}
			}
			if same {
				for i := range e1 {
					a, b := e1[i], e2[i]
					aEmpty, bEmpty := len(a.Notes) == 0, len(b.Notes) == 0
					if aEmpty != bEmpty {
						same = false
						break
					}
					if !aEmpty && !chordKeyEq(a.ChordKey, b.ChordKey) {
						same = false
						break
					}
				}
			}
			if same {
				var merged []*Event
				for i := range e1 {
					a, b := e1[i], e2[i]
					ids := map[string]bool{}
					for _, n := range a.Notes {
						ids[n.Step+fmt.Sprint(n.Octave)] = true
					}
					c := *a
					c.Notes = append([]Note{}, a.Notes...)
					for _, n := range b.Notes {
						if !ids[n.Step+fmt.Sprint(n.Octave)] {
							c.Notes = append(c.Notes, n)
						}
					}
					merged = append(merged, &c)
				}
				vl = []vlistT{{0, merged}}
			}
		}
		two := len(vl) >= 2

		v1Lyr := map[string]string{}
		v1Notes := map[string]bool{}
		type restT struct {
			onset F
			ev    *Event
		}
		var v1Rests []restT
		t1 := RF(0)
		for _, e := range vl[0].evs {
			if e.Lyric != "" {
				v1Lyr[t1.RatString()] = e.Lyric
			}
			if len(e.Notes) > 0 {
				v1Notes[t1.RatString()] = true
			} else {
				v1Rests = append(v1Rests, restT{t1, e})
			}
			t1 = new(big.Rat).Add(t1, e.Dur)
		}
		if t1.Cmp(m.Meter) < 0 {
			gap := new(big.Rat).Sub(m.Meter, t1)
			v1Rests = append(v1Rests, restT{t1, &Event{Notes: []Note{}, Dur: gap}})
		}

		for vi, vv := range vl {
			if vi > 0 {
				x = append(x, fmt.Sprintf("<backup><duration>%d</duration></backup>", mulIntRat(m.Meter, 4*DIV)))
			}
			evs := vv.evs
			onset := RF(0)
			beamOf := beamStates(evs)
			tot := RF(0)
			dirs := append([]Dir(nil), m.Dirs[k]...)
			if vi != 0 {
				dirs = nil
			}
			for eIdx, e := range evs {
				nx := m.Right
				if eIdx+1 < len(evs) {
					nx = evs[eIdx+1].X
				}
				for len(dirs) > 0 && dirs[0].X < nx-0.5*20 {
					d := dirs[0]
					dirs = dirs[1:]
					xml_ := d.XML
					if d.X > e.X+20 && nx > e.X {
						off := (d.X - e.X) / (nx - e.X)
						if off > 1.0 {
							off = 1.0
						}
						o := int(off*ratFloat(e.Dur)*4*DIV + 0.5)
						if o > 0 {
							xml_ = strings.Replace(xml_, "</direction>", fmt.Sprintf("<offset>%d</offset></direction>", o), 1)
						}
					}
					x = append(x, xml_)
				}
				eOn := onset
				onset = new(big.Rat).Add(onset, e.Dur)
				tot = new(big.Rat).Add(tot, e.Dur)
				d := mulIntRat(e.Dur, 4*DIV)
				t, dots := noteType(e.Dur)
				if len(e.Notes) == 0 {
					hide := e.Hidden
					if vi > 0 && !hide {
						for _, rr := range v1Rests {
							if rr.ev == e || rr.ev == nil {
								continue
							}
							if len(rr.ev.Notes) == 0 && rr.onset.Cmp(eOn) == 0 && rr.ev.Dur.Cmp(e.Dur) == 0 {
								hide = true
								break
							}
						}
					}
					wholeBar := len(evs) == 1 && e.Dur.Cmp(m.Meter) == 0 && !m.pickupState()
					ownFerm := false
					if hasFermata(e) && ((fermataBelow(e) == (vi == len(vl)-1)) || len(vl) == 1) {
						ownFerm = true
					}
					ferm := ""
					if !hide && ownFerm {
						ftp := "upright"
						if fermataBelow(e) {
							ftp = "inverted"
						}
						ferm = fmt.Sprintf(`<notations><fermata type="%s"/></notations>`, ftp)
					}
					s := "<note"
					if hide {
						s += ` print-object="no"`
					}
					s += "><rest"
					if wholeBar {
						s += ` measure="yes"`
					}
					s += fmt.Sprintf("/><duration>%d</duration><voice>%d</voice>", d, vi+1)
					if t != "" && !wholeBar {
						s += fmt.Sprintf("<type>%s</type>%s", t, strings.Repeat("<dot/>", dots))
					}
					s += ferm + "</note>"
					x = append(x, s)
					continue
				}
				// собрать sorted notes по убыванию высоты: -(octave*7 + stepIdx)
				idxNotes := append([]Note(nil), e.Notes...)
				sort.SliceStable(idxNotes, func(i, j int) bool {
					return noteHeight(idxNotes[i]) > noteHeight(idxNotes[j])
				})
				for ci, n := range idxNotes {
					var y []string
					y = append(y, "<note>")
					if ci > 0 {
						y = append(y, "<chord/>")
					}
					s := fmt.Sprintf("<pitch><step>%s</step>", n.Step)
					if n.Alter != 0 {
						s += fmt.Sprintf("<alter>%d</alter>", n.Alter)
					}
					s += fmt.Sprintf("<octave>%d</octave></pitch><duration>%d</duration>", n.Octave, d)
					y = append(y, s)
					if n.TieStop {
						y = append(y, `<tie type="stop"/>`)
					}
					if n.TieStart {
						y = append(y, `<tie type="start"/>`)
					}
					y = append(y, fmt.Sprintf("<voice>%d</voice>", vi+1))
					if t != "" {
						y = append(y, fmt.Sprintf("<type>%s</type>", t)+strings.Repeat("<dot/>", dots))
					}
					if n.ExplicitAlter {
						acc := map[int]string{1: "sharp", -1: "flat", 0: "natural", 2: "double-sharp", -2: "flat-flat"}[n.Alter]
						y = append(y, "<accidental>"+acc+"</accidental>")
					}
					if two {
						if float64(vi) < float64(len(vl))/2 {
							y = append(y, "<stem>up</stem>")
						} else {
							y = append(y, "<stem>down</stem>")
						}
					}
					if beams, ok := beamOf[eIdx]; ok && ci == 0 {
						for _, lv := range beams {
							y = append(y, fmt.Sprintf(`<beam number="%s">%s</beam>`, lv[0], lv[1]))
						}
					}
					var nots []string
					if n.TieStop {
						nots = append(nots, `<tied type="stop"/>`)
					}
					if n.TieStart {
						nots = append(nots, `<tied type="start"/>`)
					}
					if ci == 0 {
						for range e.SlurStop {
							nots = append(nots, fmt.Sprintf(`<slur type="stop" number="%d"/>`, vi+1))
						}
						for _, p := range e.SlurStart {
							nots = append(nots, fmt.Sprintf(`<slur type="start" number="%d" placement="%s"/>`, vi+1, p))
						}
					}
					if e.Accent && ci == 0 {
						nots = append(nots, `<articulations><accent placement="above"/></articulations>`)
					}
					if hasFermata(e) && ci == 0 && ((fermataBelow(e) == (vi == len(vl)-1)) || len(vl) == 1) {
						ftp := "upright"
						if fermataBelow(e) {
							ftp = "inverted"
						}
						nots = append(nots, fmt.Sprintf(`<fermata type="%s"/>`, ftp))
					}
					if len(nots) > 0 {
						y = append(y, "<notations>"+strings.Join(nots, "")+"</notations>")
					}
					sameStaff := vi > 0 && sameStaffCount(part.Srcs) == 1
					if ci == 0 && e.Lyric != "" && !inPno(k) && !(vi > 0 && v1Lyr[eOn.RatString()] == e.Lyric) &&
						!(sameStaff && v1Notes[eOn.RatString()]) {
						lyr := e.Lyrics
						if len(lyr) == 0 {
							where := e.LyricWhere
							if where == "" {
								where = "below"
							}
							lyr = []Verse{{1, where, e.Lyric, e.Syllabic}}
						}
						for _, v := range lyr {
							syl := map[string]string{"BEGIN": "begin", "MIDDLE": "middle", "END": "end"}[v.Syllabic]
							if syl == "" {
								syl = "single"
							}
							num := fmt.Sprint(v.Verse)
							plc := ""
							if v.Where == "above" {
								num = fmt.Sprint(maxVerse + 1)
								plc = ` placement="above"`
							}
							y = append(y, fmt.Sprintf(`<lyric number="%s"%s><syllabic>%s</syllabic><text>%s</text></lyric>`,
								num, plc, syl, escape(v.Text)))
						}
					}
					y = append(y, "</note>")
					if ci == 0 && inPno(k) && e.Lyric != "" && vi == 0 {
						if pt := pedalWordRE.FindStringSubmatch(strings.TrimSpace(e.Lyric)); pt != nil {
							kind := "start"
							if pt[1] != "" {
								kind = "change"
							}
							x = append(x, fmt.Sprintf(`<direction placement="below"><direction-type><pedal type="%s" line="no"/></direction-type></direction>`, kind))
						}
					}
					x = append(x, strings.Join(y, ""))
				}
			}
			for _, d := range dirs {
				x = append(x, d.XML)
			}
			if tot.Cmp(m.Meter) < 0 {
				gap := new(big.Rat).Sub(m.Meter, tot)
				t, dots := noteType(gap)
				hide := false
				if vi > 0 {
					for _, rr := range v1Rests {
						if rr.ev == nil || len(rr.ev.Notes) > 0 {
							continue
						}
						if rr.onset.Cmp(tot) == 0 && rr.ev.Dur.Cmp(gap) == 0 {
							hide = true
							break
						}
					}
				}
				s := "<note"
				if hide {
					s += ` print-object="no"`
				}
				s += fmt.Sprintf("><rest/><duration>%d</duration><voice>%d</voice>", mulIntRat(gap, 4*DIV), vi+1)
				if t != "" {
					s += fmt.Sprintf("<type>%s</type>", t) + strings.Repeat("<dot/>", dots)
				}
				s += "</note>"
				x = append(x, s)
			}
		}
		// right-side barline
		last := no == len(measures)-1
		heavy := m.BarRight == "backward" || (last && (m.BarRight == "" || m.BarRight == "final"))
		double := m.BarRight == "final" && !last
		if heavy || m.EndingStop != nil || double {
			s := "<barline location=\"right\">"
			if heavy {
				s += "<bar-style>light-heavy</bar-style>"
			} else if double {
				s += "<bar-style>light-light</bar-style>"
			}
			if m.EndingStop != nil {
				s += fmt.Sprintf(`<ending number="%v" type="%v"/>`, m.EndingStop[0], m.EndingStop[1])
			}
			if m.BarRight == "backward" {
				s += `<repeat direction="backward"/>`
			}
			s += "</barline>"
			x = append(x, s)
		}
		x = append(x, "</measure>")
		ms.WriteString(strings.Join(x, ""))
	}
	return ms.String()
}
