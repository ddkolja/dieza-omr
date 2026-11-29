package ml

// Перенос dieza_ml/lyrics.py: вспомогательные функции геометрии текстовых строк под/над
// станами (_words/_text_lines/_grow/_line_boxes), очистка/склейка OCR-текста (_clean/
// _joined_words) и упрощённое определение языка/письменности (_script/_pick_language).
//
// Упрощения относительно Python (осознанные, задокументированы в задаче):
//   - _ngram_scores (вероятность языка по триграммам букв для латиницы) не перенесён:
//     models/ngrams.json.gz нет на сервере (проверено владельцем) — latinScriptDefault
//     сразу падает на DEFAULT['lat'] ('lat', как и в Python при отсутствии файла);
//   - бодиалектный повторный OCR строки другим письмом (attach_lyrics:526-554, двухязычные
//     страницы — оригинал + перевод) не перенесён: страница читается один раз языком,
//     выбранным зондом первых строк, как и для изолированного (не смешанного) письма.
//   - греческое письмо (grc/ell) не перенесено: эта функция (детекция письма/языка) ветвится
//     только на 'cyr'/'lat' — редкий случай для хоровых изданий, которые видел этот движок.

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// LangState — состояние определения языка текста ОДНОГО прогона (job), не процесса:
// lyrics.py хранит DETECTED/SCRIPT как module-level globals, которые set_language(reset=True)
// обнуляет перед первой страницей; сервер обрабатывает по многу прогонов параллельно
// (worker pool), так что здесь это явный объект на время одного Assemble/RunPages — создаётся
// заново в worker.go для каждого run и передаётся по указателю через все страницы подряд.
type LangState struct {
	Detected string // "" до первой успешной детекции (lyrics.DETECTED)
	Script   string // "" до первой успешной детекции (lyrics.SCRIPT)
	// Probe — диагностика зонда письменности: по письменности «доля известных слов, средняя
	// уверенность, слова, по которым считалась доля». Только для отладки.
	Probe map[string]string
	// ScriptLang — память прогона: письменность -> язык, найденный по первым строкам этой
	// письменности. Строка другой письменности (кириллица + латинская транслитерация, русский
	// + латынь) получает свою модель Tesseract, а не модель первой страницы.
	ScriptLang map[string]string
}

// LyricLangs — коды языка -> (tesseract-модель, письменность, человекочитаемое имя рус.).
// lyrics.py:LANGS. Полный список сохранён для _tess_code/page_header (шапка пробует
// rus и eng+deu+lat), даже там, где детектор языка текста (упрощённый, см. комментарий
// выше) сам использует только подмножество cyr/lat.
var LyricLangs = map[string][3]string{
	"rus": {"rus", "cyr", "Русский"}, "chu": {"rus", "cyr", "Церковнославянский"},
	"ukr": {"ukr", "cyr", "Украинский"}, "bul": {"bul", "cyr", "Болгарский"},
	"lat": {"lat", "lat", "Латынь"}, "eng": {"eng", "lat", "Английский"},
	"deu": {"deu", "lat", "Немецкий"}, "fra": {"fra", "lat", "Французский"},
	"ita": {"ita", "lat", "Итальянский"}, "spa": {"spa", "lat", "Испанский"},
	"por": {"por", "lat", "Португальский"}, "nld": {"nld", "lat", "Нидерландский"},
	"pol": {"pol", "lat", "Польский"}, "ces": {"ces", "lat", "Чешский"},
	"slk": {"slk", "lat", "Словацкий"}, "slv": {"slv", "lat", "Словенский"},
	"hrv": {"hrv", "lat", "Хорватский"}, "hun": {"hun", "lat", "Венгерский"},
	"ron": {"ron", "lat", "Румынский"}, "fin": {"fin", "lat", "Финский"},
	"est": {"est", "lat", "Эстонский"}, "lav": {"lav", "lat", "Латышский"},
	"lit": {"lit", "lat", "Литовский"}, "swe": {"swe", "lat", "Шведский"},
	"nor": {"nor", "lat", "Норвежский"}, "dan": {"dan", "lat", "Датский"},
	"ell": {"ell", "grc", "Греческий"},
}

