package ml

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"dieza-omr/internal/knowledge"
)

// ------------------------------------------------------------------ find_words (термины)

var buildTermsOnce sync.Once
var marksTermsList []string

// marksTerms — marks._terms(): письменные формы словесных обозначений (знаний базы terms.json),
// за вычетом педали/октавы, одиночных модификаторов, нетиповых performer-форм и коротких
// строчных динамических глифов (их читают шаблоны, не OCR слов).
func marksTerms() []string {
	buildTermsOnce.Do(func() {
		allowedPerformer := map[string]bool{"solo": true, "tutti": true, "divisi": true, "unisono": true, "a due": true, "a tre": true}
		for _, form := range knowledge.TermForms() {
			e := knowledge.TermEntry(form)
			if e == nil {
				continue
			}
			bare := strings.ReplaceAll(strings.ReplaceAll(form, ".", ""), " ", "")
			if len([]rune(bare)) < 3 || (e.Cat == "modifier" && !strings.Contains(form, " ")) {
				continue
			}
			if e.Cat == "pedal" || e.Cat == "octave" {
				continue
			}
			if e.Cat == "performer" && !allowedPerformer[e.T] {
				continue
			}
			if e.Cat == "dynamics" {
				alnum := strings.ReplaceAll(form, ".", "")
				if isAllAlpha(alnum) && len([]rune(alnum)) <= 4 && alnum == strings.ToLower(alnum) {
					continue
				}
			}
			marksTermsList = append(marksTermsList, form)
		}
	})
	return marksTermsList
}

