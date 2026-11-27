package ml

// Перенос dieza_ml/lyrics.py:_header_lines/page_header — заголовок страницы (название,
// композитор, автор слов) из текста над первой системой, через tesseract psm 4 (таблица
// строк, а не одно слово за раз, как attach_lyrics). f всегда 1.0, orig==gray в текущем
// Go-конвейере (см. комментарий в начале marks.go).

import (
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type headerWord struct {
	Block, Par, Line         string
	Left, Top, Width, Height int
	Conf                     float64
	Text                     string
}

// parseHeaderTSV — как parseTesseractTSV (marks.go), но сохраняет block/par/line (колонки
// 2,3,4) для группировки слов в строки текста заголовка (lyrics._header_lines).
func parseHeaderTSV(out string) []headerWord {
	lines := strings.Split(out, "\n")
	var res []headerWord
	for _, line := range lines[1:] {
		p := strings.Split(line, "\t")
		if len(p) < 12 {
			continue
		}
		text := strings.TrimSpace(p[11])
		if text == "" {
			continue
		}
		conf, _ := strconv.ParseFloat(p[10], 64)
		if conf < 30 {
			continue
		}
		left, _ := strconv.Atoi(p[6])
		top, _ := strconv.Atoi(p[7])
		width, _ := strconv.Atoi(p[8])
		height, _ := strconv.Atoi(p[9])
		res = append(res, headerWord{p[2], p[3], p[4], left, top, width, height, conf, text})
	}
	return res
}

type headerLine struct {
	Text           string
	Conf           float64
	X0, X1, Y0, Y1 int
	H              float64
	Bold           bool
	SizeSp, TopSp  float64
	Align          string
	FromProbeA     bool // true -> первый зонд ('rus'), false -> второй ('eng+deu+lat')
}

var nonWordDigitHeaderRe = regexp.MustCompile(`[\p{L}]`)

// headerLinesOf — lyrics._header_lines: строки tesseract, разрезанные там, где широкий
// промежуток разделяет левый и правый текст (psm 4 — колонка слева композитора/справа текста
// или наоборот, как в двуколонных изданиях).
func headerLinesOf(pngPath, lang string) []headerLine {
	out, err := tesseractHeaderRun(pngPath, lang)
	if err != nil {
		return nil
	}
	rows := map[[3]string][]headerWord{}
	var rowKeys [][3]string
	for _, w := range out {
		k := [3]string{w.Block, w.Par, w.Line}
		if _, ok := rows[k]; !ok {
			rowKeys = append(rowKeys, k)
		}
		rows[k] = append(rows[k], w)
	}
	var result []headerLine
	for _, k := range rowKeys {
		words := rows[k]
		sort.Slice(words, func(i, j int) bool {
			if words[i].Left != words[j].Left {
				return words[i].Left < words[j].Left
			}
			return words[i].Top < words[j].Top
		})
		heights := make([]float64, len(words))
		for i, w := range words {
			heights[i] = float64(w.Height)
		}
		hmed := MedianF(heights)
		blocks := [][]headerWord{{words[0]}}
		for _, w := range words[1:] {
			prev := blocks[len(blocks)-1][len(blocks[len(blocks)-1])-1]
			if float64(w.Left-(prev.Left+prev.Width)) > 3*hmed {
				blocks = append(blocks, []headerWord{w})
			} else {
				blocks[len(blocks)-1] = append(blocks[len(blocks)-1], w)
			}
		}
		for _, B := range blocks {
			texts := make([]string, len(B))
			sumConf := 0.0
			x0, x1, y0, y1 := B[0].Left, B[0].Left+B[0].Width, B[0].Top, B[0].Top+B[0].Height
			hs := make([]float64, len(B))
			for i, w := range B {
				texts[i] = w.Text
				sumConf += w.Conf
				if w.Left < x0 {
					x0 = w.Left
				}
				if w.Left+w.Width > x1 {
					x1 = w.Left + w.Width
				}
				if w.Top < y0 {
					y0 = w.Top
				}
				if w.Top+w.Height > y1 {
					y1 = w.Top + w.Height
				}
				hs[i] = float64(w.Height)
			}
			text := strings.Join(texts, " ")
			conf := sumConf / float64(len(B))
			if conf < 50 || len(nonWordDigitHeaderRe.FindAllString(text, -1)) < 3 {
				continue
			}
			result = append(result, headerLine{Text: text, Conf: conf, X0: x0, X1: x1, Y0: y0, Y1: y1, H: MedianF(hs)})
		}
	}
	return result
}

// tesseractHeaderRun — psm 4 (таблица: несколько колонок текста на странице), в отличие от
// marks.go-шного tesseractTSV (psm по умолчанию для одного слова/фразы) — отдельная функция,
// т.к. нужна полная TSV-строка с block/par/line, которую общий tsvWord не хранит.
func tesseractHeaderRun(pngPath, lang string) ([]headerWord, error) {
	return runTesseractRawTSV(pngPath, lang, 4)
}

func runTesseractRawTSV(pngPath, lang string, psm int) ([]headerWord, error) {
	args := []string{pngPath, "stdout"}
	if dir := tessdataDir(); dir != "" {
		args = append(args, "--tessdata-dir", dir)
	}
	args = append(args, "-l", lang, "--psm", strconv.Itoa(psm), "-c", "tessedit_create_tsv=1")
	cmd := exec.Command("tesseract", args...)
	cmd.Env = tessEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseHeaderTSV(string(out)), nil
}

// ------------------------------------------------------------------ page_header

// PageHeader — lyrics.page_header: название/композитор/автор слов из текста над первой
// системой. gray — страница (orig==gray, f=1.0 в текущем Go-конвейере). Возвращает nil, когда
// над первой системой слишком мало места для заголовка (как Python {} -> falsy).
func PageHeader(gray *Grid8, res *Result) map[string]any {
	if len(res.Systems) == 0 {
		return nil
	}
	st := res.Systems[0][0]
	top := int(st.LineY(0, float64(st.Left+st.Right)/2) - 4*IL)
	if top < 40 {
		return nil
	}
	if top > gray.H {
		top = gray.H
	}
	// Не из Python: строка «муз. … / сл. …» часто стоит вплотную над системой (ближе 4 интерлайнов) и обрезалась.
	// OCR идёт по более низкой границе, но ниже прежней строки принимаются только строки с пометкой автора.
	top2 := int(st.LineY(0, float64(st.Left+st.Right)/2) - 1.6*IL)
	if top2 < top {
		top2 = top
	}
	if top2 > gray.H {
		top2 = gray.H
	}
	pngPath, err := grayToPNG(gray.Pix[:top2*gray.W], gray.W, top2)
	if err != nil {
		return nil
	}
	defer os.Remove(pngPath)

	a := headerLinesOf(pngPath, "rus")
	for i := range a {
		a[i].FromProbeA = true
	}
	b := headerLinesOf(pngPath, "eng+deu+lat")
	var lines []headerLine
	sameRegion := func(L, M headerLine) bool {
		ox := minI(L.X1, M.X1) - maxI(L.X0, M.X0)
		oy := minI(L.Y1, M.Y1) - maxI(L.Y0, M.Y0)
		return float64(ox) > 0.5*float64(L.X1-L.X0) && float64(oy) > 0.5*float64(L.Y1-L.Y0)
	}
	all := append(append([]headerLine{}, a...), b...)
	for _, L := range all {
		other := b
		if !L.FromProbeA {
			other = a
		}
		keep := true
		for _, M := range other {
			if !sameRegion(L, M) {
				continue
			}
			winsOverRival := L.Conf > M.Conf || (L.Conf == M.Conf && L.FromProbeA)
			if !winsOverRival {
				keep = false
				break
			}
		}
		if keep {
			lines = append(lines, L)
		}
	}
	var kept []headerLine
	for _, L := range lines {
		if L.Y1 > top && !headerAuthorRe.MatchString(strings.TrimSpace(L.Text)) {
			continue
		}
		kept = append(kept, L)
	}
	lines = kept
	if len(lines) == 0 {
		return nil
	}
	ilOrig := IL // f=1.0
	ink := NewGridB(gray.W, top2)
	for y := 0; y < top2; y++ {
		for x := 0; x < gray.W; x++ {
			ink.Pix[y*gray.W+x] = gray.At(y, x) < 128
		}
	}
	W := gray.W
	for i := range lines {
		L := &lines[i]
		runs := strokeRunLengths(ink, L.Y0, L.Y1, L.X0, L.X1)
		L.Bold = len(runs) > 0 && float64(medianInt(runs))/float64(maxI(1, L.Y1-L.Y0)) > 0.13
		L.SizeSp = float64(L.Y1-L.Y0) / ilOrig
		L.TopSp = float64(L.Y0) / ilOrig
		cx := float64(L.X0+L.X1) / 2
		switch {
		case cx > 0.6*float64(W):
			L.Align = "right"
		case cx < 0.4*float64(W):
			L.Align = "left"
		default:
			L.Align = "center"
		}
	}
	titleIdx := 0
	for i := 1; i < len(lines); i++ {
		a2 := lines[i].Conf >= 70 && len([]rune(lines[i].Text)) >= 4
		b2 := lines[titleIdx].Conf >= 70 && len([]rune(lines[titleIdx].Text)) >= 4
		if (a2 && !b2) || (a2 == b2 && lines[i].H > lines[titleIdx].H) {
			titleIdx = i
		}
	}
	out := map[string]any{
		"title": lines[titleIdx].Text,
		"page": map[string]float64{
			"w_sp": float64(gray.W) / ilOrig, "h_sp": float64(gray.H) / ilOrig,
			"il_mm": ilOrig * 25.4 / 300, "left_sp": float64(st.Left) / IL,
			"right_sp": (float64(gray.W) - float64(st.Right)) / IL,
		},
	}
	sortedLines := append([]headerLine{}, lines...)
	sort.Slice(sortedLines, func(i, j int) bool { return sortedLines[i].Y0 < sortedLines[j].Y0 })
	var outLines []map[string]any
	for _, L := range sortedLines {
		role := ""
		if L.Text == lines[titleIdx].Text {
			role = "title"
		}
		outLines = append(outLines, map[string]any{
			"text": L.Text, "align": L.Align, "bold": L.Bold,
			"size_sp": math.Round(L.SizeSp*100) / 100, "top_sp": math.Round(L.TopSp*100) / 100, "role": role,
		})
	}
	out["lines"] = outLines
	var composer, lyricist, subtitle strings.Builder
	for i, L := range lines {
		if i == titleIdx {
			continue
		}
		cx := float64(L.X0+L.X1) / 2
		var target *strings.Builder
		var role string
		switch {
		case cx > 0.6*float64(W):
			target, role = &composer, "composer"
		case cx < 0.4*float64(W):
			target, role = &lyricist, "lyricist"
		default:
			target, role = &subtitle, "subtitle"
		}
		if target.Len() > 0 {
			target.WriteByte(' ')
		}
		target.WriteString(L.Text)
		for _, ol := range outLines {
			if ol["text"] == L.Text && ol["role"] == "" {
				ol["role"] = role
			}
		}
	}
	if composer.Len() > 0 {
		out["composer"] = strings.TrimSpace(composer.String())
	}
	if lyricist.Len() > 0 {
		out["lyricist"] = strings.TrimSpace(lyricist.String())
	}
	if subtitle.Len() > 0 {
		out["subtitle"] = strings.TrimSpace(subtitle.String())
	}
	return out
}

// headerAuthorRe — строка заголовка с пометкой автора («муз. П. Чеснокова», «сл. …», «Music by …»).
var headerAuthorRe = regexp.MustCompile(`(?i)^(муз|сл|слова|текст|стихи|обр|аранж|перел|music|words|lyrics|text|arr|composed|harm)[\.\s:]`)
