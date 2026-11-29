package ml

// Перенос dieza_ml/lyrics.py:_match_dynamic/find_marks: динамические обозначения (p, pp,
// mf, sfz ...) рядом со станами — шаблонное сопоставление формы глифа с models/
// dynamics-templates.npz (уже на сервере, путь — OMR_LEX_DIR/dynamics-templates.npz).
//
// Хотя find_marks физически живёт в lyrics.py, он не текст под нотами, а продолжение
// marks.py (словесные/динамические обозначения над/под станом) — поэтому использует ту же
// Component/cropGrayPix-инфраструктуру, что и marks.go, без зависимости от attach_lyrics.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// maxDynHeightIL — наибольшая высота рамки динамики в интервалах: курсивная «f» с нижним выносным ≈ 2.7.
const maxDynHeightIL = 3.0

var (
	dynTemplatesOnce sync.Once
	dynTemplates     map[string]*GridB
)

// dynamicsTemplates — lyrics._DYN_T: models/dynamics-templates.npz, читается один раз за
// жизнь процесса (как Python module-level кэш) — шаблоны одни и те же для всех прогонов.
func dynamicsTemplates() map[string]*GridB {
	dynTemplatesOnce.Do(func() {
		dir := lexModelsDir()
		if dir == "" {
			dynTemplates = nil
			return
		}
		dynTemplates, _ = loadDynamicsTemplates(filepath.Join(dir, "dynamics-templates.npz"))
	})
	return dynTemplates
}

// resizeBoolBilinear — Image.resize(..., Image.BILINEAR) приближение для бинарной маски
// шаблона: билинейно ресэмплим float (0/1), порог > 0.5 на выходе (как у resizeGray/marks.go,
// только на bool-входе вместо uint8 0..255).
func resizeBoolBilinear(pix []bool, w, h, nw, nh int) []bool {
	gray := make([]uint8, w*h)
	for i, v := range pix {
		if v {
			gray[i] = 255
		}
	}
	g2, _, _ := resizeGrayToSize(gray, w, h, nw, nh)
	out := make([]bool, len(g2))
	for i, v := range g2 {
		out[i] = v >= 128
	}
	return out
}

