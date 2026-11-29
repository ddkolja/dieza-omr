package ml

// Перенос dieza_ml/lyrics.py:attach_lyrics — главная функция: находит текстовые строки
// под/над станами, читает их через tesseract (сабпроцесс, как в Python — не переписывает
// OCR-движок) и привязывает слоги к колонкам нот (Columns/SplitWide/AlignSyllables —
// lyrics.go, перенесены раньше). Упрощения относительно Python задокументированы в
// lyrics_ocr.go (детекция языка) — здесь только геометрия/OCR/привязка к аккордам.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// pageLineItem — одна строка текста страницы, уже привязанная к стану/позиции (lyrics.py:
// элемент page_lines — (staff, 'above'|'below', line_dict)). System — система, которой
// принадлежит St (нужна и для k_ = индекс стана в системе, и для сборки аккордов соседних
// станов).
type pageLineItem struct {
	St     *MLStaff
	Where  string
	L      *textLine
	System []*MLStaff
}

// lineTexts — (words, OCR-результаты, дефисы) одной строки — вход joinedWords.
type lineTexts struct {
	Words  []textWord
	Texts  []ocrResult
	Dashes []textWord
}

func hasGreekTessdata() bool {
	dir := tessdataDir()
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "ell.traineddata"))
	return err == nil
}

// ocrBoxes — lyrics._ocr: OCR каждой рамки по отдельности (режим одного слова), параллельно.
// f всегда 1.0 в текущем Go-конвейере (см. комментарий в начале marks.go) — упрощённый cut.
func ocrBoxes(gray *Grid8, boxes []lineBox, lang string) []ocrResult {
	pad := int(0.15 * IL)
	return parallelMap(boxes, func(b lineBox) ocrResult {
		ya, yb := b.Y0-4, b.Y1+4+1
		xa, xb := b.X0-pad, b.X1+pad+1
		pix, w, h := cropGrayPix(gray, ya, xa, yb, xb)
		if w == 0 || h == 0 {
			return ocrResult{}
		}
		text, conf := ocrOne(pix, w, h, lang)
		text = recoverYo(gray, b, text, lang)
		return ocrResult{text, conf}
	})
}

func filterMinLen(words []string, n int) []string {
	var out []string
	for _, w := range words {
		if len([]rune(w)) >= n {
			out = append(out, w)
		}
	}
	return out
}

func syllabicOf(dashBefore, dashAfter bool) string {
	switch {
	case !dashBefore && !dashAfter:
		return "SINGLE"
	case !dashBefore && dashAfter:
		return "BEGIN"
	case dashBefore && dashAfter:
		return "MIDDLE"
	default:
		return "END"
	}
}

// lyricCase — регистр слога. Для латиницы сохранён прежний геометрический признак капители
// (tallTop — верх рамки в верхней четверти строки): первая буква заглавная, остальные
// строчные, иначе всё строчное.
//
// Для кириллицы форма букв не отличает заглавную от строчной у с/С, о/О, у/У, к/К, я/Я и
// др. — различается только размер, поэтому ответ распознавателя о регистре ненадёжен.
// Решает высота: заглавная буква выше строчных (x-height) на ~0.3 интерлайна и более, а
// верх рамки сравнивается с МЕДИАНОЙ верха слогов строки (минимум по строке, как в старом
// правиле, зависит от единичных выбросов). raise — на сколько верх рамки слога выше
// медианы. Исключение — слоги с б, ф, ё, й: у них верх поднят и у строчных (выносной
// элемент, диакритика), высота ничего не доказывает; там регистр берётся у распознавателя,
// потому что Б/б, Ф/ф, Ё/ё, Й/й различаются формой. Остальные буквы слога — строчные.
func lyricCase(txt string, tallTop bool, raise float64) string {
	if scriptOf(txt) != "cyr" {
		if tallTop {
			return upperFirstLower(txt)
		}
		return strings.ToLower(txt)
	}
	rs := []rune(txt)
	i := 0
	for i < len(rs) && !unicode.IsLetter(rs[i]) {
		i++
	}
	if i == len(rs) {
		return txt
	}
	var capital bool
	if strings.ContainsAny(strings.ToLower(txt), "бфёй") {
		capital = unicode.IsUpper(rs[i])
	} else {
		capital = raise >= 0.3*IL
	}
	low := strings.ToLower(string(rs[i+1:]))
	first := string(rs[i])
	if capital {
		first = strings.ToUpper(first)
	} else {
		first = strings.ToLower(first)
	}
	return string(rs[:i]) + first + low
}

