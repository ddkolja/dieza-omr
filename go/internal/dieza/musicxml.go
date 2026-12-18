// Package dieza — точный перенос app/dieza_engine/score.py: сборка партитуры и
// экспорт MusicXML. Логика скопирована строка в строку, имена повторяют Python.
package dieza

import (
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
)

// ------------------------------------------------------------------ export

func ExportMusicXML(measures []*Measure, path, title string, choir bool, singleStaves, twoVoiceStaves map[int]bool, header *Header, layout string) error {
	if header == nil {
		header = &Header{}
	}
	if title == "" {
		title = "Score"
	}
	if header.Title != "" {
		title = header.Title
	}
	staffCount := 0
	for _, m := range measures {
		for k := range m.Voices {
			if k[0]+1 > staffCount {
				staffCount = k[0] + 1
			}
		}
	}
	if singleStaves == nil {
		singleStaves = map[int]bool{}
	}
	if twoVoiceStaves == nil {
		twoVoiceStaves = map[int]bool{}
	}
	names := partLayout(measures, staffCount, layout, singleStaves, twoVoiceStaves)
	// part labels from knowledge base — см. Go-версию knowledge при переносе K.ru_name.
	if len(header.PartLabels) > 0 && layout == "original" {
		// labels применяются после переноса dieza_ml.knowledge; оставляем имена как есть.
	}
	if len(header.PartNames) > 0 && layout == "original" {
		pno := pianoStaves(measures, staffCount)
		i := 0
		pianoDone := false
		for x := range names {
			k := names[x].Srcs[0][0]
			inPno := pno != nil && (k == pno[0] || k == pno[1])
			if inPno {
				if !pianoDone && i < len(header.PartNames) {
					i++
				}
				pianoDone = true
				continue
			}
			if i < len(header.PartNames) {
				names[x].Name = header.PartNames[i]
				i++
			}
		}
	}
	maxVerse := 1
	for _, m := range measures {
		for _, evs := range m.Voices {
			for _, e := range evs {
				for _, v := range e.Lyrics {
					if v.Where == "below" && v.Verse > maxVerse {
						maxVerse = v.Verse
					}
				}
			}
		}
	}
	piano := pianoStaves(measures, staffCount)
	inPno := func(k int) bool { return piano != nil && (k == piano[0] || k == piano[1]) }
	fullPages := map[int]bool{}
	for _, m := range measures {
		fullPages[m.Sheet] = true
	}
	for _, m := range measures {
		seen := map[int]bool{}
		for k := range m.Voices {
			seen[k[0]] = true
		}
		if len(seen) < staffCount {
			delete(fullPages, m.Sheet)
		}
	}

	var xmlParts []struct {
		Pid, Name, Body string
	}
	firstPartID := ""
	if len(names) > 0 {
		firstPartID = names[0].ID
	}
	for _, part := range names {
		xmlParts = append(xmlParts, struct{ Pid, Name, Body string }{part.ID, part.Name, exportPartBody(part, measures, firstPartID, header, fullPages, twoVoiceStaves, maxVerse, inPno)})
	}
	if piano != nil && len(xmlParts) >= 2 {
		var ia, ib = -1, -1
		for i := range xmlParts {
			for _, p := range names {
				if p.ID == xmlParts[i].Pid && len(p.Srcs) > 0 {
					if p.Srcs[0][0] == piano[0] {
						ia = i
					}
					if p.Srcs[0][0] == piano[1] {
						ib = i
					}
				}
			}
		}
		if ia >= 0 && ib >= 0 {
			a, b := xmlParts[ia], xmlParts[ib]
			merged := struct{ Pid, Name, Body string }{a.Pid, "Фортепиано", mergeGrandStaff(a.Body, b.Body)}
			var out []struct{ Pid, Name, Body string }
			for i := range xmlParts {
				if i == ib {
					continue
				}
				if i == ia {
					out = append(out, merged)
				} else {
					out = append(out, xmlParts[i])
				}
			}
			xmlParts = out
		}
	}
	pl := strings.Builder{}
	for i, p := range xmlParts {
		pl.WriteString(scorePart(i, p.Pid, p.Name))
	}
	body := strings.Builder{}
	for _, p := range xmlParts {
		body.WriteString(fmt.Sprintf("<part id=\"%s\">%s</part>", p.Pid, p.Body))
	}

	// identification присутствует всегда (как в Python, даже пустой)
	id := "<identification>" + tagIf("composer", header.Composer) + tagIf("lyricist", header.Lyricist) +
		"</identification>"
	movTitle := ""
	if header.Subtitle != "" {
		movTitle = "<movement-title>" + escape(header.Subtitle) + "</movement-title>"
	}
	xml := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">` + "\n" +
		`<score-partwise version="3.1"><work><work-title>` + escape(title) + "</work-title></work>" + movTitle + id +
		defaultsAndCredits(header, title) + "<part-list>" + pl.String() + "</part-list>" + body.String() + "</score-partwise>"
	return os.WriteFile(path, []byte(xml), 0644)
}

