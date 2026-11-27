package ml

// find_chord_symbols (marks.py): аккордовые обозначения (D, F#m7, G(add9)/B, A7sus, N.C.),
// напечатанные над верхним станом системы (песенники, хор с фортепиано) -> MusicXML
// <harmony>. harmonyXML/fixChord — чистые функции (регулярные выражения), без OCR; тесты
// проверяют их напрямую. FindChordSymbols добавляет OCR-часть (полоса слов psm 11).

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
)

var chordRe = regexp.MustCompile(
	`^(N\.?C\.?|([A-H])([#b♯♭]?)((?:maj|Maj|M|min|mi|m|dim|aug|sus|add|ø|°|\+|[0-9()b#♯♭/,-])*)` +
		`(?:/([A-H])([#b♯♭]?))?)$`)

// kindPair — соответствие суффикса аккорда и MusicXML <kind> (marks.KIND, порядок важен:
// первое совпадение по префиксу суффикса).
var kindPairs = []struct{ suffix, kind string }{
	{"maj9", "major-ninth"}, {"maj7", "major-seventh"}, {"Maj7", "major-seventh"}, {"M7", "major-seventh"},
	{"m7b5", "half-diminished"}, {"ø", "half-diminished"}, {"dim7", "diminished-seventh"}, {"°7", "diminished-seventh"},
	{"dim", "diminished"}, {"°", "diminished"}, {"aug", "augmented"}, {"+", "augmented"}, {"m9", "minor-ninth"},
	{"m7", "minor-seventh"}, {"min7", "minor-seventh"}, {"m6", "minor-sixth"}, {"min", "minor"}, {"mi", "minor"},
	{"m", "minor"}, {"7sus", "suspended-fourth"}, {"sus2", "suspended-second"}, {"sus", "suspended-fourth"},
	{"13", "dominant-13th"}, {"11", "dominant-11th"}, {"9", "dominant-ninth"}, {"7", "dominant"},
	{"6", "major-sixth"}, {"5", "power"},
}

var accidentalAlter = map[string]int{"#": 1, "♯": 1, "b": -1, "♭": -1}

// harmonyXML — marks.harmony_xml: MusicXML <harmony> для аккордового обозначения
// (D, F#m7, G(add9)/B, A7sus, N.C.), или "" если строка не разбирается.
func harmonyXML(text string) string {
	t := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(text), "♯", "#"), "♭", "b")
	t = strings.ReplaceAll(t, " ", "")
	m := chordRe.FindStringSubmatch(t)
	if m == nil {
		return ""
	}
	if strings.HasPrefix(m[1], "N") {
		return `<harmony placement="above"><root><root-step>C</root-step></root><kind text="N.C.">none</kind></harmony>`
	}
	step, acc, suf, bstep, bacc := m[2], m[3], m[4], m[5], m[6]
	if step == "H" {
		step = "B"
	}
	alt := accidentalAlter[acc]
	kind := "major"
	for _, kv := range kindPairs {
		if strings.HasPrefix(suf, kv.suffix) {
			kind = kv.kind
			break
		}
	}
	x := `<harmony placement="above"><root><root-step>` + step + `</root-step>`
	if alt != 0 {
		x += fmt.Sprintf(`<root-alter>%d</root-alter>`, alt)
	}
	x += `</root>`
	x += `<kind text="` + xmlEscape(suf) + `">` + kind + `</kind>`
	if bstep != "" {
		ba := accidentalAlter[bacc]
		bs := bstep
		if bs == "H" {
			bs = "B"
		}
		x += `<bass><bass-step>` + bs + `</bass-step>`
		if ba != 0 {
			x += fmt.Sprintf(`<bass-alter>%d</bass-alter>`, ba)
		}
		x += `</bass>`
	}
	return x + `</harmony>`
}

var (
	chordFixSlashRe  = regexp.MustCompile(`^([A-G][#b]?)[il1|]([A-G])`)
	chordFixFFEndRe  = regexp.MustCompile(`(/[A-G])F$`)
	chordFixSlashFRe = regexp.MustCompile(`^([A-G][#b]?)/([A-G])F$`)
	chordFixEHRe     = regexp.MustCompile(`(/[A-G])[EH]$`)
	chordFixHeadEHRe = regexp.MustCompile(`^([A-G])[EH](m|7|$|/)`)
)