func isAllAlpha(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

var normTextRe = regexp.MustCompile(`[^a-zà-üа-яё. ]`)

// normText — marks._norm.
func normText(t string) string {
	t = strings.ReplaceAll(strings.ToLower(t), "|", "l")
	return strings.TrimSpace(normTextRe.ReplaceAllString(t, ""))
}

func termKey(w string) string {
	return strings.ReplaceAll(strings.ReplaceAll(normText(w), ".", ""), " ", "")
}

var pedalWords = map[string]bool{"ped": true, "pd": true, "pedal": true, "ped*": true, "red": true}

// levenshtein — lyrics._lev: редакционное расстояние (по символам, не байтам).
func levenshtein(a, b string) int {
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur := make([]int, len(br)+1)
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 0
			if ar[i-1] != br[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := cur[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			cur[j] = m
		}
		prev = cur
	}
	return prev[len(br)]
}

// matchTerm — marks._term: самый близкий (по расстоянию Левенштейна, при равенстве — самый
// длинный) термин базы знаний; "" если ничего не подошло в пределах допуска длины.
func matchTerm(text string) string {
	terms := marksTerms()
	t := termKey(text)
	if len([]rune(t)) < 3 || pedalWords[t] {
		return ""
	}
	best, bestLev, bestNegLen := "", 0, 0
	first := true
	for _, w := range terms {
		d := levenshtein(t, termKey(w))
		negLen := -len([]rune(w))
		if first || d < bestLev || (d == bestLev && negLen < bestNegLen) {
			best, bestLev, bestNegLen, first = w, d, negLen, false
		}
	}
	if best == "" {
		return ""
	}
	kBest := termKey(best)
	lim := 3
	if len([]rune(kBest)) < 5 {
		lim = 1
	} else if len([]rune(kBest)) < 9 {
		lim = 2
	}
	if bestLev <= lim {
		return best
	}
	return ""
}

// termScore — вспомогательный ключ для max(a,b, key=lambda t: (_term(t[0]) is not None, t[1])):
// has_term доминирует (умножен на запас больше любой реальной уверенности 0..100).
func termScore(text string, conf float64) float64 {
	has := 0.0
	if matchTerm(text) != "" {
		has = 1000
	}
	return has + conf
}

// maxWordStaffDist — наибольшее расстояние (в интервалах) от стана до словесного обозначения.
const maxWordStaffDist = 3.5

// fuzzyTermMinConf — минимальная уверенность OCR для нечёткого совпадения словесного обозначения.
const fuzzyTermMinConf = 60

// FindWords — marks.find_words: слова выражения/темпа (cresc., piu mosso, a tempo, rit. ...)
// над/под станом -> res.Directions, с весом и наклоном шрифта (темп — жирным прямым,
// выражение — курсивом) и <sound> для темпа/громкости в проигрывании.
func FindWords(gray, cls *Grid8, res *Result) {
	W, H := gray.W, gray.H
	ink := NewGridB(W, H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 150
	}
	M := NewGridB(W, H)
	copy(M.Pix, ink.Pix)
	clearRect := func(y0, y1, x0, x1 int) {
		y0, x0 = maxI(0, y0), maxI(0, x0)
		y1, x1 = minI(H, y1), minI(W, x1)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				M.Pix[y*W+x] = false
			}
		}
	}
	for _, st := range res.Staves {
		y0 := int(st.LineY(0, float64(st.Left)) - 0.5*IL)
		y1 := int(st.LineY(4, float64(st.Left)) + 0.5*IL)
		clearRect(y0, y1, st.Left, st.Right+1)
	}
	for _, b := range res.MarkBoxes {
		x0, x1, by0, by1 := int(b[0]), int(b[1]), int(b[2]), int(b[3])
		clearRect(by0-2, by1+3, x0-2, x1+3)
	}
	// python: `for (x0, x1, y0, y1) in res.get('mark_boxes', []) + res.get('text_boxes', [])` —
	// боксы текста песни тоже затираются, иначе слоги под станом становятся кандидатами в
	// «слова выражения» и OCR читает их как словарные термины (наблюдение на «Сосне»:
	// слоги «Да-ле-кой» под басом читались как «b.ch.» = bocca chiusa, marks.py:219).
	for _, b := range res.TextBoxes {
		x0, x1, by0, by1 := int(b[0]), int(b[1]), int(b[2]), int(b[3])
		clearRect(by0-2, by1+3, x0-2, x1+3)
	}
	for _, kindMap := range [3]map[int][]*Obj{res.Clefs, res.Keys, res.Timesig} {
		for _, lst := range kindMap {
			for _, o := range lst {
				clearRect(int(o.Y0)-3, int(o.Y1)+4, int(o.X0)-3, int(o.X1)+4)
			}
		}
	}
	for _, st := range res.Staves {
		y0 := int(st.LineY(0, float64(st.Left)) - 2*IL)
		y1 := int(st.LineY(4, float64(st.Left)) + 2*IL)
		// ширина зоны ключа: до конца реально найденных ключа/размера (иначе динамика mf сразу после
		// ключа в системе с отступом стирается)
		endX := st.Left + 5*ILI
		if he := headEndX(res, st.ID); he > 0 {
			endX = minI(endX, st.Left+int(2*IL))
			_ = he
		}
		clearRect(y0, y1, st.Left, endX)
	}
	cs, _ := Components(M)
	var letters []Component
	for _, c := range cs {
		h, w := float64(c.Y1-c.Y0), float64(c.X1-c.X0)
		if 0.35*IL <= h && h <= 2.8*IL && w <= 8.0*IL && c.Cnt >= 8 {
			letters = append(letters, c)
		}
	}
	sort.Slice(letters, func(i, j int) bool { return letters[i].X0 < letters[j].X0 })
	type phraseBox struct{ Y0, X0, Y1, X1, N int }
	var phrases []*phraseBox
	for _, c := range letters {
		placed := false
		for _, p := range phrases {
			ov := minI(p.Y1, c.Y1) - maxI(p.Y0, c.Y0)
			gap := c.X0 - p.X1
			if gap >= 0 && float64(gap) < 1.6*IL && float64(ov) > 0.3*float64(minI(p.Y1-p.Y0, c.Y1-c.Y0)) {
				if c.Y0 < p.Y0 {
					p.Y0 = c.Y0
				}
				if c.Y1 > p.Y1 {
					p.Y1 = c.Y1
				}
				if c.X1 > p.X1 {
					p.X1 = c.X1
				}
				p.N++
				placed = true
				break
			}
		}
		if !placed {
			phrases = append(phrases, &phraseBox{c.Y0, c.X0, c.Y1, c.X1, 1})
		}
	}
	music := Isin(cls, []uint8{ClassHeadBlack, ClassHeadHalf, ClassHeadWhole, ClassStem, ClassBeam, ClassFlag,
		ClassLedger, ClassRestQuarter, ClassRestShort, ClassRestLong, ClassSharp, ClassFlat, ClassNatural,
		ClassDot, ClassBarline})
	type candidate struct {
		Y0, X0, Y1, X1 int
		St             *MLStaff
		Pix            []uint8
		W, H           int
	}
	var cands []candidate
	for _, p := range phrases {
		if os.Getenv("DIEZA_DEBUG") == "5" && p.X0 > 200 && p.X0 < 520 && p.Y0 > 1200 && p.Y0 < 2300 {
			fmt.Printf("phrase %d %d %d %d n=%d\n", p.X0, p.Y0, p.X1-p.X0, p.Y1-p.Y0, p.N)
		}
		if (p.N < 2 && p.X1-p.X0 < int(2*IL)) || p.X1-p.X0 < int(1.2*IL) {
			continue
		}
		var best *MLStaff
		bestMetric := math.MaxFloat64
		for _, s := range res.Staves {
			m := math.Min(math.Abs(s.LineY(0, float64(p.X0))-float64(p.Y1)), math.Abs(s.LineY(4, float64(p.X0))-float64(p.Y0)))
			if m < bestMetric {
				bestMetric, best = m, s
			}
		}
		// словесное обозначение стоит у стана; строка дальше 3.5 интервала (подпись «Прот. Г. Рубанович»
		// под последней системой читалась как «sim.») к стану не относится
		if best == nil || bestMetric > maxWordStaffDist*IL {
			continue
		}
		inkSum, overlapSum := 0, 0
		for y := maxI(0, p.Y0); y < minI(H, p.Y1); y++ {
			for x := maxI(0, p.X0); x < minI(W, p.X1); x++ {
				if ink.At(y, x) {
					inkSum++
					if music.At(y, x) {
						overlapSum++
					}
				}
			}
		}
		if inkSum > 0 && float64(overlapSum) > 0.3*float64(inkSum) {
			continue
		}
		pix, cw, ch := cropGrayPix(gray, p.Y0-3, p.X0-3, p.Y1+3, p.X1+3)
		if cw == 0 || ch == 0 {
			continue
		}
		cands = append(cands, candidate{p.Y0, p.X0, p.Y1, p.X1, best, pix, cw, ch})
	}
	type reading struct {
		text string
		conf float64
	}
	readings := parallelMap(cands, func(c candidate) reading {
		text, conf := tessEng(c.Pix, c.W, c.H, "")
		if matchTerm(text) != "" && conf >= 60 {
			return reading{text, conf}
		}
		text2, conf2 := ocrOne(c.Pix, c.W, c.H, "eng+ita")
		if termScore(text2, conf2) > termScore(text, conf) {
			return reading{text2, conf2}
		}
		return reading{text, conf}
	})
	for i, c := range cands {
		if cw, ch := float64(c.X1-c.X0), float64(c.Y1-c.Y0); cw <= 5.0*IL && ch <= 3.0*IL {
			dyn := ocrDynamic(gray, c.X0-int(0.7*IL), c.Y0-3, c.X1+int(0.3*IL), c.Y1+3)
			if dyn == "" && cw > 3.2*IL {
				dyn = ocrDynamic(gray, c.X0-int(0.7*IL), c.Y0-3, c.X0+int(2.8*IL), c.Y1+3)
			}
			if dyn != "" {
				addDynamic(res, c.St, dyn, c.X0, c.Y0, c.X1, c.Y1)
				continue
			}
		}
		term := matchTerm(readings[i].text)
		if term != "" && looksCyrillicSyllable(c.Pix, c.W, c.H) {
			continue // слог текста, прочитанный как латинское слово
		}
		if os.Getenv("DIEZA_DEBUG") == "4" {
			fmt.Printf("word %d %d %d %d %q %q conf=%.0f\n", c.X0, c.Y0, c.X1-c.X0, c.Y1-c.Y0, readings[i].text, term, readings[i].conf)
		}
		conf := readings[i].conf
		if term == "" {
			continue
		}
		thresh := 0.0
		if len([]rune(term)) <= 5 {
			thresh = 40
		}
		if conf < thresh {
			continue
		}
		// нечёткое совпадение (шум OCR вроде «ane 2» -> Anime, «ACH,» -> b.ch.) требует хорошей уверенности;
		// точное чтение термина проходит по прежнему порогу
		if termKey(readings[i].text) != termKey(term) && (conf < fuzzyTermMinConf || len([]rune(termKey(readings[i].text))) < 4) {
			continue
		}
		y0, x0, y1, x1 := c.Y0, c.X0, c.Y1, c.X1
		// bold — "жирность" штриха (ширина штриха относительно высоты буквы): в
		// Python-источнике вычисляется, но решение о стиле (ниже) на самом деле зависит
		// только от tempo — `if tempo and not bold: pass` в marks.py дословно ничего не
		// делает (мёртвый код оригинала); сохранено 1:1 для точности переноса.
		runs := strokeRunLengths(ink, y0, y1, x0, x1)
		bold := len(runs) > 0 && float64(medianInt(runs))/float64(maxI(1, y1-y0)) > 0.16
		_ = bold
		entry := knowledge.TermEntry(term)
		tempo := false
		if entry != nil {
			tempo = knowledge.TempoCat(entry.Cat) || strings.ToLower(term) == "maestoso"
		}
		style := ` font-style="italic"`
		if tempo {
			style = ` font-weight="bold"`
		}
		plc := "below"
		if float64(y1) < c.St.LineY(2, float64(x0)) {
			plc = "above"
		}
		dy := roundI((c.St.LineY(0, float64(x0)) - float64(y1)) / IL * 10)
		metro, metroBPM := "", 0
		if tempo {
			if n := readMetronome(gray, x1, y0, y1); n > 0 {
				metro = fmt.Sprintf(`<direction-type><metronome><beat-unit>quarter</beat-unit><per-minute>%d</per-minute></metronome></direction-type>`, n)
				metroBPM = n
			}
		}
		snd := ""
		if entry != nil {
			if entry.Cat == "tempo" {
				if bpm := knowledge.TempoBPM(entry); bpm != nil {
					snd = fmt.Sprintf(`<sound tempo="%d"/>`, *bpm)
				}
			} else if entry.Cat == "dynamics" && entry.Vel != nil {
				snd = fmt.Sprintf(`<sound dynamics="%d"/>`, roundI(float64(*entry.Vel)/90*100))
			}
		}
		if metroBPM > 0 {
			snd = fmt.Sprintf(`<sound tempo="%d"/>`, metroBPM)
		}
		xmlStr := fmt.Sprintf(`<direction placement="%s"><direction-type><words default-y="%d"%s>%s</words></direction-type>%s%s</direction>`,
			plc, dy, style, xmlEscape(term), metro, snd)
		if res.Directions == nil {
			res.Directions = map[int][]Direction{}
		}
		res.Directions[c.St.ID] = append(res.Directions[c.St.ID], Direction{X: float64(x0), XML: xmlStr})
		res.MarkBoxes = append(res.MarkBoxes, [4]float64{float64(x0), float64(x1), float64(y0), float64(y1)})
	}
}

