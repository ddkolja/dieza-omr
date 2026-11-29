package ml

// Перенос dieza_ml/marks.py: репетиционные знаки (боксы с буквой/числом над системой),
// фермато (дуга+точка над/под нотой или паузой), словесные обозначения темпа/характера/
// динамики/приёма (find_words), подписи партий слева от стана (find_staff_labels),
// аккордовые обозначения над верхним станом системы (find_chord_symbols). Каждая функция —
// точный перенос своего Python-имени (см. комментарий над функцией); пиксельные пороги и
// формулы скопированы как есть, OCR — тот же tesseract-процесс, что уже вызывает
// go/internal/api/passport.go (другая задача плана, не трогается).
//
// Соглашение о границах компонент: Component.Y1/X1 (как и везде в этом пакете, см.
// Components) УЖЕ сдвинуты на +1 относительно Python (полуоткрытый интервал) — поэтому
// python-выражение `arr[c[0]:c[2]+1, c[1]:c[3]+1]` переносится как `arr[c.Y0:c.Y1, c.X0:c.X1]`
// без дополнительного +1, а высота/ширина — `c.Y1-c.Y0`/`c.X1-c.X0` без +1. Когда формула
// использует c[2]/c[3] не как границу среза, а как координату (marks.find_rehearsal: `c[2] -
// int(0.18*h)`), это c.Y1-1/c.X1-1 в Go (см. комментарии на местах).
//
// orig/f (Python: необязательный снимок большего разрешения для OCR-вырезок) в текущем
// Go-конвейере не нужны — страница всегда рендерится в одном разрешении (коммит «рендер 300
// dpi вместо 150»), так что везде, где Python по умолчанию делает orig=gray, f=1.0, здесь
// просто используется gray.

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"dieza-omr/internal/knowledge"
)

// ------------------------------------------------------------------ OCR-инфраструктура
// (lyrics.py: TESS_ENV, OCR_WORKERS, _tess, _tess_eng, _ocr_one — marks.py их импортирует;
// здесь — общая utility-часть для find_rehearsal/find_words/find_staff_labels/
// find_chord_symbols.)

// OCRWorkers — lyrics.OCR_WORKERS: несколько tesseract-процессов параллельно (каждый — один
// поток, см. tessEnv).
var OCRWorkers = func() int {
	n := runtime.NumCPU()
	if n < 2 {
		n = 2
	}
	if n > 8 {
		n = 8
	}
	return n
}()

// tessEnv — lyrics.TESS_ENV: OMP_THREAD_LIMIT=1 — один поток на tesseract (OpenMP внутри
// крошечной картинки слова только мешает, когда работает несколько процессов параллельно).
func tessEnv() []string {
	return append(os.Environ(), "OMP_THREAD_LIMIT=1")
}

type tsvWord struct {
	Left, Top, Width, Height int
	Text                     string
	Conf                     float64
}

// parseTesseractTSV — разбор `-c tessedit_create_tsv=1`: колонки level,page,block,par,line,
// word,left,top,width,height,conf,text; строки без слова (p[11] пустой) отбрасываются.
func parseTesseractTSV(out string) []tsvWord {
	lines := strings.Split(out, "\n")
	var res []tsvWord
	for _, line := range lines[1:] {
		p := strings.Split(line, "\t")
		if len(p) < 12 {
			continue
		}
		text := strings.TrimSpace(p[11])
		if text == "" {
			continue
		}
		left, _ := strconv.Atoi(p[6])
		top, _ := strconv.Atoi(p[7])
		width, _ := strconv.Atoi(p[8])
		height, _ := strconv.Atoi(p[9])
		conf, _ := strconv.ParseFloat(p[10], 64)
		res = append(res, tsvWord{left, top, width, height, text, conf})
	}
	return res
}