// resizeGrayToSize — как resizeGray (marks.go), но с целевым размером напрямую, а не
// множителем масштаба (нужно для шаблонов динамики: целевая высота h задана тем боксом,
// который мы сопоставляем, а не пропорцией оригинала).
func resizeGrayToSize(pix []uint8, w, h, nw, nh int) ([]uint8, int, int) {
	if nw <= 0 {
		nw = 1
	}
	if nh <= 0 {
		nh = 1
	}
	sx := float64(w) / float64(nw)
	sy := float64(h) / float64(nh)
	out := make([]uint8, nw*nh)
	for y := 0; y < nh; y++ {
		fy := (float64(y)+0.5)*sy - 0.5
		y0 := int(math.Floor(fy))
		dy := fy - float64(y0)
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
			fx := (float64(x)+0.5)*sx - 0.5
			x0 := int(math.Floor(fx))
			dx := fx - float64(x0)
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

// matchDynamic — lyrics._match_dynamic: сопоставление формы bold-italic динамического
// обозначения с шаблонами -> (имя, оценка IoU по лучшему сдвигу).
func matchDynamic(mask []bool, h, w int) (string, float64) {
	templates := dynamicsTemplates()
	if len(templates) == 0 {
		return "", 0
	}
	bestName, bestScore := "", 0.0
	names := make([]string, 0, len(templates))
	for n := range templates {
		names = append(names, n)
	}
	sort.Strings(names) // детерминированный порядок перебора (max при равенстве — первый)
	for _, name := range names {
		t := templates[name]
		th, tw := t.H, t.W
		if th == 0 {
			continue
		}
		sw := int(math.Round(float64(tw) * float64(h) / float64(th)))
		if sw < 1 {
			sw = 1
		}
		if !(0.55*float64(w) <= float64(sw) && float64(sw) <= 1.25*float64(w)) {
			continue
		}
		tt := resizeBoolBilinear(t.Pix, tw, th, sw, h)
		W := w
		if sw > W {
			W = sw
		}
		small := w
		if sw < small {
			small = sw
		}
		for off := 0; off <= W-small; off += 2 {
			A := make([]bool, h*W)
			B := make([]bool, h*W)
			if sw <= w {
				for y := 0; y < h; y++ {
					copy(A[y*W:y*W+w], mask[y*w:(y+1)*w])
					copy(B[y*W+off:y*W+off+sw], tt[y*sw:(y+1)*sw])
				}
			} else {
				for y := 0; y < h; y++ {
					copy(A[y*W+off:y*W+off+w], mask[y*w:(y+1)*w])
					copy(B[y*W:y*W+sw], tt[y*sw:(y+1)*sw])
				}
			}
			andN, orN := 0, 0
			for i := range A {
				if A[i] && B[i] {
					andN++
				}
				if A[i] || B[i] {
					orN++
				}
			}
			if orN == 0 {
				continue
			}
			sc := float64(andN) / float64(orN)
			if sc > bestScore {
				bestName, bestScore = name, sc
			}
		}
	}
	return bestName, bestScore
}

// FindMarks — lyrics.find_marks: динамика (p, pp, mf ...) рядом со станами -> res.Directions
// (словесные обозначения cresc./rit. читает marks.FindWords, не эта функция). gray/cls —
// нормализованная страница (f=1.0, orig=gray в текущем Go-конвейере без normalize_page —
// см. комментарий в начале marks.go).
func FindMarks(gray, cls *Grid8, res *Result) {
	W, H := gray.W, gray.H
	ink := NewGridB(W, H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 150
	}
	textClasses := map[uint8]bool{}
	for _, id := range []uint8{ClassText, ClassOther, ClassClefF, ClassClefG, ClassTimesig,
		ClassKeyFlat, ClassKeySharp, ClassDot, ClassFlat, ClassBeam} {
		textClasses[id] = true
	}
	M := NewGridB(W, H)
	for i, v := range cls.Pix {
		M.Pix[i] = ink.Pix[i] && textClasses[v]
	}
	for _, b := range res.TextBoxes {
		x0, x1, y0, y1 := int(b[0]), int(b[1]), int(b[2]), int(b[3])
		y0, x0 = maxI(0, y0-3), maxI(0, x0-3)
		y1, x1 = minI(H, y1+3), minI(W, x1+3)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				M.Pix[y*W+x] = false
			}
		}
	}
	for _, st := range res.Staves {
		y0 := int(st.LineY(0, float64(st.Left)) - 0.6*IL)
		y1 := int(st.LineY(4, float64(st.Left)) + 0.6*IL)
		y0, y1 = maxI(0, y0), minI(H, y1)
		x0, x1 := maxI(0, st.Left), minI(W, st.Right)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				M.Pix[y*W+x] = false
			}
		}
	}
	cs, lab := Components(M)
	sort.Slice(cs, func(i, j int) bool { return cs[i].X0 < cs[j].X0 }) // Python: key=lambda c: c[1] (x0)
	var filtered []Component
	for _, c := range cs {
		if c.Cnt >= 15 {
			filtered = append(filtered, c)
		}
	}
	type group struct{ Y0, X0, Y1, X1 int }
	var groups []*group
	for _, c := range filtered {
		placed := false
		for _, g := range groups {
			if float64(c.X0-g.X1) < 0.5*IL && float64(minI(g.Y1, c.Y1)-maxI(g.Y0, c.Y0)) > -0.2*IL {
				g.Y0, g.X0 = minI(g.Y0, c.Y0), minI(g.X0, c.X0)
				g.Y1, g.X1 = maxI(g.Y1, c.Y1), maxI(g.X1, c.X1)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, &group{c.Y0, c.X0, c.Y1, c.X1})
		}
	}
	debug := os.Getenv("DIEZA_DEBUG") != ""
	for _, g := range groups {
		y0, x0, y1, x1 := g.Y0, g.X0, g.Y1, g.X1
		h, w := y1-y0, x1-x0
		// Нижняя граница высоты — интервал стана: настоящая динамика (p, pp, mf …) в жирном курсиве выше
		// 1.1 интервала, а акцент «>» и похожие значки (≈0.75 интервала) раньше принимались за sf.
		if !(1.0*IL <= float64(h) && float64(h) <= maxDynHeightIL*IL && 0.6*IL <= float64(w) && float64(w) <= 7*IL) {
			continue
		}
		var st *MLStaff
		bestMetric := math.MaxFloat64
		for _, s := range res.Staves {
			m := math.Min(math.Abs(s.LineY(0, float64(x0))-float64(y1)), math.Abs(s.LineY(4, float64(x0))-float64(y0)))
			if m < bestMetric {
				bestMetric, st = m, s
			}
		}
		if st == nil || bestMetric > 4*IL {
			continue
		}
		maskBuf := make([]bool, h*w)
		for yy := 0; yy < h; yy++ {
			for xx := 0; xx < w; xx++ {
				maskBuf[yy*w+xx] = ink.At(y0+yy, x0+xx)
			}
		}
		dname, dsc := matchDynamic(maskBuf, h, w)
		sname, ssc := matchDynamicSkel(maskBuf, h, w)
		if debug {
			fmt.Printf("mark %d %d %d %d %s %.2f skel %s %.2f\n", x0, y0, w, h, dname, dsc, sname, ssc)
		}
		if dsc < 0.5 {
			if ssc >= 0.85 {
				dname, dsc = sname, ssc
			} else if o := ocrDynamic(gray, x0, y0, x1, y1); o != "" {
				dname, dsc = o, 1
			}
			if debug {
				fmt.Printf("  dyn-fallback -> %s %.2f\n", dname, dsc)
			}
		}
		if dname == "" || dsc < 0.5 {
			continue // слова (cresc., rit. ...) читает marks.FindWords
		}
		plc := "above"
		if float64(y1) >= st.LineY(2, float64(x0)) {
			plc = "below"
		}
		dy := roundI((st.LineY(0, float64(x0)) - float64(y1)) / IL * 10)
		xmlStr := fmt.Sprintf(`<direction placement="%s"><direction-type><dynamics default-y="%d"><%s/></dynamics></direction-type></direction>`,
			plc, dy, dname)
		if res.Directions == nil {
			res.Directions = map[int][]Direction{}
		}
		res.Directions[st.ID] = append(res.Directions[st.ID], Direction{X: float64(x0), XML: xmlStr})
		_ = lab
	}
}