// LyricDefaultLang — lyrics.DEFAULT: письменность -> язык по умолчанию, когда детектор не
// уверен.
var LyricDefaultLang = map[string]string{"cyr": "rus", "lat": "lat", "grc": "ell"}

// LyricProbe — lyrics.PROBE: письменность -> составная tesseract-модель для зонда первых
// строк (объединение моделей, которые вместе покрывают буквы языков этой письменности).
var LyricProbe = map[string]string{"cyr": "rus+ukr", "lat": "lat+eng+deu+est+fra", "grc": "ell"}

// tessCodeFor — lyrics._tess_code.
func tessCodeFor(lang string) string {
	if e, ok := LyricLangs[lang]; ok {
		return e[0]
	}
	return lang
}

var scriptCyrRe = regexp.MustCompile(`[а-яёіїєґўѣ]`)
var scriptGrcRe = regexp.MustCompile(`[α-ωάέήίόύώ]`)
var scriptLatRe = regexp.MustCompile(`[a-zà-ÿāēīōūõäöüšžčćđłńśźżőű]`)

// scriptOf — lyrics._script: какой письменности принадлежит text (по численности букв).
func scriptOf(text string) string {
	low := strings.ToLower(text)
	cyr := len(scriptCyrRe.FindAllString(low, -1))
	grc := len(scriptGrcRe.FindAllString(low, -1))
	lat := len(scriptLatRe.FindAllString(low, -1))
	best, bestN := "cyr", cyr
	if lat > bestN {
		best, bestN = "lat", lat
	}
	if grc > bestN {
		best = "grc"
	}
	return best
}

var ukrLettersRe = regexp.MustCompile(`[іїєґ]`)
var bulYerRe = regexp.MustCompile(`[а-я]ъ[а-я]`)

// pickLanguage — lyrics._pick_language (ветка 'cyr' перенесена полностью: украинские буквы,
// болгарский твёрдый знак, церковнославянский/русский по словарю; латиница и греческий —
// DEFAULT[script], т.к. _ngram_scores не перенесён, см. комментарий файла).
func pickLanguage(tokens []string, script string, useDefault bool) string {
	fallback := ""
	if useDefault {
		fallback = LyricDefaultLang[script]
	}
	var toks []string
	for _, t := range tokens {
		if t != "" {
			toks = append(toks, t)
		}
	}
	if len(toks) == 0 {
		return fallback
	}
	if script != "cyr" {
		return fallback // латиница/греческий: без ngrams.json.gz падаем на дефолт
	}
	text := strings.Join(toks, " ")
	ukCount, longCount := 0, 0
	for _, t := range toks {
		if len([]rune(t)) >= 3 {
			longCount++
			if ukrLettersRe.MatchString(t) {
				ukCount++
			}
		}
	}
	if ukCount >= 3 && float64(ukCount) >= 0.15*float64(longCount) {
		return "ukr"
	}
	if !strings.Contains(text, "ы") && len(bulYerRe.FindAllString(text, -1)) >= 2 {
		return "bul"
	}
	chu, rus := Vocab("chu"), Vocab("rus")
	var words []string
	for _, t := range toks {
		if len([]rune(t)) >= 4 {
			words = append(words, t)
		}
	}
	chuOnly, rusOnly := 0, 0
	for _, w := range words {
		_, inChu := chu[w]
		_, inRus := rus[w]
		if inChu && !inRus {
			chuOnly++
		}
		if inRus && !inChu {
			rusOnly++
		}
	}
	if chuOnly >= 2 && chuOnly > rusOnly {
		return "chu"
	}
	if len(words) > 0 {
		return "rus"
	}
	return fallback
}

var dynRe = regexp.MustCompile(`(?i)^[pрfmsz]+\.?$`)

// ------------------------------------------------------------------ _words / _text_lines

// textWord — слово/фрагмент текста в координатах страницы (lyrics.py: [x0,x1,y0,y1]).
type textWord struct{ X0, X1, Y0, Y1 float64 }

