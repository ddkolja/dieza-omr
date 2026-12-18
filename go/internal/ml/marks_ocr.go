package ml

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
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