// grayToPNG — сохраняет серую картинку (0..255 по пикселю) во временный PNG-файл для
// tesseract (как Python'овский NamedTemporaryFile(suffix='.png')); вызывающий код должен
// os.Remove вернутый путь.
func grayToPNG(pix []uint8, w, h int) (string, error) {
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("пустая картинка")
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	copy(img.Pix, pix)
	f, err := os.CreateTemp("", "omr-ocr-*.png")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// tessdataDir — OMR_TESSDATA_DIR: каталог .traineddata (ukr/bul/lat/... которых нет в
// системном пакете tesseract) — передаётся как --tessdata-dir всем вызовам tesseract в этом
// пакете, как и в Python (lyrics.TESSDATA). Пустая строка (не задано, например при локальной
// разработке без models/tessdata) -> tesseract использует свой системный путь по умолчанию
// (ровно текущее поведение до этого изменения, когда флаг никогда не передавался).
func tessdataDir() string {
	if d := os.Getenv("OMR_TESSDATA_DIR"); d != "" {
		return d
	}
	// Не задано: models/tessdata рядом со словарями (тот же каталог models/).
	if root := lexModelsDir(); root != "" {
		d := filepath.Join(root, "tessdata")
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

// tesseractTSV — запускает tesseract на уже сохранённом PNG, возвращает разобранный TSV.
func tesseractTSV(pngPath, lang string, psm int, whitelist string) ([]tsvWord, error) {
	args := []string{pngPath, "stdout"}
	if dir := tessdataDir(); dir != "" {
		args = append(args, "--tessdata-dir", dir)
	}
	args = append(args, "-l", lang, "--psm", strconv.Itoa(psm), "-c", "tessedit_create_tsv=1")
	if whitelist != "" {
		args = append(args, "-c", "tessedit_char_whitelist="+whitelist)
	}
	cmd := exec.Command("tesseract", args...)
	cmd.Env = tessEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseTesseractTSV(string(out)), nil
}

// padCanvas — PIL np.full(...,255) canvas с полем m вокруг (heads.py-стиль заливки бумагой).
func padCanvas(pix []uint8, w, h, m int) ([]uint8, int, int) {
	nw, nh := w+2*m, h+2*m
	out := make([]uint8, nw*nh)
	for i := range out {
		out[i] = 255
	}
	for y := 0; y < h; y++ {
		copy(out[(y+m)*nw+m:(y+m)*nw+m+w], pix[y*w:y*w+w])
	}
	return out, nw, nh
}

// resizeGray — билинейный ресэмплинг в произвольный масштаб; приближение PIL Image.LANCZOS
// из Python-спецификации (_ocr_one/_letter масштабируют мелкий скан перед OCR) — для
// предобработки распознавания разница между билинейным и LANCZOS фильтром не меняет итог
// (порог уверенности tesseract уже грубая метрика), задокументировано здесь как и quadFit в
// curves.go.
func resizeGray(pix []uint8, w, h int, scale float64) ([]uint8, int, int) {
	nw := maxI(1, int(math.Round(float64(w)*scale)))
	nh := maxI(1, int(math.Round(float64(h)*scale)))
	out := make([]uint8, nw*nh)
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)/scale - 0.5
		y0 := int(math.Floor(sy))
		dy := sy - float64(y0)
		y1 := y0 + 1
		if y0 < 0 {
			y0 = 0
		}
		if y0 >= h {
			y0 = h - 1
		}
		if y1 < 0 {
			y1 = 0
		}
		if y1 >= h {
			y1 = h - 1
		}
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)/scale - 0.5
			x0 := int(math.Floor(sx))
			dx := sx - float64(x0)
			x1 := x0 + 1
			if x0 < 0 {
				x0 = 0
			}
			if x0 >= w {
				x0 = w - 1
			}
			if x1 < 0 {
				x1 = 0
			}
			if x1 >= w {
				x1 = w - 1
			}
			v00, v01 := float64(pix[y0*w+x0]), float64(pix[y0*w+x1])
			v10, v11 := float64(pix[y1*w+x0]), float64(pix[y1*w+x1])
			top := v00 + (v01-v00)*dx
			bot := v10 + (v11-v10)*dx
			v := top + (bot-top)*dy
			if v < 0 {
				v = 0
			}
			if v > 255 {
				v = 255
			}
			out[y*nw+x] = uint8(math.Round(v))
		}
	}
	return out, nw, nh
}

// tessOneShot — запускает tesseract один раз на картинке pix (без паддинга), возвращает слова.
func tessOneShot(pix []uint8, w, h int, lang string, psm int, whitelist string) ([]tsvWord, error) {
	path, err := grayToPNG(pix, w, h)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)
	return tesseractTSV(path, lang, psm, whitelist)
}

