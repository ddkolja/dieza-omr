package ml

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Сопоставление динамики по скелету штрихов: не зависит от толщины шрифта (шаблоны жирные
// курсивные, в печати встречается и тонкий прямой шрифт — IoU масок для него ~0.3).

// thinZS — утончение Zhang–Suen бинарной маски h×w до линии в 1 пиксель.
func thinZS(src []bool, w, h int) []bool {
	W, H := w+2, h+2
	g := make([]bool, W*H)
	for y := 0; y < h; y++ {
		copy(g[(y+1)*W+1:(y+1)*W+1+w], src[y*w:(y+1)*w])
	}
	type pt struct{ i int }
	for changed := true; changed; {
		changed = false
		for step := 0; step < 2; step++ {
			var del []int
			for y := 1; y < H-1; y++ {
				for x := 1; x < W-1; x++ {
					i := y*W + x
					if !g[i] {
						continue
					}
					p2, p3, p4, p5 := g[i-W], g[i-W+1], g[i+1], g[i+W+1]
					p6, p7, p8, p9 := g[i+W], g[i+W-1], g[i-1], g[i-W-1]
					n := b2i(p2) + b2i(p3) + b2i(p4) + b2i(p5) + b2i(p6) + b2i(p7) + b2i(p8) + b2i(p9)
					if n < 2 || n > 6 {
						continue
					}
					seq := []bool{p2, p3, p4, p5, p6, p7, p8, p9, p2}
					a := 0
					for k := 0; k < 8; k++ {
						if !seq[k] && seq[k+1] {
							a++
						}
					}
					if a != 1 {
						continue
					}
					if step == 0 {
						if (p2 && p4 && p6) || (p4 && p6 && p8) {
							continue
						}
					} else if (p2 && p4 && p8) || (p2 && p6 && p8) {
						continue
					}
					del = append(del, i)
				}
			}
			for _, i := range del {
				g[i] = false
				changed = true
			}
		}
	}
	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		copy(out[y*w:(y+1)*w], g[(y+1)*W+1:(y+1)*W+1+w])
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// distMap — расстояние (хэмминг-подобное, 3-4 chamfer) до ближайшего True; без True — большое.
func distMap(m []bool, w, h int) []float32 {
	const inf = 1e6
	d := make([]float32, w*h)
	for i, v := range m {
		if v {
			d[i] = 0
		} else {
			d[i] = inf
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			v := d[i]
			if x > 0 && d[i-1]+1 < v {
				v = d[i-1] + 1
			}
			if y > 0 {
				if d[i-w]+1 < v {
					v = d[i-w] + 1
				}
				if x > 0 && d[i-w-1]+1.4 < v {
					v = d[i-w-1] + 1.4
				}
				if x < w-1 && d[i-w+1]+1.4 < v {
					v = d[i-w+1] + 1.4
				}
			}
			d[i] = v
		}
	}
	for y := h - 1; y >= 0; y-- {
		for x := w - 1; x >= 0; x-- {
			i := y*w + x
			v := d[i]
			if x < w-1 && d[i+1]+1 < v {
				v = d[i+1] + 1
			}
			if y < h-1 {
				if d[i+w]+1 < v {
					v = d[i+w] + 1
				}
				if x < w-1 && d[i+w+1]+1.4 < v {
					v = d[i+w+1] + 1.4
				}
				if x > 0 && d[i+w-1]+1.4 < v {
					v = d[i+w-1] + 1.4
				}
			}
			d[i] = v
		}
	}
	return d
}

type skel struct {
	pts  [][2]int // x,y скелета
	dist []float32
	w, h int
}

func newSkel(mask []bool, w, h int) *skel {
	t := thinZS(mask, w, h)
	s := &skel{w: w, h: h, dist: distMap(t, w, h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if t[y*w+x] {
				s.pts = append(s.pts, [2]int{x, y})
			}
		}
	}
	return s
}

// score — доля точек a в пределах tol от скелета b и наоборот (со сдвигом bx относительно a),
// итог — минимум двух долей (требуем совпадение в обе стороны).
func skelScore(a, b *skel, off int, tol float32) float64 {
	hit := func(p, q *skel, dx int) float64 {
		if len(p.pts) == 0 {
			return 0
		}
		n := 0
		for _, pt := range p.pts {
			x, y := pt[0]+dx, pt[1]
			if x < 0 || x >= q.w || y < 0 || y >= q.h {
				continue
			}
			if q.dist[y*q.w+x] <= tol {
				n++
			}
		}
		return float64(n) / float64(len(p.pts))
	}
	// a в координатах b: x_b = x_a + off ; b в координатах a: x_a = x_b - off
	return math.Min(hit(a, b, off), hit(b, a, -off))
}

// matchDynamicSkel — лучшая динамика по скелету -> (имя, оценка 0..1).
func matchDynamicSkel(mask []bool, h, w int) (string, float64) {
	templates := dynamicsTemplates()
	if len(templates) == 0 {
		return "", 0
	}
	a := newSkel(mask, w, h)
	if len(a.pts) < 8 {
		return "", 0
	}
	tol := float32(math.Max(2.0, 0.09*float64(h)))
	bestName, best := "", 0.0
	perName := map[string]float64{}
	defer func() {
		if os.Getenv("DIEZA_DEBUG") == "2" {
			fmt.Printf("  cands %v\n", perName)
		}
	}()
	for name, t := range templates {
		sw := int(math.Round(float64(t.W) * float64(h) / float64(t.H)))
		if sw < 1 || !(0.7*float64(w) <= float64(sw) && float64(sw) <= 1.4*float64(w)) {
			continue
		}
		tt := resizeBoolBilinear(t.Pix, t.W, t.H, sw, h)
		b := newSkel(tt, sw, h)
		for off := -4; off <= 4; off += 2 {
			if sc := skelScore(a, b, off, tol); sc > perName[name] {
				perName[name] = sc
			}
			if sc := skelScore(a, b, off, tol); sc > best || (sc == best && name < bestName) {
				best, bestName = sc, name
			}
		}
	}
	return bestName, best
}

var dynNameRe = regexp.MustCompile(`^(p{1,3}|mp|mf|f{1,3}|sfz?|fp|sfp|rfz?)$`)

// ocrDynamic — запасной способ для шрифтов, не похожих на шаблоны: tesseract по кропу
// с белым списком букв динамики. Возвращает имя или "".
func ocrDynamic(gray *Grid8, x0, y0, x1, y1 int) string {
	w, h := x1-x0, y1-y0
	if w < 4 || h < 4 {
		return ""
	}
	crop := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		copy(crop[y*w:(y+1)*w], gray.Pix[(y0+y)*gray.W+x0:(y0+y)*gray.W+x1])
	}
	const k = 3
	big, bw, bh := resizeGrayToSize(crop, w, h, w*k, h*k)
	lines := tessLines(big, bw, bh, "eng", 7, "mpfrsz")
	if os.Getenv("DIEZA_DEBUG") == "3" {
		p, _ := grayToPNG(big, bw, bh)
		dir := filepath.Join(os.TempDir(), "omr-dbg")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Printf("  ocr debug dir: %v\n", err)
		} else if err := os.Rename(p, filepath.Join(dir, fmt.Sprintf("crop_%d_%d.png", x0, y0))); err != nil {
			fmt.Printf("  ocr debug crop: %v\n", err)
		}
		fmt.Printf("  ocr %d %d %v\n", x0, y0, lines)
	}
	if len(lines) != 1 {
		return ""
	}
	txt := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lines[0].Text), " ", ""))
	if dynNameRe.MatchString(txt) && len(txt) >= 2 && lines[0].Conf >= 40 {
		return txt
	}
	return ""
}

