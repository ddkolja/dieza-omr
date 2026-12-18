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
	"math"
	"sort"
	"strings"
	"unicode"
)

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