// tessEng — lyrics._tess_eng: одна попытка (psm 8, 'eng'), текст — слова через пробел,
// уверенность — максимум среди слов.
func tessEng(pix []uint8, w, h int, whitelist string) (string, float64) {
	m := maxI(10, h/2)
	canvas, cw, ch := padCanvas(pix, w, h, m)
	words, err := tessOneShot(canvas, cw, ch, "eng", 8, whitelist)
	if err != nil {
		return "", 0
	}
	text, conf := "", 0.0
	for _, wd := range words {
		text = strings.TrimSpace(text + " " + wd.Text)
		if wd.Conf > conf {
			conf = wd.Conf
		}
	}
	return text, conf
}

// tess — lyrics._tess: один проход tesseract, текст — слова через пробел, уверенность —
// МИНИМУМ среди слов (всю фразу тянет вниз самое неуверенное слово).
func tess(pix []uint8, w, h int, lang string, psm int) (string, float64) {
	words, err := tessOneShot(pix, w, h, lang, psm, "")
	if err != nil || len(words) == 0 {
		return "", 0
	}
	var sb strings.Builder
	minConf := words[0].Conf
	for i, wd := range words {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(wd.Text)
		if wd.Conf < minConf {
			minConf = wd.Conf
		}
	}
	return sb.String(), minConf
}

// ocrOne — lyrics._ocr_one: несколько масштабов/psm, ранний выход при уверенности >= 90.
func ocrOne(pix []uint8, w, h int, lang string) (string, float64) {
	m := maxI(8, h/3)
	canvas, cw, ch := padCanvas(pix, w, h, m)
	scaleSet := map[float64]bool{}
	if h >= 40 {
		scaleSet[1.0] = true
	} else {
		scaleSet[2.0] = true
	}
	if h < 70 {
		scaleSet[100.0/float64(h)] = true
		scaleSet[150.0/float64(h)] = true
	}
	scales := make([]float64, 0, len(scaleSet))
	for s := range scaleSet {
		scales = append(scales, s)
	}
	sort.Float64s(scales)
	cyr := isCyrillicLang(lang)
	best, bestConf := "", 0.0
	var yo string // чтение с «ё», если какой-то проход его увидел
	for _, k := range scales {
		ipix, iw, ih := canvas, cw, ch
		if k != 1.0 {
			ipix, iw, ih = resizeGray(canvas, cw, ch, k)
		}
		for _, psm := range [2]int{8, 7} {
			text, conf := tess(ipix, iw, ih, lang, psm)
			if conf > bestConf {
				best, bestConf = text, conf
			}
			if cyr && strings.ContainsRune(strings.ToLower(text), 'ё') && conf >= 40 && yo == "" {
				yo = text
			}
			if conf >= 90 && !cyr {
				return best, bestConf
			}
		}
	}
	return preferYo(best, yo), bestConf
}

func isCyrillicLang(lang string) bool {
	for _, l := range strings.Split(lang, "+") {
		switch l {
		case "rus", "ukr", "bul", "chu", "cyr":
			return true
		}
	}
	return false
}

// preferYo: tesseract в режиме psm 8 часто теряет точки над «ё» («тё» -> «те»), а в psm 7/10 читает верно.
// Если чтение с «ё» отличается от лучшего только этим (по буквам), берём его: точки над «е» сами не
// появляются, а потерять их при чтении легко.
func preferYo(best, yo string) string {
	if yo == "" || strings.ContainsRune(strings.ToLower(best), 'ё') {
		return best
	}
	letters := func(s string) string {
		var sb strings.Builder
		for _, r := range strings.ToLower(s) {
			if unicode.IsLetter(r) {
				if r == 'ё' {
					r = 'е'
				}
				sb.WriteRune(r)
			}
		}
		return sb.String()
	}
	if letters(best) == letters(yo) {
		return yo
	}
	return best
}

// parallelMap — concurrent.futures.ThreadPoolExecutor(OCR_WORKERS).map: применяет fn к
// каждому элементу параллельно (ограничено OCRWorkers одновременными вызовами), сохраняя
// порядок результатов.
func parallelMap[T, R any](items []T, fn func(T) R) []R {
	out := make([]R, len(items))
	sem := make(chan struct{}, OCRWorkers)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, it T) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = fn(it)
		}(i, it)
	}
	wg.Wait()
	return out
}