// upperFirstLower — первая буква в верхнем регистре, остальные в нижнем (lyrics.py: `txt[0] +
// txt[1:].lower()`, геометрический признак капители по высоте над базовой линией строки).
func upperFirstLower(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + strings.ToLower(string(r[1:]))
}

var (
	hasLetterRe   = regexp.MustCompile(`[A-Za-zÀ-žА-Яа-яЁё]`)
	hasVowelOrSVK = regexp.MustCompile(`[aeiouyAEIOUYà-ÿÀ-ßāēīōūõäöüаеёиоуыэюяАЕЁИОУЫЭЮЯ]`)
	svkOnlyRe     = regexp.MustCompile(`^[свкСВК][,.;:!?]?$`)
	endPunctRe    = regexp.MustCompile(`[,.;:!?]$`)
)

// AttachLyrics — lyrics.attach_lyrics(gray, cls, res, orig=gray, f=1.0 в текущем Go-
// конвейере — см. комментарий marks.go о причине). lang — состояние детекции языка ОДНОГО
// прогона (один *LangState на job, создаётся вызывающим кодом перед первой страницей — см.
// LangState).
func AttachLyrics(gray, cls *Grid8, res *Result, lang *LangState) {
	if lang == nil {
		lang = &LangState{}
	}
	T := Isin(cls, []uint8{ClassText})
	var pageLines []pageLineItem
	for si, system := range res.Systems {
		var nxtSys float64
		if si+1 < len(res.Systems) {
			s2 := res.Systems[si+1][0]
			nxtSys = s2.LineY(0, float64(s2.Left+s2.Right)/2)
		} else {
			nxtSys = float64(T.H)
		}
		bounds := make([][2]float64, len(system))
		minLeft, maxRight := system[0].Left, system[0].Right
		for k, st := range system {
			xm := float64(st.Left+st.Right) / 2
			bounds[k] = [2]float64{st.LineY(0, xm), st.LineY(4, xm)}
			if st.Left < minLeft {
				minLeft = st.Left
			}
			if st.Right > maxRight {
				maxRight = st.Right
			}
		}
		x0 := maxI(0, int(float64(minLeft)-IL))
		x1 := minI(T.W, int(float64(maxRight)+IL))
		lastLim := func(bot float64) float64 {
			if nxtSys-bot > 9*IL {
				v := bot + 12*IL
				if nxtSys-2.5*IL < v {
					v = nxtSys - 2.5*IL
				}
				return v
			}
			return bot + 7*IL
		}
		gaps := make([][]*textLine, len(system))
		for k := range system {
			bot := bounds[k][1]
			var nxt float64
			if k+1 < len(system) {
				nxt = bounds[k+1][0]
			} else {
				nxt = lastLim(bot)
			}
			gaps[k] = textLinesOf(wordsIn(T, int(bot+0.6*IL), int(nxt-0.6*IL), x0, x1))
		}
		var lines []pageLineItem
		for k, st := range system {
			bot := bounds[k][1]
			var nxt float64
			if k+1 < len(system) {
				nxt = bounds[k+1][0]
			} else {
				nxt = lastLim(bot)
			}
			gap := gaps[k]
			first, haveFirst := 0.0, false
			for _, L := range gap {
				if !haveFirst || L.Cy < first {
					first, haveFirst = L.Cy, true
				}
			}
			lowerHasText := false
			if k+1 < len(system) {
				next3, here3 := 0, 0
				for _, L := range gaps[k+1] {
					if len(L.Words) >= 3 {
						next3++
					}
				}
				for _, L := range gap {
					if len(L.Words) >= 3 {
						here3++
					}
				}
				lowerHasText = next3 > 0 && here3 == 2
			}
			for _, L := range gap {
				mid := L.Cy
				L.LowerHasText = lowerHasText
				if k+1 < len(system) && lowerHasText && len(gap) >= 2 && haveFirst && mid != first &&
					(nxt-mid) < (mid-bot)*0.85 {
					lines = append(lines, pageLineItem{system[k+1], "above", L, system})
				} else {
					lines = append(lines, pageLineItem{st, "below", L, system})
				}
			}
		}
		topWords := 0
		for _, it := range lines {
			if len(it.L.Words) > topWords {
				topWords = len(it.L.Words)
			}
		}
		for _, stRef := range system {
			var below []*textLine
			for _, it := range lines {
				if it.St == stRef && it.Where == "below" {
					below = append(below, it.L)
				}
			}
			sort.Slice(below, func(i, j int) bool { return below[i].Cy < below[j].Cy })
			v := 0
			for _, L := range below {
				if len(L.Words) >= 3 || float64(len(L.Words)) >= 0.4*float64(topWords) {
					v++
					L.Verse = v
					if os.Getenv("DIEZA_DEBUG") == "7" {
						fmt.Printf("verse-line staff=%d cy=%.0f words=%d dashes=%d verse=%d\n", stRef.ID, L.Cy, len(L.Words), len(L.Dashes), v)
					}
				} else {
					L.Verse = 99
				}
			}
		}
		pageLines = append(pageLines, lines...)
	}

	// OCR всех строк страницы сразу: сначала письменность, затем язык склеенных слов.
	boxesOf := map[*textLine][]lineBox{}
	var allBoxes []lineBox
	for _, it := range pageLines {
		sort.Slice(it.L.Words, func(i, j int) bool { return it.L.Words[i].X0 < it.L.Words[j].X0 })
		b := lineBoxesOf(gray, it.L)
		boxesOf[it.L] = b
		allBoxes = append(allBoxes, b...)
	}

	if lang.Detected == "" && lang.Script == "" && len(allBoxes) >= 4 {
		var probeLines []pageLineItem
		n := 0
		for _, it := range pageLines {
			probeLines = append(probeLines, it)
			n += len(boxesOf[it.L])
			if n >= 60 {
				break
			}
		}
		var pboxes []lineBox
		for _, it := range probeLines {
			pboxes = append(pboxes, boxesOf[it.L]...)
		}
		scripts := []string{"cyr", "lat"}
		if hasGreekTessdata() {
			scripts = append(scripts, "grc")
		}
		bestScore, bestScript := -1.0, ""
		var bestPerLine []lineTexts
		for _, sc := range scripts {
			textsP := ocrBoxes(gray, pboxes, LyricProbe[sc])
			k := 0
			var perLine []lineTexts
			for _, it := range probeLines {
				m := len(boxesOf[it.L])
				perLine = append(perLine, lineTexts{it.L.Words, textsP[k : k+m], it.L.Dashes})
				k += m
			}
			words := filterMinLen(joinedWordsOf(perLine), 3)
			known := 0.0
			if len(words) > 0 {
				for lg, meta := range LyricLangs {
					if meta[1] != sc {
						continue
					}
					top := Top(lg, 10000)
					cnt := 0
					for _, w := range words {
						if top[w] {
							cnt++
						}
					}
					frac := float64(cnt) / float64(len(words))
					if frac > known {
						known = frac
					}
				}
			}
			conf := 0.0
			if len(textsP) > 0 {
				sum := 0.0
				for _, t := range textsP {
					sum += t.Conf
				}
				conf = sum / float64(len(textsP)) / 100
			}
			score := known + 0.5*conf
			if lang.Probe == nil {
				lang.Probe = map[string]string{}
			}
			lang.Probe[sc] = fmt.Sprintf("known=%.2f conf=%.2f words=%q", known, conf, words)
			if score > bestScore {
				bestScore, bestScript, bestPerLine = score, sc, perLine
			}
		}
		lang.Script = bestScript
		lang.Detected = pickLanguage(joinedWordsOf(bestPerLine), lang.Script, true)
	}
	fallbackScript := lang.Script
	if fallbackScript == "" {
		fallbackScript = "cyr"
	}
	langNow := lang.Detected
	if langNow == "" {
		langNow = LyricDefaultLang[fallbackScript]
	}
	if lang.ScriptLang == nil {
		lang.ScriptLang = map[string]string{}
	}
	if _, ok := lang.ScriptLang[fallbackScript]; !ok {
		lang.ScriptLang[fallbackScript] = langNow
	}
	// язык и письменность решаются по каждой строке: на одной странице над нотами могут стоять
	// строки на разных языках (кириллица и латинская транслитерация, русский и латынь), и
	// каждая должна читаться своей моделью, а не моделью первой страницы.
	verdicts := make(map[*textLine]lineVerdict, len(pageLines))
	for i, it := range pageLines {
		v := decideLineLang(gray, it.L, boxesOf[it.L], lang, fallbackScript)
		verdicts[it.L] = v
		if os.Getenv("DIEZA_DEBUG") == "7" {
			fmt.Printf("lyric-line %d boxes=%d script=%s lang=%s %s\n", i, len(boxesOf[it.L]), v.Script, v.Lang, v.Note)
		}
		if v.Script != fallbackScript || v.Lang != langNow {
			if lang.Probe == nil {
				lang.Probe = map[string]string{}
			}
			lang.Probe[fmt.Sprintf("line%d", i)] = fmt.Sprintf("script=%s lang=%s %s", v.Script, v.Lang, v.Note)
		}
	}
	textsOf := ocrLinesByLanguage(gray, pageLines, boxesOf, verdicts)
	if res.LyricLangs == nil {
		res.LyricLangs = map[string]int{}
	}
	pageLang := map[string]int{}
	for _, it := range pageLines {
		n := len(boxesOf[it.L])
		res.LyricLangs[verdicts[it.L].Lang] += n
		pageLang[verdicts[it.L].Lang] += n
	}

	for _, it := range pageLines {
		st, where, L, system := it.St, it.Where, it.L, it.System
		boxes := boxesOf[L]
		texts := textsOf[L]
		var joined strings.Builder
		for _, t := range texts {
			joined.WriteString(t.Text)
			joined.WriteByte(' ')
		}
		if matchTerm(strings.TrimSpace(joined.String())) != "" && len(boxes) <= 4 {
			continue // обозначение темпа/динамики (cresc., rit. ...), попавшее в зону текста
		}
		type seqEntry struct {
			x    float64
			dash bool
			text string
			w    textWord
		}
		var seq []seqEntry
		capTop := L.Words[0].Y0
		for _, w := range L.Words {
			if w.Y0 < capTop {
				capTop = w.Y0
			}
		}
		bs := make([]float64, len(L.Words))
		for i, w := range L.Words {
			bs[i] = w.Y1
		}
		base := MedianF(bs)
		tops := make([]float64, len(L.Words))
		for i, w := range L.Words {
			tops[i] = w.Y0
		}
		medTop := MedianF(tops)
		n := minI(len(L.Words), len(texts))
		for i := 0; i < n; i++ {
			w := L.Words[i]
			txt, conf := texts[i].Text, texts[i].Conf
			if looksLikeDynamicWord(gray, w) {
				continue // «mf», «p» и т. п. между текстом и нотами: это динамика, её читает FindMarks, а не слог
			}
			txt = cleanOCRText(txt)
			if txt != "" {
				txt = lyricCase(txt, w.Y0 <= capTop+0.25*(base-capTop), medTop-w.Y0)
			}
			// каждый певческий слог содержит гласную; одиночная согласная — динамический
			// знак или шум, прочитанный как текст (lyrics.py:572-574).
			if txt == "" || dynRe.MatchString(txt) || !hasLetterRe.MatchString(txt) || conf < 25 ||
				!(hasVowelOrSVK.MatchString(txt) || svkOnlyRe.MatchString(txt)) {
				continue
			}
			seq = append(seq, seqEntry{x: w.X0, text: txt, w: w})
			res.TextBoxes = append(res.TextBoxes, [4]float64{w.X0, w.X1, w.Y0, w.Y1})
		}
		for _, d := range L.Dashes {
			seq = append(seq, seqEntry{x: d.X0, dash: true})
		}
		sort.Slice(seq, func(i, j int) bool { return seq[i].x < seq[j].x })
		var sylls []Syllable
		for i, s := range seq {
			if s.dash {
				continue
			}
			dashBefore := i > 0 && seq[i-1].dash
			dashAfter := i+1 < len(seq) && seq[i+1].dash
			sylls = append(sylls, Syllable{Text: s.text, X0: s.w.X0, X1: s.w.X1, DashBefore: dashBefore, DashAfter: dashAfter})
		}
		if len(sylls) == 0 {
			continue
		}

		var chords []*Chord
		for _, c := range res.Chords[st.ID] {
			if len(c.Heads) > 0 {
				chords = append(chords, c)
			}
		}
		if where == "above" {
			var filtered []*Chord
			for _, c := range chords {
				if c.Up == nil || *c.Up {
					filtered = append(filtered, c)
				}
			}
			chords = filtered
		}
		kSt := -1
		for i, s := range system {
			if s.ID == st.ID {
				kSt = i
				break
			}
		}
		if where == "below" && kSt+1 < len(system) && !L.LowerHasText {
			// текст между станами поёт тот, у кого в этот момент есть ноты: где верхний
			// стан молчит, а нижний (тенор/бас мелодия) поёт, слоги принадлежат нижнему.
			var low []*Chord
			for _, c := range res.Chords[system[kSt+1].ID] {
				if len(c.Heads) > 0 {
					low = append(low, c)
				}
			}
			for _, c := range low {
				near := false
				for _, u := range chords {
					if absf(c.X-u.X) < 1.5*IL {
						near = true
						break
					}
				}
				if !near {
					chords = append(chords, c)
				}
			}
		}
		cols := Columns(chords)
		sylls = SplitWide(sylls, cols)
		for _, al := range AlignSyllables(sylls, cols) {
			parts := make([]string, len(al.Syllables))
			for i, g := range al.Syllables {
				parts[i] = g.Text
			}
			text := strings.Join(parts, " ")
			prev := al.Syllables[0].DashBefore
			nxt := al.Syllables[len(al.Syllables)-1].DashAfter
			if endPunctRe.MatchString(text) {
				nxt = false
			}
			verse := 0
			if where == "below" {
				verse = L.Verse
			}
			obj := NewObj("lyric-item", L.Cy, 0, L.Cy, 0)
			obj.LyricText = text
			obj.LyricSyllabic = syllabicOf(prev, nxt)
			obj.LyricWhere = where
			obj.LyricVerse = verse
			obj.LyricLang = verdicts[L].Lang
			obj.LyricHyphBefore = prev
			obj.LyricHyphAfter = nxt
			obj.LyricKeyStaff = kSt
			obj.LyricOrderSys = system[0].System
			obj.LyricOrderX = colX(al.Col)
			res.Lyrics = append(res.Lyrics, obj)
			for _, c := range al.Col {
				c.Syll = append(c.Syll, obj)
			}
		}
	}
	res.LyricDetected = dominantLang(pageLang, lang.Detected)
}

