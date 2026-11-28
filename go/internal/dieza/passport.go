package dieza

import (
	"fmt"
	"strings"

	"dieza-omr/internal/knowledge"
	"dieza-omr/internal/ml"
)

// Перенос dieza_ml/passport.py — структурная часть, которая не нуждается в OCR (слово темпа
// из ML-направлений — ml.Tempo в internal/ml/passport_tempo.go; шапка по изображению —
// go/internal/api/passport.go, не трогается, см. его doc-комментарий).
//
// build()/_doc_type()/_mode() в Python читают measures, piano_staves(measures, n) и
// part_layout(measures, n, 'original') — обе уже перенесены в Go как неэкспортированные
// pianoStaves/partLayout (go/internal/dieza/musicxml.go, задача 7/9 плана), так что
// BuildPassport ниже собирает паспорт целиком. DocType и Mode — самодостаточные чистые
// функции build() (_doc_type, _mode), которые BuildPassport вызывает напрямую.

// pcLetter — хроматический класс буквы ноты без учёта знака (C=0 ... B=11).
var pcLetter = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

// pcSafe — приведение к диапазону [0,11): Python % всегда неотрицателен для положительного
// модуля даже при отрицательном делимом (-1 % 12 == 11); Go % сохраняет знак делимого
// (-1 % 12 == -1), так что здесь нужен явный сдвиг.
func pcSafe(v int) int { return ((v % 12) + 12) % 12 }

// pcOfKeyName — dieza_ml/passport.py:_mode._pcl: хроматический класс тоники тональности по
// её названию из clefs_keys.json ('C', 'C#', 'Bb', ...). '#' проверяется по всей строке,
// 'b' — только после первого символа (как в Python: `'b' in name[1:]`, чтобы заглавная 'B'
// самой буквы не спутать со знаком бемоль).
func pcOfKeyName(name string) int {
	if name == "" {
		return 0
	}
	v := pcLetter[name[0]]
	switch {
	case strings.Contains(name, "#"):
		v++
	case len(name) > 1 && strings.Contains(name[1:], "b"):
		v--
	}
	return pcSafe(v)
}

// Mode — dieza_ml/passport.py:_mode: мажор или минор по тому, какая нота звучит ниже всех
// в первом и последнем такте (минорная тоника встречается среди этих нижних нот чаще, чем
// мажорная, при равном числе знаков при ключе). piano принимается для совпадения сигнатуры
// build() и в Python-спецификации не используется внутри _mode.
func Mode(measures []*Measure, fifths *int, piano map[int]bool) *string {
	if fifths == nil || len(measures) == 0 {
		return nil
	}
	major, minor, ok := knowledge.KeyByFifths(*fifths)
	if !ok {
		return nil
	}
	ends := []*Measure{measures[0], measures[len(measures)-1]}
	var lows []int
	for _, m := range ends {
		var notes []Note
		for _, evs := range m.Voices {
			for _, ev := range evs {
				notes = append(notes, ev.Notes...)
			}
		}
		if len(notes) == 0 {
			continue
		}
		best := notes[0]
		bestVal := best.Octave*12 + pcLetter[best.Step[0]] + best.Alter
		for _, n := range notes[1:] {
			v := n.Octave*12 + pcLetter[n.Step[0]] + n.Alter
			if v < bestVal {
				bestVal, best = v, n
			}
		}
		lows = append(lows, pcSafe(pcLetter[best.Step[0]]+best.Alter))
	}
	if len(lows) == 0 {
		return nil
	}
	majorPc, minorPc := pcOfKeyName(major), pcOfKeyName(minor)
	hasMajor, hasMinor := false, false
	for _, v := range lows {
		if v == majorPc {
			hasMajor = true
		}
		if v == minorPc {
			hasMinor = true
		}
	}
	mode := "major"
	if hasMinor && !hasMajor {
		mode = "minor"
	}
	return &mode
}

// orchestralInstruments — dieza_ml/passport.py:_doc_type: инструменты, чьё присутствие (с
// >=6 станами) говорит об оркестровой партитуре, а не о клавире/хоре с инструментальным
// дублёром.
var orchestralInstruments = map[string]bool{
	"violin": true, "flute": true, "oboe": true, "clarinet_bb": true,
	"horn": true, "trumpet_bb": true, "cello": true, "viola": true,
}