// xmlEscape — xml.sax.saxutils.escape (только &, <, >, как в Python-вызове по умолчанию).
func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// ------------------------------------------------------------------ Component-утилиты

// cropGrayPix — вырезка прямоугольника [y0,y1)x[x0,x1) из Grid8 (с клэмпом к границам
// изображения); возвращает nil, если область вне картинки.
func cropGrayPix(g *Grid8, y0, x0, y1, x1 int) ([]uint8, int, int) {
	y0, x0 = maxI(0, y0), maxI(0, x0)
	y1, x1 = minI(g.H, y1), minI(g.W, x1)
	if y1 <= y0 || x1 <= x0 {
		return nil, 0, 0
	}
	w, h := x1-x0, y1-y0
	out := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		copy(out[y*w:(y+1)*w], g.Pix[(y0+y)*g.W+x0:(y0+y)*g.W+x1])
	}
	return out, w, h
}

// grayBelowThreshold — thr-двоичная маска gray[y0:y1] < thr, по всей ширине (marks.
// find_rehearsal: `gray[y0:top-...] < thr`); локальные координаты (0 = y0).
func grayBelowThreshold(g *Grid8, y0, y1 int, thr uint8) *GridB {
	y0, y1 = maxI(0, y0), minI(g.H, y1)
	if y1 <= y0 {
		return NewGridB(g.W, 0)
	}
	out := NewGridB(g.W, y1-y0)
	for y := y0; y < y1; y++ {
		for x := 0; x < g.W; x++ {
			out.Pix[(y-y0)*g.W+x] = g.Pix[y*g.W+x] < thr
		}
	}
	return out
}

// subLabelMask — lab[c.Y0:c.Y1, c.X0:c.X1] == label, как отдельная GridB с координатами
// внутри bbox компоненты (marks._box принимает именно такой кроп).
func subLabelMask(lab []int32, labW int, c Component) *GridB {
	w, h := c.X1-c.X0, c.Y1-c.Y0
	out := NewGridB(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.Pix[y*w+x] = lab[(c.Y0+y)*labW+(c.X0+x)] == int32(c.Label)
		}
	}
	return out
}

// isBox — marks._box: полая рамка — плотные чернила по всем четырём краям, мало чернил
// внутри (буква в квадратной рамке репетиционного знака).
func isBox(m *GridB) bool {
	y0, y1, x0, x1 := -1, -1, -1, -1
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if m.At(y, x) {
				if y0 < 0 || y < y0 {
					y0 = y
				}
				if y > y1 {
					y1 = y
				}
				if x0 < 0 || x < x0 {
					x0 = x
				}
				if x > x1 {
					x1 = x
				}
			}
		}
	}
	if y0 < 0 {
		return false
	}
	h, w := y1-y0+1, x1-x0+1
	b := int(0.12 * float64(minI(h, w)))
	if b < 1 {
		b = 1
	}
	colFrac := func(ya, yb int) float64 {
		n := 0
		for x := x0; x <= x1; x++ {
			for y := ya; y < yb; y++ {
				if m.At(y, x) {
					n++
					break
				}
			}
		}
		return float64(n) / float64(w)
	}
	rowFrac := func(xa, xb int) float64 {
		n := 0
		for y := y0; y <= y1; y++ {
			for x := xa; x < xb; x++ {
				if m.At(y, x) {
					n++
					break
				}
			}
		}
		return float64(n) / float64(h)
	}
	top := colFrac(y0, y0+b)
	bot := colFrac(y1-b+1, y1+1)
	left := rowFrac(x0, x0+b)
	right := rowFrac(x1-b+1, x1+1)
	minSide := math.Min(math.Min(top, bot), math.Min(left, right))
	cnt := 0
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if m.At(y, x) {
				cnt++
			}
		}
	}
	mean := float64(cnt) / float64(h*w)
	return minSide > 0.75 && mean < 0.75
}

// ------------------------------------------------------------------ find_rehearsal / _letter