// joinedWordsOf — обёртка joinedWords (lyrics_ocr.go) под []lineTexts, используемая и для
// зонда письменности, и для финального res['lyric_detected'].
func joinedWordsOf(lines []lineTexts) []string {
	conv := make([]struct {
		Words  []textWord
		Texts  []ocrResult
		Dashes []textWord
	}, len(lines))
	for i, l := range lines {
		conv[i] = struct {
			Words  []textWord
			Texts  []ocrResult
			Dashes []textWord
		}{l.Words, l.Texts, l.Dashes}
	}
	return joinedWords(conv)
}

// recoverYo возвращает «ё», потерянную потому, что рамка слога обрезана по верху буквы: сегментация
// текста не всегда включает две точки над «е», и тогда распознавателю их просто не показали.
// Для кириллического слога с «е» без «ё» читаем ещё раз по рамке, поднятой на полинтерлайна, и
// принимаем чтение только если оно отличается от прежнего одной «ё» (preferYo сравнивает буквы).
func recoverYo(gray *Grid8, b lineBox, text, lang string) string {
	low := strings.ToLower(text)
	if !isCyrillicLang(lang) || !strings.ContainsRune(low, 'е') || strings.ContainsRune(low, 'ё') {
		return text
	}
	pad := int(0.15 * IL)
	pix, w, h := cropGrayPix(gray, b.Y0-int(0.55*IL), b.X0-pad, b.Y1+4+1, b.X1+pad+1)
	if w == 0 || h == 0 {
		return text
	}
	canvas, cw, ch := padCanvas(pix, w, h, maxI(8, h/3))
	if ch < 100 {
		canvas, cw, ch = resizeGray(canvas, cw, ch, 100/float64(ch))
	}
	cand, conf := tess(canvas, cw, ch, lang, 7)
	if conf < 30 {
		return text
	}
	return preferYo(text, cand)
}

// looksLikeDynamicWord сообщает, что рамка слова — жирный курсив динамики (mf, p, ff ...), а не слог:
// tesseract читает такие знаки как «ту», «ню», и динамика тогда терялась, а слог занимал место настоящего.
// Признаки: рамка выше обычной строки текста (≥ 2.3 интервала при высоте слога ≈ 1.5–2.2), достаточно широкая
// (одиночная заглавная «Я» уже), и форма совпадает со скелетом динамики (≥ 0.70, у слогов ≤ 0.64).
func looksLikeDynamicWord(gray *Grid8, w textWord) bool {
	x0, y0, x1, y1 := int(w.X0), int(w.Y0), int(w.X1), int(w.Y1)
	ww, hh := x1-x0, y1-y0
	if ww < int(1.8*IL) || float64(hh) < 2.3*IL || x0 < 0 || y0 < 0 || x1 > gray.W || y1 > gray.H {
		return false
	}
	mask := make([]bool, ww*hh)
	for y := 0; y < hh; y++ {
		for x := 0; x < ww; x++ {
			mask[y*ww+x] = gray.Pix[(y0+y)*gray.W+x0+x] < 150
		}
	}
	_, score := matchDynamicSkel(mask, hh, ww)
	return score >= 0.70
}