// DocType — dieza_ml/passport.py:_doc_type: вид документа по числу станов, наличию
// фортепиано/количеству певческих партий и подписям партий. hasPiano/sung повторяют то,
// как build() вызывает _doc_type: `_doc_type(n, piano, sung if piano else n, labels)` —
// т.е. вызывающая сторона обязана передать sung=n, когда рояля нет (здесь это уже
// заложено в контракт параметра, а не выведено внутри функции, как и в Python).
func DocType(nStaves int, hasPiano bool, sung int, labels map[int]PartLabel) (kind, kindRu string) {
	if hasPiano && sung == 0 {
		return "piano", "фортепиано"
	}
	if hasPiano && sung > 0 {
		if sung == 1 {
			return "song", "песня: голос и фортепиано"
		}
		return "vocal_score", "клавир: голоса и фортепиано"
	}
	if nStaves >= 6 {
		for _, l := range labels {
			if orchestralInstruments[l.Instrument] {
				return "orchestral", "оркестровая партитура"
			}
		}
	}
	if nStaves == 1 {
		return "part", "одна строка (сольная партия или мелодия)"
	}
	if nStaves == 2 {
		return "choir_closed", "хоровая партитура на двух строках"
	}
	return "choir_open", "хоровая партитура"
}

// BuildPassport — dieza_ml/passport.py:build(), вызывается после распознавания первой
// страницы (go/internal/worker/worker.go, processImage). results — срез ml.Result страниц,
// по которым нужно собрать паспорт (сейчас это всегда []*ml.Result{res1} — только первая
// страница прогона, как и задумано паспортом: структурное авторезюме ДО полного
// распознавания). fallbackLang — LangState.Detected на момент вызова (lyrics.DETECTED),
// когда ни на одной переданной странице язык текста ещё не определён.
//
// В отличие от Python build(measures) — измерения строятся здесь же (BuildMeasuresFromPages
// и далее та же цепочка, что RunPages делает для всего прогона, pipeline.go:RunPages), а не
// передаются вызывающей стороной: на уровне паспорта измерения нужны только для этого вызова
// и не должны пересекаться с измерениями полной сборки (которая строит их заново для всех
// страниц в RunPages — повторный проход того же конвейера не меняет res/allResults, только
// читает их).
//
// Возвращает nil, если на странице нет систем (измерения строить не из чего) — тогда
// run.passport не обновляется вызывающей стороной.
func BuildPassport(results []*ml.Result, fallbackLang string) map[string]any {
	if len(results) == 0 {
		return nil
	}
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
	measures, _ := BuildMeasuresFromPages(pages, single, chordal, nil)
	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	AlignRhythm(measures) // порядок как в RunPages
	RepairRhythm(measures)
	if len(measures) == 0 {
		return nil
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

	n := 0
	for _, m := range measures {
		for k := range m.Voices {
			if k[0]+1 > n {
				n = k[0] + 1
			}
		}
	}
	if n == 0 {
		return nil
	}

	labels := PartLabels(pages, maps)
	piano := pianoStaves(measures, n)
	var pianoSet map[int]bool
	sung := n
	if piano != nil {
		pianoSet = map[int]bool{piano[0]: true, piano[1]: true}
		sung = 0
		for k := 0; k < n; k++ {
			if !pianoSet[k] {
				sung++
			}
		}
	}
	kind, kindRu := DocType(n, piano != nil, sung, labels)

	// parts: стандартные имена из part_layout, заменённые на напечатанные на странице,
	// где они читаются (passport.py:build, строки 32-50).
	partsLayout := partLayout(measures, n, "original", singleSet, twoVoiceSet)
	var parts, std []string
	seen := map[string]bool{}
	for _, part := range partsLayout {
		if len(part.Srcs) == 0 {
			continue
		}
		k := part.Srcs[0][0]
		base := part.Name
		pname := part.Name
		if l, ok := labels[k]; ok && !pianoSet[k] && l.Instrument != "piano" && l.Instrument != "organ" && !strings.Contains(pname, ",") {
			if rn := knowledge.RuName(l.Instrument, l.Text); rn != nil {
				pname = *rn
			}
		}
		if pianoSet[k] && seen[pname] {
			continue // два стана рояля — одна партия
		}
		seen[pname] = true
		parts = append(parts, pname)
		std = append(std, base)
	}
	for i, p := range parts {
		firstIdx, count := -1, 0
		for j, q := range parts {
			if q == p {
				count++
				if firstIdx == -1 {
					firstIdx = j
				}
			}
		}
		if count > 1 && i == firstIdx && !strings.Contains(strings.ToLower(p), "соло") {
			if i == 0 && piano != nil {
				parts[i] = p + " соло"
			} else {
				for j := i + 1; j < len(parts); j++ {
					if parts[j] == p {
						parts[j] = std[j]
						break
					}
				}
			}
		}
	}
	given := map[string]bool{}
	for _, p := range parts {
		if !strings.Contains(p, ",") {
			given[p] = true
		}
	}
	for i, p := range parts {
		if !strings.Contains(p, ",") {
			continue
		}
		var keep []string
		for _, v := range strings.Split(p, ", ") {
			if !given[v] {
				keep = append(keep, v)
			}
		}
		if joined := strings.Join(keep, ", "); joined != "" {
			parts[i] = joined
		}
	}

	// хор по его голосам: смешанный (высокие и низкие), женский, мужской (build, 51-58).
	low := strings.ToLower(strings.Join(parts, " "))
	hiV := strings.Contains(low, "сопрано") || strings.Contains(low, "альт") || strings.Contains(low, "дискант")
	loV := strings.Contains(low, "тенор") || strings.Contains(low, "бас") || strings.Contains(low, "баритон")
	var choir string
	switch {
	case hiV && loV:
		choir = "смешанный хор"
	case hiV:
		choir = "женский хор"
	case loV:
		choir = "мужской хор"
	}
	if strings.HasPrefix(kind, "choir") && choir != "" {
		if kind == "choir_open" {
			kindRu = fmt.Sprintf("ноты для хора (%s)", choir)
		} else {
			kindRu = fmt.Sprintf("ноты для хора (%s, на двух строках)", choir)
		}
	} else if kind == "vocal_score" && choir != "" {
		if strings.Contains(low, "соло") {
			kindRu = fmt.Sprintf("клавир: солисты, %s и фортепиано", choir)
		} else {
			kindRu = fmt.Sprintf("клавир: %s и фортепиано", choir)
		}
	}

	// размер и тональность — по первому не затактовому такту (build, 59-69).
	var m0 *Measure
	for _, m := range measures {
		if !m.pickupState() {
			m0 = m
			break
		}
	}
	if m0 == nil {
		m0 = measures[0]
	}
	var meter *string
	if m0 != nil {
		var sig [2]int
		if m0.TimeSig != nil {
			sig = *m0.TimeSig
		} else {
			sig = measureSigKey(m0.Meter)
		}
		s := fmt.Sprintf("%d/%d", sig[0], sig[1])
		meter = &s
	}
	var fifths *int
	if m0 != nil && len(m0.Fifths) > 0 {
		counts := map[int]int{}
		var order []int
		for _, v := range m0.Fifths {
			if _, ok := counts[v]; !ok {
				order = append(order, v)
			}
			counts[v]++
		}
		best := order[0]
		for _, v := range order[1:] {
			if counts[v] > counts[best] {
				best = v
			}
		}
		fifths = &best
	}
	mode := Mode(measures, fifths, pianoSet)

	tempoWord, bpm := ml.Tempo(results)

	var header map[string]any
	if results[0].Header != nil {
		header = results[0].Header
	}

	lang := ""
	for _, r := range results {
		if r.LyricLanguage != "" {
			lang = r.LyricLanguage
			break
		}
	}
	if lang == "" {
		for _, r := range results {
			if r.LyricDetected != "" {
				lang = r.LyricDetected
				break
			}
		}
	}
	if lang == "" {
		lang = fallbackLang
	}

	out := map[string]any{
		"kind":     kind,
		"kind_ru":  kindRu,
		"parts":    parts,
		"meter":    meter,
		"fifths":   fifths,
		"mode":     mode,
		"tempo":    tempoWord,
		"bpm":      bpm,
		"language": lang,
		"title":    header["title"],
		"composer": header["composer"],
		"lyricist": header["lyricist"],
	}
	return out
}