// strokeRunLengths — ширина чернильных пробегов по строкам внутри [y0,y1)x[x0,x1) (marks.
// find_words: толщина штриха относительно высоты буквы -> жирный/обычный шрифт).
func strokeRunLengths(ink *GridB, y0, y1, x0, x1 int) []int {
	y0, x0 = maxI(0, y0), maxI(0, x0)
	y1, x1 = minI(ink.H, y1), minI(ink.W, x1)
	var runs []int
	for y := y0; y < y1; y++ {
		run := 0
		inRun := false
		for x := x0; x < x1; x++ {
			if ink.At(y, x) {
				run++
				inRun = true
			} else if inRun {
				runs = append(runs, run)
				run, inRun = 0, false
			}
		}
		if inRun {
			runs = append(runs, run)
		}
	}
	return runs
}

func medianInt(v []int) int {
	s := append([]int(nil), v...)
	sort.Ints(s)
	return s[len(s)/2]
}

var metronomeRe = regexp.MustCompile(`=\s*(\d{2,3})\b`)

// readMetronome читает «♩ = N» справа от слова темпа (Adagio ♩=63): область от правого края
// слова на 8 интерлайнов вправо, по высоте слова с запасом вверх на штиль ноты. Значок ноты
// белый список не пропускает, остаются «=» и цифры. Единица всегда четверть: другие длительности
// (с точкой, половинная) пока не различаются. Возвращает 0, если числа нет или оно вне 20..300.
func readMetronome(gray *Grid8, x1, y0, y1 int) int {
	pix, w, h := cropGrayPix(gray, y0-int(1.6*IL), x1+2, y1+int(0.4*IL), x1+int(8*IL))
	if w == 0 || h == 0 {
		return 0
	}
	// Значок ноты — самая левая связная компонента; читаем только то, что правее неё.
	ink := NewGridB(w, h)
	for i, v := range pix {
		ink.Pix[i] = v < 150
	}
	if comps, _ := Components(ink); len(comps) > 1 {
		left := comps[0]
		for _, c := range comps {
			if c.X0 < left.X0 {
				left = c
			}
		}
		if left.X1+1 < w-4 {
			pix, w, h = cropGray(pix, w, h, left.X1+1)
		}
	}
	text, conf := "", 0.0
	if words, err := tessOneShot(pix, w, h, "eng", 7, "=0123456789"); err == nil {
		for _, wd := range words {
			text += wd.Text
			if conf == 0 || wd.Conf < conf {
				conf = wd.Conf
			}
		}
	}
	if os.Getenv("DIEZA_DEBUG") == "4" {
		fmt.Printf("metronome crop %dx%d %q conf=%.0f\n", w, h, text, conf)
	}
	m := metronomeRe.FindStringSubmatch(text)
	if m == nil || conf < 20 {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if n < 20 || n > 300 {
		return 0
	}
	return n
}

// cropGray отрезает от картинки w×h левые x0 столбцов.
func cropGray(pix []uint8, w, h, x0 int) ([]uint8, int, int) {
	nw := w - x0
	out := make([]uint8, nw*h)
	for y := 0; y < h; y++ {
		copy(out[y*nw:(y+1)*nw], pix[y*w+x0:(y+1)*w])
	}
	return out, nw, h
}