func cropBoolRect(g *GridB, y0, x0, y1, x1 int) *GridB {
	y0, x0 = maxI(0, y0), maxI(0, x0)
	y1, x1 = minI(g.H, y1), minI(g.W, x1)
	if y1 <= y0 || x1 <= x0 {
		return NewGridB(0, 0)
	}
	out := NewGridB(x1-x0, y1-y0)
	for y := y0; y < y1; y++ {
		copy(out.Pix[(y-y0)*out.W:(y-y0)*out.W+out.W], g.Pix[y*g.W+x0:y*g.W+x1])
	}
	return out
}

// wordsIn — lyrics._words: кластеры глифов текста в зоне -> слова (координаты страницы).
func wordsIn(T *GridB, y0, y1, x0, x1 int) []textWord {
	if float64(y1-y0) < IL {
		return nil
	}
	sub := cropBoolRect(T, y0, x0, y1, x1)
	cs, _ := Components(sub)
	var filtered []Component
	for _, c := range cs {
		if c.Cnt >= 6 {
			filtered = append(filtered, c)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].X0 < filtered[j].X0 })
	type mutWord struct{ X0, X1, Y0, Y1 float64 }
	var words []*mutWord
	for _, c := range filtered {
		cy0, cx0, cy1, cx1 := float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)
		if cy1-cy0 <= 0.3*IL && 0.3*IL <= cx1-cx0 && cx1-cx0 <= 1.3*IL && cx1-cx0 >= 1.5*(cy1-cy0) {
			words = append(words, &mutWord{cx0, cx1, cy0, cy1})
			continue
		}
		placed := false
		lo := len(words) - 4
		if lo < 0 {
			lo = 0
		}
		for i := len(words) - 1; i >= lo; i-- {
			w := words[i]
			if w.Y1-w.Y0 <= 0.3*IL {
				continue
			}
			if cx0-w.X1 < 0.3*IL && minF(w.Y1, cy1)-maxF(w.Y0, cy0) > -0.1*IL {
				w.X0, w.X1 = minF(w.X0, cx0), maxF(w.X1, cx1)
				w.Y0, w.Y1 = minF(w.Y0, cy0), maxF(w.Y1, cy1)
				placed = true
				break
			}
		}
		if !placed {
			words = append(words, &mutWord{cx0, cx1, cy0, cy1})
		}
	}
	out := make([]textWord, len(words))
	for i, w := range words {
		out[i] = textWord{float64(x0) + w.X0, float64(x0) + w.X1, float64(y0) + w.Y0, float64(y0) + w.Y1}
	}
	return out
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// textLine — lyrics._text_lines: одна строка текста (несколько слов на одной высоте).
type textLine struct {
	Words        []textWord
	Dashes       []textWord
	Cy, Top, Bot float64
	Ya, Yb       float64
	Verse        int
	LowerHasText bool
}