// ocrLetter — marks._letter: подпись/цифра в рамке репетиционного знака — паддинг, увеличение
// в 3 раза (resizeGray вместо PIL LANCZOS, см. комментарий resizeGray), psm 10 затем 8,
// белый список A-Z0-9, лучший результат по уверенности.
func ocrLetter(pix []uint8, w, h int) (string, float64) {
	pad := maxI(10, h/2)
	canvas, cw, ch := padCanvas(pix, w, h, pad)
	scaled, sw, sh := resizeGray(canvas, cw, ch, 3.0)
	best, bestConf := "", 0.0
	for _, psm := range [2]int{10, 8} {
		words, err := tessOneShot(scaled, sw, sh, "eng", psm, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
		if err != nil {
			continue
		}
		for _, wd := range words {
			if wd.Conf > bestConf {
				best, bestConf = wd.Text, wd.Conf
			}
		}
	}
	return best, bestConf
}

// RehearsalMark — res['rehearsal'][system][i] = (x, text).
type RehearsalMark struct {
	X    float64
	Text string
}

// FindRehearsal — marks.find_rehearsal: res.Rehearsal[номер системы] = боксовые буквы/числа
// над верхним станом системы (три попытки с разным порогом яркости, т.к. рамки на сканах
// часто светло-серые).
func FindRehearsal(gray *Grid8, res *Result) {
	if res.Rehearsal == nil {
		res.Rehearsal = map[int][]RehearsalMark{}
	}
	for _, system := range res.Systems {
		st := system[0]
		xm := float64(st.Left+st.Right) / 2
		top := roundI(st.LineY(0, xm))
		y0 := maxI(0, top-7*ILI)
		y1 := top - int(0.3*IL)
		type found struct {
			x        float64
			text     string
			y0, x0   int
			y1b, x1b int
		}
		var hits []found
		for _, thr := range [3]uint8{128, 160, 200} {
			mask := grayBelowThreshold(gray, y0, y1, thr)
			cs, lab := Components(mask)
			for _, c := range cs {
				h, w := float64(c.Y1-c.Y0), float64(c.X1-c.X0)
				if !(1.2*IL <= h && h <= 3.5*IL && 1.2*IL <= w && w <= 3.5*IL && 0.6 <= w/h && w/h <= 1.6) {
					continue
				}
				skip := false
				for _, f := range hits {
					if math.Abs(f.x-float64(c.X0)) < IL {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
				sub := subLabelMask(lab, mask.W, c)
				if !isBox(sub) {
					continue
				}
				iy0 := y0 + c.Y0 + int(0.18*h)
				iy1 := y0 + c.Y1 - 1 - int(0.18*h) // c.Y1-1: восстановить python-инклюзивный c[2]
				ix0 := c.X0 + int(0.18*w)
				ix1 := c.X1 - 1 - int(0.18*w)
				pix, cw, ch := cropGrayPix(gray, iy0, ix0, iy1+1, ix1+1)
				if cw == 0 || ch == 0 {
					continue
				}
				dark := 0
				for _, v := range pix {
					if v < 128 {
						dark++
					}
				}
				if float64(dark)/float64(len(pix)) < 0.05 {
					continue
				}
				txt, conf := ocrLetter(pix, cw, ch)
				if txt != "" && len([]rune(txt)) <= 3 && conf >= 30 {
					hits = append(hits, found{float64(c.X0), txt, y0 + c.Y0, c.X0, y0 + c.Y1, c.X1})
					res.MarkBoxes = append(res.MarkBoxes, [4]float64{float64(c.X0), float64(c.X1), float64(y0 + c.Y0), float64(y0 + c.Y1)})
				}
			}
		}
		sort.Slice(hits, func(i, j int) bool { return hits[i].x < hits[j].x })
		var marks []RehearsalMark
		for _, f := range hits {
			marks = append(marks, RehearsalMark{f.x, f.text})
		}
		res.Rehearsal[st.System] = marks
	}
}

// SettleRehearsal — marks.settle_rehearsal: репетиционные буквы идут по алфавиту сквозным
// счётом по всем страницам — чинит ошибочно прочитанные («2» между B и D — это C) и
// добавляет их как <direction> в res.Directions (первый стан системы).
func SettleRehearsal(results []*Result) {
	type seqItem struct{ ri, sid, i int }
	var seq []seqItem
	for ri, res := range results {
		var sids []int
		for sid := range res.Rehearsal {
			sids = append(sids, sid)
		}
		sort.Ints(sids)
		for _, sid := range sids {
			for i := range res.Rehearsal[sid] {
				seq = append(seq, seqItem{ri, sid, i})
			}
		}
	}
	txt := make([]string, len(seq))
	for idx, it := range seq {
		txt[idx] = results[it.ri].Rehearsal[it.sid][it.i].Text
	}
	ok := make([]bool, len(txt))
	okCount := 0
	for idx, t := range txt {
		r := []rune(t)
		ok[idx] = len(r) == 1 && unicode.IsLetter(r[0])
		if ok[idx] {
			okCount++
		}
	}
	if okCount >= 2 {
		for j, t := range txt {
			if ok[j] {
				continue
			}
			var prev, nxt *rune
			for k := j - 1; k >= 0; k-- {
				if ok[k] {
					r := []rune(txt[k])[0]
					prev = &r
					break
				}
			}
			for k := j + 1; k < len(txt); k++ {
				if ok[k] {
					r := []rune(txt[k])[0]
					nxt = &r
					break
				}
			}
			lo, hi := rune('A'), rune('Z')
			if prev != nil {
				lo = *prev + 1
			}
			if nxt != nil {
				hi = *nxt - 1
			}
			var best rune
			haveCand := false
			for _, c := range strings.ToUpper(t) {
				if unicode.IsLetter(c) && lo <= c && c <= hi {
					if !haveCand || c > best {
						best = c
					}
					haveCand = true
				}
			}
			if haveCand {
				txt[j] = string(best)
			} else if lo == hi || (prev != nil && nxt == nil) {
				txt[j] = string(lo)
			}
		}
	}
	for idx, it := range seq {
		res := results[it.ri]
		mk := res.Rehearsal[it.sid][it.i]
		mk.Text = txt[idx]
		res.Rehearsal[it.sid][it.i] = mk
		var system []*MLStaff
		for _, s := range res.Systems {
			if s[0].System == it.sid {
				system = s
				break
			}
		}
		if system == nil {
			continue
		}
		xmlStr := fmt.Sprintf(`<direction placement="above"><direction-type><rehearsal enclosure="square" font-weight="bold">%s</rehearsal></direction-type></direction>`, xmlEscape(mk.Text))
		if res.Directions == nil {
			res.Directions = map[int][]Direction{}
		}
		res.Directions[system[0].ID] = append(res.Directions[system[0].ID], Direction{X: mk.X, XML: xmlStr})
	}
}

// ------------------------------------------------------------------ find_fermatas (без OCR)

// FindFermatas — marks.find_fermatas: дуга с точкой под ней над нотой/паузой (или
// перевёрнутая под ней) -> Chord.Fermata/Obj.Fermata = true (above) | "below".
func FindFermatas(gray *Grid8, res *Result) {
	H := gray.H
	ink := NewGridB(gray.W, gray.H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 128
	}
	for _, system := range res.Systems {
		for _, st := range system {
			for _, above := range [2]bool{true, false} {
				xm := float64(st.Left+st.Right) / 2
				var ya, yb int
				if above {
					ya, yb = int(st.LineY(0, xm)-5*IL), int(st.LineY(0, xm)-0.4*IL)
				} else {
					ya, yb = int(st.LineY(4, xm)+0.4*IL), int(st.LineY(4, xm)+5*IL)
				}
				ya, yb = maxI(0, ya), minI(H, yb)
				if yb-ya < ILI {
					continue
				}
				sub := grayBelowThreshold(gray, ya, yb, 128) // ink[ya:yb], та же маска < 128
				cs, lab := Components(sub)
				var arcs, dots []Component
				for _, c := range cs {
					w, h := float64(c.X1-c.X0), float64(c.Y1-c.Y0)
					if 1.2*IL <= w && w <= 3.0*IL && 0.6*IL <= h && h <= 1.8*IL {
						arcs = append(arcs, c)
					}
					if 0.25*IL <= w && w <= 0.8*IL && 0.25*IL <= h && h <= 0.8*IL {
						dots = append(dots, c)
					}
				}
				for _, a := range arcs {
					m := subLabelMask(lab, sub.W, a)
					h, w := a.Y1-a.Y0, a.X1-a.X0
					if meanB(m) > 0.5 {
						continue
					}
					midX0, midX1 := int(0.35*float64(w)), int(0.65*float64(w))+1
					midX1 = minI(midX1, w)
					far := rowsOf(m, 0, maxI(1, h/3))
					near := rowsOf(m, h-maxI(1, h/3), h)
					if !above {
						far, near = near, far
					}
					farCols := colsOf(far, midX0, midX1)
					nearCols := colsOf(near, midX0, midX1)
					if anyRowFrac(farCols) < 0.3 {
						continue
					}
					if anyAny(nearCols) && meanB(nearCols) > meanB(farCols) {
						continue
					}
					cx := float64(a.X0+a.X1) / 2
					dotFound := false
					for _, d := range dots {
						dcx := float64(d.X0+d.X1) / 2
						if math.Abs(dcx-cx) >= 0.2*float64(w) {
							continue
						}
						dcy := float64(d.Y0+d.Y1) / 2
						var lo, hi float64
						if above {
							lo, hi = float64(a.Y0)+0.3*float64(h), float64(a.Y1)+0.3*IL
						} else {
							lo, hi = float64(a.Y0)-0.3*IL, float64(a.Y1)-0.3*float64(h)
						}
						if lo <= dcy && dcy <= hi {
							dotFound = true
							break
						}
					}
					if !dotFound {
						continue
					}
					type nearObj struct {
						chord *Chord
						rest  *Obj
						d     float64
					}
					var near_ []nearObj
					for _, c := range res.Chords[st.ID] {
						d := math.Abs(c.X - cx)
						if d < 1.5*IL {
							near_ = append(near_, nearObj{chord: c, d: d})
						}
					}
					for _, r := range res.Rests[st.ID] {
						d := math.Abs(r.Cx - cx)
						if d < 1.5*IL {
							near_ = append(near_, nearObj{rest: r, d: d})
						}
					}
					anyUpTrue, anyUpFalse := false, false
					for _, o := range near_ {
						if o.chord != nil && o.chord.Up != nil {
							if *o.chord.Up {
								anyUpTrue = true
							} else {
								anyUpFalse = true
							}
						}
					}
					var ferm any = true
					if !above {
						ferm = "below"
					}
					for _, o := range near_ {
						if o.chord != nil {
							if above && o.chord.Up != nil && !*o.chord.Up && anyUpTrue {
								continue
							}
							if !above && o.chord.Up != nil && *o.chord.Up && anyUpFalse {
								continue
							}
							o.chord.Fermata = ferm
						} else if o.rest != nil {
							o.rest.Fermata = ferm
						}
					}
				}
			}
		}
	}
}

func meanB(g *GridB) float64 {
	if len(g.Pix) == 0 {
		return 0
	}
	return float64(g.Count()) / float64(len(g.Pix))
}

func rowsOf(g *GridB, y0, y1 int) *GridB {
	y0, y1 = maxI(0, y0), minI(g.H, y1)
	if y1 <= y0 {
		return NewGridB(g.W, 0)
	}
	out := NewGridB(g.W, y1-y0)
	copy(out.Pix, g.Pix[y0*g.W:y1*g.W])
	return out
}

func colsOf(g *GridB, x0, x1 int) *GridB {
	x0, x1 = maxI(0, x0), minI(g.W, x1)
	if x1 <= x0 {
		return NewGridB(0, g.H)
	}
	out := NewGridB(x1-x0, g.H)
	for y := 0; y < g.H; y++ {
		for x := x0; x < x1; x++ {
			out.Pix[y*out.W+(x-x0)] = g.At(y, x)
		}
	}
	return out
}

func anyRowFrac(g *GridB) float64 {
	if g.H == 0 {
		return 0
	}
	n := 0
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			if g.At(y, x) {
				n++
				break
			}
		}
	}
	return float64(n) / float64(g.H)
}

func anyAny(g *GridB) bool {
	for _, v := range g.Pix {
		if v {
			return true
		}
	}
	return false
}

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