// fixChord — marks._fix_chord: обычные ошибки распознавания аккордовых обозначений (диез,
// прочитанный как E/H/#, слэш — как i/l/1, приклеенные надстрочные знаки).
func fixChord(t string) string {
	t = strings.Trim(strings.TrimSpace(t), ",;:")
	t = chordFixSlashRe.ReplaceAllString(t, "$1/$2")
	if strings.HasSuffix(t, "FF") {
		t = chordFixFFEndRe.ReplaceAllString(t, "$1#")
	}
	t = chordFixSlashFRe.ReplaceAllString(t, "$1/$2#")
	t = chordFixEHRe.ReplaceAllString(t, "$1#")
	if !strings.HasPrefix(t, "E") && !strings.HasPrefix(t, "H") {
		t = chordFixHeadEHRe.ReplaceAllString(t, "$1#$2")
	}
	t = strings.ReplaceAll(t, "NC", "N.C.")
	t = strings.ReplaceAll(t, "N.C", "N.C.")
	t = strings.ReplaceAll(t, "N.C..", "N.C.")
	return t
}

// bandWord — marks._band_words: (left, width, text, conf) слова из полосы аккордовых
// обозначений.
type bandWord struct {
	Left, Width int
	Text        string
	Conf        float64
}

// bandWords — OCR полосы аккордовых обозначений (psm 11, разреженный текст, белый список
// символов аккорда).
func bandWords(pix []uint8, w, h int) []bandWord {
	m := 12
	canvas, cw, ch := padCanvas(pix, w, h, m)
	path, err := grayToPNG(canvas, cw, ch)
	if err != nil {
		return nil
	}
	defer os.Remove(path)
	raw, err := tesseractTSVRaw(path, "eng", 11, "ABCDEFGHNmajdisugo0123456789#b/()+.")
	if err != nil {
		return nil
	}
	out := make([]bandWord, 0, len(raw))
	for _, r := range raw {
		out = append(out, bandWord{Left: r.Left - m, Width: r.Width, Text: r.Text, Conf: r.Conf})
	}
	return out
}

// FindChordSymbols — marks.find_chord_symbols: аккордовые обозначения над верхним станом
// каждой системы -> res.Directions (<harmony>); пропускает полосы, где большинство слов —
// не аккордовые обозначения (заголовок, куплет, слово выражения).
func FindChordSymbols(gray *Grid8, res *Result) int {
	type job struct {
		st   *MLStaff
		x0   int
		pix  []uint8
		w, h int
	}
	var jobs []job
	for _, system := range res.Systems {
		st := system[0]
		xm := float64(st.Left+st.Right) / 2
		top := st.LineY(0, xm)
		y0, y1 := int(math.Max(0, top-5.0*IL)), int(top-0.8*IL)
		x0 := int(float64(st.Left) + 3*IL)
		if y1-y0 < int(2*IL) {
			continue
		}
		pix, w, h := cropGrayPix(gray, y0, x0, y1, st.Right)
		if w == 0 || h == 0 {
			continue
		}
		// боксовые репетиционные знаки — не аккорды: забеливаем их площадь в кропе.
		pix = append([]uint8(nil), pix...)
		for _, b := range res.MarkBoxes {
			bx0, bx1, by0, by1 := int(b[0]), int(b[1]), int(b[2]), int(b[3])
			if by1 > y0 && by0 < y1 {
				clearPatchWhite(pix, w, h, maxI(0, by0-y0-2), maxI(0, by1-y0+3), maxI(0, bx0-x0-2), maxI(0, bx1-x0+3))
			}
		}
		jobs = append(jobs, job{st, x0, pix, w, h})
	}
	reads := parallelMap(jobs, func(j job) []bandWord { return bandWords(j.pix, j.w, j.h) })
	found := 0
	for i, j := range jobs {
		words := reads[i]
		var real []bandWord
		for _, w := range words {
			if len([]rune(stripNonWord(w.Text))) >= 1 {
				real = append(real, w)
			}
		}
		var good []bandWord
		for _, w := range real {
			fixed := fixChord(w.Text)
			if harmonyXML(fixed) != "" && (len([]rune(fixed)) >= 2 || w.Conf >= 60) {
				good = append(good, w)
			}
		}
		if len(real) == 0 || len(good) < 2 || float64(len(good)) < 0.6*float64(len(real)) {
			continue
		}
		for _, w := range words {
			t := fixChord(w.Text)
			ok := len([]rune(t)) >= 2 || w.Conf >= 60
			if !ok {
				continue
			}
			xml := harmonyXML(t)
			if xml == "" {
				continue
			}
			if res.Directions == nil {
				res.Directions = map[int][]Direction{}
			}
			res.Directions[j.st.ID] = append(res.Directions[j.st.ID], Direction{X: float64(j.x0 + w.Left), XML: xml})
			found++
		}
	}
	return found
}

func clearPatchWhite(pix []uint8, w, h, y0, y1, x0, x1 int) {
	y0, x0 = maxI(0, y0), maxI(0, x0)
	y1, x1 = minI(h, y1), minI(w, x1)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			pix[y*w+x] = 255
		}
	}
}