// textLinesOf — lyrics._text_lines: группирует слова в текстовые строки по вертикальной
// позиции; дефисы присоединяются к ближайшей строке.
func textLinesOf(words []textWord) []*textLine {
	var big, small []textWord
	for _, w := range words {
		if w.Y1-w.Y0 > 0.45*IL {
			big = append(big, w)
		} else if w.X1-w.X0 <= 1.3*IL {
			small = append(small, w)
		}
	}
	var lines []*textLine
	overlap := func(w textWord, l *textLine) float64 {
		a, b := maxF(w.Y0, l.Top), minF(w.Y1, l.Bot)
		denom := minF(w.Y1-w.Y0, l.Bot-l.Top)
		if denom < 1 {
			denom = 1
		}
		return (b - a) / denom
	}
	type refInfo struct{ Cy, T, B, Dx float64 }
	ref := func(w textWord, l *textLine) refInfo {
		best := l.Words[0]
		bestD := absf(((best.X0 + best.X1) / 2) - (w.X0+w.X1)/2)
		for _, q := range l.Words[1:] {
			d := absf(((q.X0 + q.X1) / 2) - (w.X0+w.X1)/2)
			if d < bestD {
				best, bestD = q, d
			}
		}
		return refInfo{(best.Y0 + best.Y1) / 2, best.Y0, best.Y1, bestD}
	}
	sortedBig := append([]textWord(nil), big...)
	sort.Slice(sortedBig, func(i, j int) bool { return sortedBig[i].X0 < sortedBig[j].X0 })
	for _, w := range sortedBig {
		type cand struct {
			l *textLine
			r refInfo
		}
		var cands []cand
		for _, l := range lines {
			r := ref(w, l)
			if overlap(w, l) >= 0.5 && absf((w.Y0+w.Y1)/2-r.Cy) < 0.4*minF(w.Y1-w.Y0, r.B-r.T) {
				cands = append(cands, cand{l, r})
			}
		}
		if len(cands) > 0 {
			best := cands[0]
			for _, c := range cands[1:] {
				if c.r.Dx < best.r.Dx {
					best = c
				}
			}
			L := best.l
			L.Words = append(L.Words, w)
			ys := make([]float64, len(L.Words))
			ts := make([]float64, len(L.Words))
			bs := make([]float64, len(L.Words))
			for i, a := range L.Words {
				ys[i] = (a.Y0 + a.Y1) / 2
				ts[i] = a.Y0
				bs[i] = a.Y1
			}
			L.Cy = MedianF(ys)
			L.Top = MedianF(ts)
			L.Bot = MedianF(bs)
		} else {
			lines = append(lines, &textLine{Words: []textWord{w}, Cy: (w.Y0 + w.Y1) / 2, Top: w.Y0, Bot: w.Y1})
		}
	}
	for _, l := range lines {
		ya, yb := l.Words[0].Y0, l.Words[0].Y1
		for _, w := range l.Words[1:] {
			ya, yb = minF(ya, w.Y0), maxF(yb, w.Y1)
		}
		l.Ya, l.Yb = ya, yb
	}
	for _, w := range small {
		cy := (w.Y0 + w.Y1) / 2
		var cands []*textLine
		for _, l := range lines {
			if l.Ya-0.3*IL <= cy && cy <= l.Yb+0.3*IL {
				cands = append(cands, l)
			}
		}
		if len(cands) == 0 {
			continue
		}
		best := cands[0]
		bestKey := [2]float64{float64(-len(best.Words)), absf(best.Cy - cy)}
		for _, c := range cands[1:] {
			k := [2]float64{float64(-len(c.Words)), absf(c.Cy - cy)}
			if k[0] < bestKey[0] || (k[0] == bestKey[0] && k[1] < bestKey[1]) {
				best, bestKey = c, k
			}
		}
		best.Dashes = append(best.Dashes, w)
	}
	var out []*textLine
	for _, l := range lines {
		hs := make([]float64, len(l.Words))
		for i, w := range l.Words {
			hs[i] = w.Y1 - w.Y0
		}
		med := MedianF(hs)
		if med < 1.0*IL {
			continue // штрих у стана (дыхание, конец лиги), не строка текста
		}
		var kept []textWord
		for _, w := range l.Words {
			if w.Y1-w.Y0 >= 0.75*med {
				kept = append(kept, w)
			}
		}
		l.Words = kept
		ya, yb := kept[0].Y0, kept[0].Y1
		for _, w := range kept[1:] {
			ya, yb = minF(ya, w.Y0), maxF(yb, w.Y1)
		}
		l.Ya, l.Yb = ya, yb
		out = append(out, l)
	}
	return mergeSplitRows(out)
}

// ------------------------------------------------------------------ _grow / _line_boxes

// lineBox — подготовленная для OCR рамка слова строки (lyrics.py: (a,b,ya,yb)).
type lineBox struct{ X0, X1, Y0, Y1 int }

