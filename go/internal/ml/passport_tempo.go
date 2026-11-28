package ml

import (
	"regexp"
	"sort"
	"strconv"

	"dieza-omr/internal/knowledge"
)

// Перенос dieza_ml/passport.py:_tempo — слово темпа, напечатанное в начале первой
// страницы над первым станом первой системы (Andante, Moderato, Медленно ...), и его
// обычный темп в уд/мин по базе знаний (knowledge.TempoBPM). Остальная часть passport.py
// (build/_doc_type/_mode) живёт в internal/dieza (ей нужны типы Measure/PartLabel из
// пакета dieza) — см. go/internal/dieza/passport.go.
var tempoWordsTagRe = regexp.MustCompile(`<words[^>]*>([^<]+)</words>`)
var tempoPerMinuteRe = regexp.MustCompile(`<per-minute>(\d+)</per-minute>`)

// Tempo — dieza_ml/passport.py:_tempo(results). results — срез страниц, как в остальном
// ML-конвейере (ml.Result); используется только первая страница (Python: `results[:1]`,
// темп печатается один раз, в начале всей партитуры).
func Tempo(results []*Result) (word string, bpm *int) {
	if len(results) == 0 {
		return "", nil
	}
	r := results[0]
	if len(r.Systems) == 0 || len(r.Systems[0]) == 0 {
		return "", nil
	}
	top := r.Systems[0][0]
	third := float64(top.Left) + float64(top.Right-top.Left)/3
	lst := r.Directions[top.ID]
	cand := make([]Direction, 0, len(lst))
	for _, d := range lst {
		if d.X < third {
			cand = append(cand, d)
		}
	}
	sort.SliceStable(cand, func(i, j int) bool { return cand[i].X < cand[j].X })
	for _, d := range cand {
		m := tempoWordsTagRe.FindStringSubmatch(d.XML)
		if m == nil {
			continue
		}
		e := knowledge.TermEntry(m[1])
		if e != nil && e.Cat == "tempo" {
			// Напечатанное число (♩ = 63) важнее среднего значения из словаря.
			if pm := tempoPerMinuteRe.FindStringSubmatch(d.XML); pm != nil {
				n, _ := strconv.Atoi(pm[1])
				return m[1], &n
			}
			return m[1], knowledge.TempoBPM(e)
		}
	}
	return "", nil
}