// addDynamic добавляет динамику name в Directions стана st (как FindMarks).
func addDynamic(res *Result, st *MLStaff, name string, x0, y0, x1, y1 int) {
	plc := "above"
	if float64(y1) >= st.LineY(2, float64(x0)) {
		plc = "below"
	}
	dy := roundI((st.LineY(0, float64(x0)) - float64(y1)) / IL * 10)
	xmlStr := fmt.Sprintf(`<direction placement="%s"><direction-type><dynamics default-y="%d"><%s/></dynamics></direction-type></direction>`,
		plc, dy, name)
	if res.Directions == nil {
		res.Directions = map[int][]Direction{}
	}
	res.Directions[st.ID] = append(res.Directions[st.ID], Direction{X: float64(x0), XML: xmlStr})
}

// headEndX — правый край последнего ключа/знаков/размера стана (0 если ничего не найдено).
func headEndX(res *Result, staffID int) int {
	end := 0
	for _, kindMap := range [3]map[int][]*Obj{res.Clefs, res.Keys, res.Timesig} {
		for _, o := range kindMap[staffID] {
			if int(o.X1) > end {
				end = int(o.X1)
			}
		}
	}
	return end
}

var cyrWordRe = regexp.MustCompile(`^[А-Яа-яЁё]{2,}$`)

// looksCyrillicSyllable — кроп читается как кириллический слог/слово (rus OCR): тогда это текст под
// нотами, а не выразительное слово (cresc., rit., mor. ...), которое пишут латиницей/итальянским.
func looksCyrillicSyllable(pix []uint8, w, h int) bool {
	text, conf := ocrOne(pix, w, h, "rus")
	text = strings.TrimSpace(text)
	if os.Getenv("DIEZA_DEBUG") == "6" {
		fmt.Printf("rus %q %.0f\n", text, conf)
	}
	return conf >= 50 && cyrWordRe.MatchString(text)
}