// growBox — lyrics._grow: расширяет рамку слова на чернила той же текстовой строки, которые
// сегментация не пометила текстом (первая/последняя буква рядом со штилем, смазанный скан).
// Останавливается на пустом промежутке, соседнем слове или полновысотном штрихе.
func growBox(gray *Grid8, x0, x1, ya, yb float64, line []textWord) (int, int, float64, float64) {
	iya, iyb := int(ya), int(yb)
	if iyb < iya {
		iyb = iya
	}
	if iyb >= gray.H {
		iyb = gray.H - 1
	}
	if iya < 0 {
		iya = 0
	}
	if iya > iyb {
		return int(x0), int(x1), ya, yb
	}
	pad := int(0.3 * IL)
	upRow := maxI(0, iya-pad)
	dnRow := minI(gray.H-1, iyb+pad)
	type span struct{ a, b float64 }
	var others []span
	for _, w := range line {
		if w.X1 < x0 || w.X0 > x1 {
			others = append(others, span{w.X0, w.X1})
		}
	}
	inkCol := func(x int) bool {
		any, cnt := false, 0
		for y := iya; y <= iyb; y++ {
			if gray.At(y, x) < 128 {
				any = true
				cnt++
			}
		}
		if !any {
			return false
		}
		mean := float64(cnt) / float64(iyb-iya+1)
		return mean < 0.85
	}
	ok := func(x int) bool {
		if x < 0 || x >= gray.W {
			return false
		}
		for _, s := range others {
			if s.a-2 <= float64(x) && float64(x) <= s.b+2 {
				return false
			}
		}
		if gray.At(upRow, x) < 128 || gray.At(dnRow, x) < 128 {
			return false
		}
		return inkCol(x)
	}
	a, b := int(x0), int(x1)
	lim := 0.8 * IL
	// left
	x, gap, moved := a-1, 0, 0.0
	for moved < lim {
		if ok(x) {
			gap = 0
			a = x
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
		x--
		moved++
	}
	// right
	x, gap, moved = b+1, 0, 0.0
	for moved < lim {
		if ok(x) {
			gap = 0
			b = x
		} else {
			gap++
			if gap > 2 {
				break
			}
		}
		x++
		moved++
	}
	return a, b, ya, yb
}

// lineBoxesOf — lyrics._line_boxes: рамки слов строки для OCR, с поправкой на наклон
// сканирования (линейная регрессия базовой линии по x).
func lineBoxesOf(gray *Grid8, L *textLine) []lineBox {
	hs := make([]float64, len(L.Words))
	for i, w := range L.Words {
		hs[i] = w.Y1 - w.Y0
	}
	spanMed := MedianF(hs)
	xs := make([]float64, len(L.Words))
	ys := make([]float64, len(L.Words))
	for i, w := range L.Words {
		xs[i] = (w.X0 + w.X1) / 2
		ys[i] = w.Y1
	}
	ptp := 0.0
	if len(xs) > 0 {
		mn, mx := xs[0], xs[0]
		for _, v := range xs {
			mn, mx = minF(mn, v), maxF(mx, v)
		}
		ptp = mx - mn
	}
	tilted := false
	if len(L.Words) >= 4 && ptp > 0 {
		a, _ := LinFit(xs, ys)
		tilted = absf(a)*ptp > 0.35*spanMed
	}
	local := func(w textWord) (float64, float64) {
		if !tilted {
			return L.Ya, L.Yb
		}
		var near []textWord
		for _, q := range L.Words {
			if absf((q.X0+q.X1)/2-(w.X0+w.X1)/2) < 8*IL {
				near = append(near, q)
			}
		}
		if len(near) == 0 {
			near = []textWord{w}
		}
		ya, yb := near[0].Y0, near[0].Y1
		for _, q := range near[1:] {
			ya, yb = minF(ya, q.Y0), maxF(yb, q.Y1)
		}
		if yb-ya < spanMed {
			c := (ya + yb) / 2
			ya, yb = minF(ya, c-spanMed/2), maxF(yb, c+spanMed/2)
		}
		ya, yb = maxF(ya, L.Ya), minF(yb, L.Yb)
		return ya, yb
	}
	out := make([]lineBox, len(L.Words))
	for i, w := range L.Words {
		ya, yb := local(w)
		a, b, ya2, yb2 := growBox(gray, w.X0, w.X1, ya, yb, L.Words)
		out[i] = lineBox{a, b, int(ya2), int(yb2)}
	}
	return out
}

// ------------------------------------------------------------------ _joined_words / _clean

var nonWordDigitRe = regexp.MustCompile(`[^\p{L}\p{N}_]|[\d_]`)

// cleanOCRText — lyrics._clean: оставляет буквы любого алфавита (с диакритикой) и базовую
// пунктуацию, выкидывает подчёркивания/тире/цифры.
func cleanOCRText(t string) string {
	t = strings.ReplaceAll(t, "_", "")
	t = strings.ReplaceAll(t, "—", "")
	t = strings.ReplaceAll(t, "–", "")
	var sb strings.Builder
	for _, r := range t {
		switch {
		case r == ',' || r == '.' || r == ';' || r == ':' || r == '!' || r == '?' || r == '\'' || r == '’' || r == ' ':
			sb.WriteRune(r)
		case unicode.IsLetter(r) || unicode.Is(unicode.Mn, r):
			sb.WriteRune(r)
		}
	}
	return strings.TrimSpace(sb.String())
}

var cleanWordRe = regexp.MustCompile(`[^\p{L}\p{N}_]|\d|_`)

// joinedWords — lyrics._joined_words: целые слова страницы (слоги соединены по печатным
// дефисам между ними). lines — (words, texts[(text,conf)], dashes) по каждой строке.
func joinedWords(linesTexts []struct {
	Words  []textWord
	Texts  []ocrResult
	Dashes []textWord
}) []string {
	var out []string
	for _, lt := range linesTexts {
		cur := ""
		var prevX1 *float64
		n := minI(len(lt.Words), len(lt.Texts))
		for i := 0; i < n; i++ {
			w, txt := lt.Words[i], lt.Texts[i].Text
			t := strings.ToLower(cleanWordRe.ReplaceAllString(txt, ""))
			if t == "" {
				continue
			}
			joinDash := false
			if cur != "" && prevX1 != nil {
				for _, d := range lt.Dashes {
					if *prevX1-2 <= d.X0 && d.X0 <= w.X0+2 {
						joinDash = true
						break
					}
				}
			}
			if joinDash {
				cur += t
			} else {
				if cur != "" {
					out = append(out, cur)
				}
				cur = t
			}
			x1 := w.X1
			prevX1 = &x1
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

// ocrResult — (text, confidence), как tsvWord-результат одного бокса (lyrics._ocr).
type ocrResult struct {
	Text string
	Conf float64
}

// mergeSplitRows склеивает «две строки», которые на самом деле одна напечатанная: центры по высоте
// различаются меньше 0.6 интервала, а слова чередуются по горизонтали и не перекрываются. Без этого
// строка слогов делилась на два куплета, и у второго рисовались тире до конца системы.
func mergeSplitRows(lines []*textLine) []*textLine {
	overlapsX := func(a, b *textLine) bool {
		for _, w := range a.Words {
			for _, q := range b.Words {
				if w.X0 < q.X1 && q.X0 < w.X1 {
					return true
				}
			}
		}
		return false
	}
	for i := 0; i < len(lines); i++ {
		for j := i + 1; j < len(lines); j++ {
			a, b := lines[i], lines[j]
			if absf(a.Cy-b.Cy) >= 0.6*IL || overlapsX(a, b) {
				continue
			}
			a.Words = append(a.Words, b.Words...)
			a.Dashes = append(a.Dashes, b.Dashes...)
			sort.Slice(a.Words, func(x, y int) bool { return a.Words[x].X0 < a.Words[y].X0 })
			ys := make([]float64, len(a.Words))
			ts := make([]float64, len(a.Words))
			bs := make([]float64, len(a.Words))
			ya, yb := a.Words[0].Y0, a.Words[0].Y1
			for k, w := range a.Words {
				ys[k], ts[k], bs[k] = (w.Y0+w.Y1)/2, w.Y0, w.Y1
				ya, yb = minF(ya, w.Y0), maxF(yb, w.Y1)
			}
			a.Cy, a.Top, a.Bot, a.Ya, a.Yb = MedianF(ys), MedianF(ts), MedianF(bs), ya, yb
			lines = append(lines[:j], lines[j+1:]...)
			j--
		}
	}
	return lines
}
