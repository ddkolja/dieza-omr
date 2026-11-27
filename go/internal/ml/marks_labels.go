package ml

// find_staff_labels (marks.py): подписи партий слева от стана (TENOR SOLO., Accomp.,
// Сопрано, С., Vl. I ...), а также имена, напечатанные над/под станом или между станами
// рояльной скобки, через OCR + сопоставление со словарём инструментов/голосов
// (internal/knowledge). См. комментарий в marks.go про orig/f (здесь всегда gray/1.0) и
// соглашение о границах Component.

import (
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"dieza-omr/internal/knowledge"
)

// tessLines — lyrics._tess_lines: строки текста в кропе (tesseract, блочный режим), каждая
// со своей средней уверенностью (группировка по block/par/line_num из TSV).
func tessLines(pix []uint8, w, h int, langs string, psm int, whitelist string) []tsvWord {
	m := maxI(10, h/6)
	canvas, cw, ch := padCanvas(pix, w, h, m)
	path, err := grayToPNG(canvas, cw, ch)
	if err != nil {
		return nil
	}
	defer os.Remove(path)
	words, err := tesseractTSVRaw(path, langs, psm, whitelist)
	if err != nil {
		return nil
	}
	type acc struct {
		text  string
		confs []float64
	}
	accs := map[[3]string]*acc{}
	var order [][3]string
	for _, row := range words {
		key := row.lineKey
		a, ok := accs[key]
		if !ok {
			a = &acc{}
			accs[key] = a
			order = append(order, key)
		}
		a.text = strings.TrimSpace(a.text + " " + row.Text)
		a.confs = append(a.confs, row.Conf)
	}
	out := make([]tsvWord, 0, len(order))
	for _, key := range order {
		a := accs[key]
		sum := 0.0
		for _, c := range a.confs {
			sum += c
		}
		out = append(out, tsvWord{Text: a.text, Conf: sum / float64(len(a.confs))})
	}
	return out
}

// rawTSVWord — строка TSV с её line-ключом (block,par,line_num) — нужен tessLines для
// группировки слов в строки текста.
type rawTSVWord struct {
	tsvWord
	lineKey [3]string
}

// runTesseract — выполняет tesseract на уже сохранённом PNG, возвращает сырой stdout.
func runTesseract(args []string) (string, error) {
	cmd := exec.Command("tesseract", args...)
	cmd.Env = tessEnv()
	out, err := cmd.Output()
	return string(out), err
}

func tesseractTSVRaw(pngPath, lang string, psm int, whitelist string) ([]rawTSVWord, error) {
	args := []string{pngPath, "stdout", "-l", lang, "--psm", strconv.Itoa(psm), "-c", "tessedit_create_tsv=1"}
	if whitelist != "" {
		args = append(args, "-c", "tessedit_char_whitelist="+whitelist)
	}
	out, err := runTesseract(args)
	if err != nil {
		return nil, err
	}
	var res []rawTSVWord
	for _, line := range strings.Split(out, "\n")[1:] {
		p := strings.Split(line, "\t")
		if len(p) < 12 {
			continue
		}
		text := strings.TrimSpace(p[11])
		conf, _ := strconv.ParseFloat(p[10], 64)
		if text == "" || conf < 0 {
			continue
		}
		res = append(res, rawTSVWord{tsvWord{Text: text, Conf: conf}, [3]string{p[2], p[3], p[4]}})
	}
	return res, nil
}

var nonWordRe = regexp.MustCompile(`[^\p{L}\p{N}_]`)
var nonWordSplitRe = regexp.MustCompile(`[^\p{L}\p{N}_]+`)
var voiceInitialRe = regexp.MustCompile(`^\s*[СATБSBCАТ]\.?\s*$`)

func stripNonWord(s string) string { return nonWordRe.ReplaceAllString(s, "") }

var voiceInitialMap = map[string]string{"C": "С.", "S": "С.", "A": "А.", "T": "Т.", "B": "Б."}

func voiceInitialText(letters string) string {
	if v, ok := voiceInitialMap[letters]; ok {
		return v
	}
	return letters + "."
}

