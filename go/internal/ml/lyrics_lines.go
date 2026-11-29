package ml

import (
	"fmt"
	"sort"
)

// Язык и письменность текста решаются по каждой строке отдельно. Над нотами хора часто стоят
// две-три строки на разных языках (церковнославянский и латинская транслитерация, русский и
// латынь, оригинал и перевод), и прогонять их через одну модель Tesseract нельзя: чужая
// письменность читается омоглифами («Ha ce pe kom» вместо «На се ре ком»).

// lineProbeBoxes — сколько первых слогов строки (подряд, чтобы склеивались слова) читается
// пробными моделями всех письменностей.
const lineProbeBoxes = 10

// scriptStickiness — надбавка письменности прогона: строку переводят на другую письменность
// только при заметном превосходстве, иначе короткая строка с шумом меняла бы язык «на лету».
const scriptStickiness = 0.15

// minSwitchKnown — доля словарных слов, нужная другой письменности, чтобы переопределить письменность прогона.
const minSwitchKnown = 0.6

type lineVerdict struct {
	Script string
	Lang   string
	Note   string // диагностика: оценки письменностей
}

// bestLangOf — язык письменности sc, у которого больше всего слов из words найдено в словаре,
// его доля и доля второго по счёту языка.
func bestLangOf(words []string, sc string) (lang string, frac, second float64) {
	if len(words) == 0 {
		return "", 0, 0
	}
	var langs []string
	for lg, meta := range LyricLangs {
		if meta[1] == sc {
			langs = append(langs, lg)
		}
	}
	sort.Strings(langs)
	for _, lg := range langs {
		top := Top(lg, 10000)
		if len(top) == 0 {
			continue
		}
		cnt := 0
		for _, w := range words {
			if top[w] {
				cnt++
			}
		}
		f := float64(cnt) / float64(len(words))
		switch {
		case f > frac:
			second = frac
			lang, frac = lg, f
		case f > second:
			second = f
		}
	}
	return lang, frac, second
}

// lineScripts — письменности, которые можно пробовать (греческая — только при наличии модели).
func lineScripts() []string {
	scripts := []string{"cyr", "lat"}
	if hasGreekTessdata() {
		scripts = append(scripts, "grc")
	}
	return scripts
}

// decideLineLang выбирает письменность и язык одной строки. prior — письменность прогона
// (первые страницы). Строки короче трёх слогов не проверяются: по ним не определить язык, они
// наследуют письменность и язык прогона.
func decideLineLang(gray *Grid8, L *textLine, boxes []lineBox, lang *LangState, prior string) lineVerdict {
	memory := func(sc string) string {
		if lg := lang.ScriptLang[sc]; lg != "" {
			return lg
		}
		return LyricDefaultLang[sc]
	}
	if len(boxes) < 3 || len(L.Words) < len(boxes) {
		return lineVerdict{Script: prior, Lang: memory(prior), Note: "short"}
	}
	m := len(boxes)
	if m > lineProbeBoxes {
		m = lineProbeBoxes
	}
	sample := boxes[:m]
	words := L.Words[:m]
	var dashes []textWord
	for _, d := range L.Dashes {
		if d.X0 <= words[m-1].X1 {
			dashes = append(dashes, d)
		}
	}

	type outcome struct {
		script string
		score  float64
		known  float64
		conf   float64
		words  []string
	}
	try := func(sc string) outcome {
		texts := ocrBoxes(gray, sample, LyricProbe[sc])
		joined := filterMinLen(joinedWordsOf([]lineTexts{{words, texts, dashes}}), 3)
		_, known, _ := bestLangOf(joined, sc)
		conf := 0.0
		for _, t := range texts {
			conf += t.Conf
		}
		if len(texts) > 0 {
			conf = conf / float64(len(texts)) / 100
		}
		score := known + 0.5*conf
		if sc == prior {
			score += scriptStickiness
		}
		return outcome{sc, score, known, conf, joined}
	}

	best := try(prior)
	note := fmt.Sprintf("%s=%.2f(k=%.2f c=%.2f %q)", prior, best.score, best.known, best.conf, best.words)
	// письменность прогона подтверждена явно — остальные не пробуем (обычный случай, хор
	// на одном языке), чтобы не тратить Tesseract на каждую строку впустую
	if !(best.known >= 0.3 && best.conf >= 0.6) {
		for _, sc := range lineScripts() {
			if sc == prior {
				continue
			}
			o := try(sc)
			note += fmt.Sprintf(" %s=%.2f(k=%.2f c=%.2f %q)", sc, o.score, o.known, o.conf, o.words)
			// смена письменности строки требует словарного подтверждения: у строк из коротких слогов
			// («ра - и - ля») слова короче 3 букв не считаются, и латиница выигрывала по одной уверенности
			// OCR («pa es» вместо «ра ля»)
			if o.score > best.score && o.known >= minSwitchKnown {
				best = o
			}
		}
	}

	sc := best.script
	lg := ""
	switch sc {
	case "cyr":
		// русский / церковнославянский / украинский различаются по тексту всего произведения,
		// а не одной строки: язык кириллицы берётся из памяти прогона, пока не определён
		if lang.ScriptLang[sc] == "" && len(best.words) >= 6 {
			lg = pickLanguage(best.words, sc, false)
		}
	default:
		// латиница: язык строки по словарю (латынь, немецкий, английский) — строки одной
		// письменности тоже бывают на разных языках
		if cand, frac, second := bestLangOf(best.words, sc); len(best.words) >= 4 && frac >= 0.3 && frac-second >= 0.1 {
			lg = cand
		}
	}
	if lg == "" {
		lg = memory(sc)
	} else if lang.ScriptLang[sc] == "" {
		lang.ScriptLang[sc] = lg
	}
	return lineVerdict{Script: sc, Lang: lg, Note: note}
}

// ocrLinesByLanguage читает все строки страницы: строки с одной моделью — одним пакетом
// (OCR параллелится внутри ocrBoxes).
func ocrLinesByLanguage(gray *Grid8, lines []pageLineItem, boxesOf map[*textLine][]lineBox, verdicts map[*textLine]lineVerdict) map[*textLine][]ocrResult {
	type group struct {
		boxes []lineBox
		lines []*textLine
	}
	groups := map[string]*group{}
	var order []string
	for _, it := range lines {
		code := tessCodeFor(verdicts[it.L].Lang)
		g := groups[code]
		if g == nil {
			g = &group{}
			groups[code] = g
			order = append(order, code)
		}
		g.boxes = append(g.boxes, boxesOf[it.L]...)
		g.lines = append(g.lines, it.L)
	}
	out := make(map[*textLine][]ocrResult, len(lines))
	for _, code := range order {
		g := groups[code]
		if len(g.boxes) == 0 {
			for _, L := range g.lines {
				out[L] = nil
			}
			continue
		}
		texts := ocrBoxes(gray, g.boxes, code)
		k := 0
		for _, L := range g.lines {
			n := len(boxesOf[L])
			out[L] = texts[k : k+n]
			k += n
		}
	}
	return out
}

// dominantLang — язык, которому принадлежит больше всего слогов страницы.
func dominantLang(counts map[string]int, fallback string) string {
	best, bestN := "", 0
	var keys []string
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if counts[k] > bestN {
			best, bestN = k, counts[k]
		}
	}
	if best == "" {
		return fallback
	}
	return best
}