func tagIf(t, v string) string {
	if v == "" {
		return ""
	}
	return fmt.Sprintf(`<creator type="%s">%s</creator>`, t, escape(v))
}

func noteHeight(n Note) int {
	steps := map[string]int{"C": 0, "D": 1, "E": 2, "F": 3, "G": 4, "A": 5, "B": 6}
	return n.Octave*7 + steps[n.Step]
}

func sameStaffCount(srcs [][2]int) int {
	seen := map[int]bool{}
	for _, s := range srcs {
		seen[s[0]] = true
	}
	return len(seen)
}

// mulIntRat — int(dur * v) как в score.py (`int(e.dur * DIV * 4)` и т.п.): Python берёт
// Fraction и усекает к нулю ТОЧНО, без перехода через float. Раньше здесь шли через
// big.Rat.Float64(), что для рациональных значений с числителем/знаменателем за пределами
// 53-битной мантиссы округляется до соседнего float64 и может увести int() на единицу —
// усекаем числитель/знаменатель уже приведённой дроби целочисленным делением, как Python.
func mulIntRat(r F, v int64) int {
	p := new(big.Rat).Mul(r, RF(v))
	q := new(big.Int).Quo(p.Num(), p.Denom())
	return int(q.Int64())
}

func ratFloat(r F) float64 {
	f, _ := r.Float64()
	return f
}

var CLEF_XML = map[string]string{
	"TREBLE":  "<clef><sign>G</sign><line>2</line></clef>",
	"BASS":    "<clef><sign>F</sign><line>4</line></clef>",
	"TREBLE8": "<clef><sign>G</sign><line>2</line><clef-octave-change>-1</clef-octave-change></clef>",
	"TENOR8":  "<clef><sign>G</sign><line>2</line><clef-octave-change>-1</clef-octave-change></clef>",
}

// creditFontPt — кегль строки шапки в пунктах по высоте её рамки на скане (в интерлайнах).
// Высота рамки у строк с выносными элементами (р, у, д, б, ...) примерно равна кеглю, у строк
// из заглавных и «круглых» строчных (Сосна) — только высоте заглавной (≈0.7 кегля). Один
// интерлайн печатного листа соответствует ≈4.0 пт кегля. Проверено на «Сосне»: заголовок
// получается ≈18.9 пт, авторы ≈9.6 пт (в печати Sibelius 18.9 и 9.45). Множитель
// OMR_CREDIT_FONT_SCALE (по умолчанию 1) позволяет уменьшить или увеличить шапку целиком.
func creditFontPt(text string, sizeSp float64, bold bool) int {
	em := sizeSp
	if !strings.ContainsAny(text, "рузфдбщцйpqgjydbhklft") {
		em = sizeSp / 0.7
	} else if bold {
		// жирная строка с заглавной и выносным элементом («Ныне отпущаеши», «муз. П. Чеснокова»):
		// рамка = заглавная + выносной ≈ 0.88 кегля, а не весь кегль (замер по листу: заглавная Н 64 px при
		// рамке строки 85 px на 300 dpi). Нежирные авторы «Сосны» остаются как были.
		em = sizeSp / 0.88
	}
	pt := em * 4.0 * creditFontScale()
	// score.py:420 — round() = банковское округление (round-half-to-even), не "+0.5".
	n := roundInt(pt)
	if n < 6 {
		n = 6
	}
	return n
}

func creditFontScale() float64 {
	if s := os.Getenv("OMR_CREDIT_FONT_SCALE"); s != "" {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0.2 && v < 5 {
			return v
		}
	}
	return 1
}