// FindStaffLabels — marks.find_staff_labels: res.StaffLabels[staff.id] = (instrument id,
// исходный текст), из подписи слева от стана, а для piano/organ/голосов — также из
// подписей над/под станом и между станами рояльной скобки.
func FindStaffLabels(gray *Grid8, res *Result) {
	if res.StaffLabels == nil {
		res.StaffLabels = map[int]StaffLabelInfo{}
	}
	type job struct {
		st      *MLStaff
		pix     []uint8
		w, h    int
	}
	var jobs []job
	for _, system := range res.Systems {
		for _, st := range system {
			x1 := float64(st.Left) - 1.4*IL
			x0 := math.Max(0, x1-10*IL)
			if x1-x0 < 1.5*IL {
				continue
			}
			y0 := math.Max(0, st.LineY(0, float64(st.Left))-1.2*IL)
			y1 := st.LineY(4, float64(st.Left)) + 1.2*IL
			pix, w, h := cropGrayPix(gray, int(y0), int(x0), int(y1)+1, int(x1)+1)
			if w == 0 || h == 0 || !darkFracAtLeast(pix, 0.003) {
				continue
			}
			jobs = append(jobs, job{st, pix, w, h})
		}
	}
	reads := parallelMap(jobs, func(j job) []tsvWord {
		lines := tessLines(j.pix, j.w, j.h, "eng+rus", 6, "")
		hasWord := false
		for _, l := range lines {
			if len([]rune(stripNonWord(l.Text))) >= 2 {
				hasWord = true
				break
			}
		}
		if !hasWord && darkFracAtLeast(j.pix, 0) {
			one := tessLines(j.pix, j.w, j.h, "rus+eng", 10, "САТБSATBCB")
			lines = append(one, lines...)
		}
		return lines
	})
	for i, j := range jobs {
		lines := append([]tsvWord(nil), reads[i]...)
		sort.SliceStable(lines, func(a, b int) bool { return lines[a].Conf > lines[b].Conf })
		for _, l := range lines {
			if l.Conf < 40 {
				continue
			}
			letters := stripNonWord(l.Text)
			if len([]rune(letters)) < 2 && !voiceInitialRe.MatchString(l.Text) {
				continue
			}
			text := l.Text
			if len([]rune(letters)) == 1 {
				text = voiceInitialText(letters)
			}
			it := knowledge.InstrumentOfLabel(text, 0.75)
			if it != nil {
				res.StaffLabels[j.st.ID] = StaffLabelInfo{it.ID, text}
				break
			}
		}
	}

	// Подписи над/под станом (SOPRANO above, ALTO below общего стана) и между станами
	// рояльной скобки ('Piano').
	type extraJob struct {
		st    *MLStaff
		where string
		pix   []uint8
		w, h  int
	}
	var extra []extraJob
	for _, system := range res.Systems {
		for k, st := range system {
			top, bot := st.LineY(0, float64(st.Left)), st.LineY(4, float64(st.Left))
			xa, xb := math.Max(0, float64(st.Left)-2*IL), float64(st.Left)+8*IL
			spots := [2]struct {
				where  string
				ya, yb float64
			}{{"above", top - 2.6*IL, top - 0.4*IL}, {"below", bot + 0.4*IL, bot + 2.6*IL}}
			for _, sp := range spots {
				pix, w, h := cropGrayPix(gray, int(math.Max(0, sp.ya)), int(xa), int(sp.yb)+1, int(xb)+1)
				if w > 0 && h > 0 && darkFracAtLeast(pix, 0.01) {
					extra = append(extra, extraJob{st, sp.where, pix, w, h})
				}
			}
			if k+1 < len(system) {
				nxt := system[k+1]
				ya, yb := bot, nxt.LineY(0, float64(nxt.Left))
				x0 := math.Max(0, float64(st.Left)-10*IL)
				x1 := float64(st.Left) - 1.4*IL
				pix, w, h := cropGrayPix(gray, int(ya), int(x0), int(yb)+1, int(x1)+1)
				if w > 0 && h > 0 && darkFracAtLeast(pix, 0.003) {
					extra = append(extra, extraJob{st, "between", pix, w, h})
				}
			}
		}
	}
	extraReads := parallelMap(extra, func(j extraJob) []tsvWord {
		return tessLines(j.pix, j.w, j.h, "eng+rus", 6, "")
	})
	allowedExtra := map[string]bool{"soprano": true, "mezzo": true, "alto": true, "tenor": true,
		"baritone": true, "bass": true, "piano": true, "organ": true}
	for i, j := range extra {
		for _, l := range extraReads[i] {
			if l.Conf < 55 {
				continue
			}
			for _, w := range nonWordSplitRe.Split(l.Text, -1) {
				if len([]rune(w)) < 4 {
					continue
				}
				it := knowledge.InstrumentOfLabel(w, 0.9)
				if it == nil || !allowedExtra[it.ID] {
					continue
				}
				switch j.where {
				case "between":
					if it.ID == "piano" || it.ID == "organ" {
						if _, ok := res.StaffLabels[j.st.ID]; !ok {
							res.StaffLabels[j.st.ID] = StaffLabelInfo{it.ID, w}
						}
					}
				case "above":
					res.StaffLabels[j.st.ID] = StaffLabelInfo{it.ID, w}
				default: // below
					if _, ok := res.StaffLabels[j.st.ID]; !ok {
						res.StaffLabels[j.st.ID] = StaffLabelInfo{it.ID, w}
					}
				}
			}
		}
	}
}

func darkFracAtLeast(pix []uint8, min float64) bool {
	if len(pix) == 0 {
		return false
	}
	dark := 0
	for _, v := range pix {
		if v < 128 {
			dark++
		}
	}
	return float64(dark)/float64(len(pix)) >= min
}
