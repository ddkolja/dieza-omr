package dieza

import (
	"archive/zip"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dieza-omr/internal/ml"
)

// Перенос dieza_ml/service.py: analyse_page, fill_heads, recover_void_heads,
// split_stacked_systems, join_split_systems, assemble. Работает напрямую на ml.Result/
// ml.Grid8 — тех же типах, что и step 1 (pipeline.go), без промежуточного Sheet старого
// движка.
//
// Не перенесено в этой задаче (отдельные пункты плана 4-9): read_time_signatures (timesig.py),
// attach_lyrics/finalize_syllabic/page_header (lyrics.py), find_curves/attach_curves/
// close_open_slurs (curves.py), find_marks/find_rehearsal/find_fermatas/find_words/
// find_staff_labels/find_chord_symbols/settle_rehearsal (marks.py), infer.normalize_page()
// (масштабирование страницы под целевой интерлайн — движок рендерит сразу в фиксированном
// 300dpi, см. коммит «рендер 300 dpi вместо 150»), и app.dieza_ml.passport (текстовое резюме
// для UI). find_system_bars/find_repeats/find_voltas перенесены в internal/ml/bars.go (сессия
// bars.py) и используются здесь без изменений; engine_pre.barlines.repair() перенесён в
// internal/ml/barlines_repair.go (ml.RepairBarlines) — вызывается в worker.go ДО сегментации
// (на исходном сером изображении), а его отчёт о найденных межстанных чертах подключается
// постфактум через InjectGapBarlines (analyse_page, строки rep['barlines'] в конце функции).

// ------------------------------------------------------------------ enclosed (symbols._enclosed)

// enclosedArea — service._enclosed: бумажные пиксели внутри головки, со всех сторон
// окружённые чернилами — отверстие пустой головки. closeIt утолщает чернила на 1px перед
// поиском отверстия (рваный от старости контур рвётся на пиксель-два).
func enclosedArea(gn *ml.Grid8, y0f, x0f, y1f, x1f, lvl float64, closeIt bool) int {
	my := int(0.35*(y1f-y0f)) + 1
	mx := int(0.15*(x1f-x0f)) + 1
	y0, y1 := int(y0f)-my, int(y1f)+my+1
	x0, x1 := int(x0f)-mx, int(x1f)+mx+1
	ry0, ry1 := clampI(y0, 0, gn.H), clampI(y1, 0, gn.H)
	rx0, rx1 := clampI(x0, 0, gn.W), clampI(x1, 0, gn.W)
	if ry1 <= ry0 || rx1 <= rx0 {
		return 0
	}
	H, W := ry1-ry0, rx1-rx0
	reg := make([]bool, H*W)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if float64(gn.At(ry0+y, rx0+x)) >= lvl {
				reg[y*W+x] = true
			}
		}
	}
	if closeIt {
		ink := make([]bool, H*W)
		for i, v := range reg {
			ink[i] = !v
		}
		d := append([]bool{}, ink...)
		for y := 1; y < H; y++ {
			for x := 0; x < W; x++ {
				if ink[(y-1)*W+x] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H-1; y++ {
			for x := 0; x < W; x++ {
				if ink[(y+1)*W+x] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H; y++ {
			for x := 1; x < W; x++ {
				if ink[y*W+x-1] {
					d[y*W+x] = true
				}
			}
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W-1; x++ {
				if ink[y*W+x+1] {
					d[y*W+x] = true
				}
			}
		}
		for i := range reg {
			reg[i] = !d[i]
		}
	}
	seen := make([]bool, H*W)
	var stack []int
	push := func(idx int) {
		if reg[idx] && !seen[idx] {
			seen[idx] = true
			stack = append(stack, idx)
		}
	}
	for y := 0; y < H; y++ {
		push(y*W + 0)
		push(y*W + (W - 1))
	}
	for x := 0; x < W; x++ {
		push(0*W + x)
		push((H-1)*W + x)
	}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		cy, cx := p/W, p%W
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			ny, nx := cy+d[0], cx+d[1]
			if ny >= 0 && ny < H && nx >= 0 && nx < W {
				push(ny*W + nx)
			}
		}
	}
	cnt := 0
	for i := range reg {
		if reg[i] && !seen[i] {
			cnt++
		}
	}
	return cnt
}

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// boxFrac — доля пикселей gn в [y0,y1)x[x0,x1) (границы клэмпятся на размер сетки),
// удовлетворяющих pred; возвращает (размер окна, доля).
func boxFrac(gn *ml.Grid8, y0, x0, y1, x1 int, pred func(uint8) bool) (int, float64) {
	ry0, ry1 := clampI(y0, 0, gn.H), clampI(y1, 0, gn.H)
	rx0, rx1 := clampI(x0, 0, gn.W), clampI(x1, 0, gn.W)
	if ry1 <= ry0 || rx1 <= rx0 {
		return 0, 0
	}
	n, c := 0, 0
	for y := ry0; y < ry1; y++ {
		for x := rx0; x < rx1; x++ {
			n++
			if pred(gn.At(y, x)) {
				c++
			}
		}
	}
	return n, float64(c) / float64(n)
}

func gridAnyBool(g *ml.GridB, y0, y1, x0, x1 int) bool {
	y0, x0 = maxInt(y0, 0), maxInt(x0, 0)
	y1, x1 = minInt(y1, g.H), minInt(x1, g.W)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if g.At(y, x) {
				return true
			}
		}
	}
	return false
}

// gnPercentile90 — 90-й процентиль серого изображения (np.percentile(gn, 90), линейная
// интерполяция — как ml.Percentile).
func gnPercentile90(gn *ml.Grid8) float64 {
	vals := make([]float64, len(gn.Pix))
	for i, v := range gn.Pix {
		vals[i] = float64(v)
	}
	return ml.Percentile(vals, 90)
}

func removeChord(lst []*ml.Chord, target *ml.Chord) []*ml.Chord {
	for i, c := range lst {
		if c == target {
			return append(lst[:i], lst[i+1:]...)
		}
	}
	return lst
}

// ------------------------------------------------------------------ fill_heads

// headSolid — service.fill_heads.solid: середина головки — чернила по всей площади,
// без отверстия.
func headSolid(gn *ml.Grid8, h *ml.Obj, lvl float64) bool {
	cx, cy := (h.X0+h.X1)/2, (h.Y0+h.Y1)/2
	w, hh := h.X1-h.X0, h.Y1-h.Y0
	n, frac := boxFrac(gn, int(cy-hh*0.2), int(cx-w*0.22), int(cy+hh*0.2)+1, int(cx+w*0.22)+1,
		func(v uint8) bool { return float64(v) < lvl })
	if n == 0 {
		return false
	}
	return frac >= 0.9 && enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, false) < 8
}

// headHollow — service.fill_heads.hollow: ядро головки по большей части бумага
// (строки, пересечённые линией стана, — чернила от края до края, их мы не считаем),
// и вокруг явное отверстие.
func headHollow(gn *ml.Grid8, h *ml.Obj, lvl float64) bool {
	cx, cy := (h.X0+h.X1)/2, (h.Y0+h.Y1)/2
	w, hh := h.X1-h.X0, h.Y1-h.Y0
	y0, y1 := clampI(int(cy-hh*0.3), 0, gn.H), clampI(int(cy+hh*0.3)+1, 0, gn.H)
	x0, x1 := clampI(int(cx-w*0.25), 0, gn.W), clampI(int(cx+w*0.25)+1, 0, gn.W)
	if y1 <= y0 || x1 <= x0 {
		return false
	}
	var rows []float64
	for y := y0; y < y1; y++ {
		n, c := 0, 0
		for x := x0; x < x1; x++ {
			n++
			if float64(gn.At(y, x)) >= lvl {
				c++
			}
		}
		if n > 0 {
			m := float64(c) / float64(n)
			if m > 0.15 {
				rows = append(rows, m)
			}
		}
	}
	if len(rows) < 2 {
		return false
	}
	sum := 0.0
	for _, r := range rows {
		sum += r
	}
	mean := sum / float64(len(rows))
	return mean >= 0.6 && float64(enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, true)) >= 0.06*hh*hh
}

// FillHeads — service.fill_heads: головка, которую сеть зовёт пустой, но без отверстия
// внутри, — чётвертная (или короче): так решает сама страница. И наоборот: чёрная головка
// с явным отверстием — половинная. Серый шрифт и мягкие сканы делают сеть неуверенной,
// отверстие — не делает.
func FillHeads(gn *ml.Grid8, r *ml.Result) {
	var chords []*ml.Chord
	for _, lst := range r.Chords {
		chords = append(chords, lst...)
	}
	var blacks []*ml.Obj
	for _, c := range chords {
		if !c.Void {
			blacks = append(blacks, c.Heads...)
		}
	}
	if len(blacks) < 10 {
		return
	}
	var inkVals []float64
	for _, h := range blacks {
		y, x := int((h.Y0+h.Y1)/2), int((h.X0+h.X1)/2)
		if y >= 0 && y < gn.H && x >= 0 && x < gn.W {
			inkVals = append(inkVals, float64(gn.At(y, x)))
		}
	}
	ink := medianFloat(inkVals)
	paper := gnPercentile90(gn)
	if paper-ink < 100 {
		return
	}
	lvl := (ink + paper) / 2

	var voids []*ml.Obj
	for _, c := range chords {
		if c.Void {
			voids = append(voids, c.Heads...)
		}
	}
	if len(voids) > 0 {
		any20 := false
		for _, h := range voids {
			if enclosedArea(gn, h.Y0, h.X0, h.Y1, h.X1, lvl, false) >= 20 {
				any20 = true
				break
			}
		}
		if !any20 {
			return
		}
	}

	for _, c := range chords {
		if c.Void && c.StemX != nil && !c.Whole {
			all := true
			for _, h := range c.Heads {
				if !headSolid(gn, h, lvl) {
					all = false
					break
				}
			}
			if all {
				c.Void = false
				for _, h := range c.Heads {
					h.Hk = "black"
				}
			}
		}
	}

	// наоборот: чёрная головка с явным отверстием — половинная (толстая печать, или линия
	// стана посередине отверстия, читаются сетью как чернила); нота со штилем в пучке или
	// с флагом остаётся чёрной.
	for _, c := range chords {
		if !c.Void && c.StemX != nil && c.Beams == 0 && c.Flags == 0 && len(c.Heads) > 0 {
			all := true
			for _, h := range c.Heads {
				if h.Hk != "black" || !headHollow(gn, h, lvl) {
					all = false
					break
				}
			}
			if all {
				c.Void = true
				for _, h := range c.Heads {
					h.Hk = "half"
				}
			}
		}
	}

	// чёрная головка без своего штиля — не целая нота: её штиль отдан соседней головке
	// того же аккорда (секунды и терции стоят рядом/друг против друга).
	for sid := range r.Chords {
		cur := r.Chords[sid]
		snapshot := append([]*ml.Chord{}, cur...)
		for _, c := range snapshot {
			if c.StemX != nil || !c.Void {
				continue
			}
			allSolid := true
			for _, h := range c.Heads {
				if !headSolid(gn, h, lvl) {
					allSolid = false
					break
				}
			}
			if !allSolid {
				continue
			}
			var near []*ml.Chord
			for _, d := range cur {
				if d == c || d.StemX == nil || absf(d.X-c.X) >= 0.7*ml.IL {
					continue
				}
				minDist := -1.0
				for _, a := range c.Heads {
					for _, b := range d.Heads {
						dd := absf(a.Cy - b.Cy)
						if minDist < 0 || dd < minDist {
							minDist = dd
						}
					}
				}
				if minDist < 0 || minDist >= 2.6*ml.IL {
					continue
				}
				samePitch := false
				for _, a := range c.Heads {
					for _, b := range d.Heads {
						if a.Pitch == b.Pitch {
							samePitch = true
						}
					}
				}
				if samePitch {
					continue
				}
				near = append(near, d)
			}
			if len(near) > 0 {
				d := near[0]
				for _, cand := range near[1:] {
					if absf(cand.X-c.X) < absf(d.X-c.X) {
						d = cand
					}
				}
				for _, h := range c.Heads {
					if !d.Void {
						h.Hk = "black"
					}
				}
				d.Heads = append(d.Heads, c.Heads...)
				cur = removeChord(cur, c)
			} else {
				// штиль потерян: чёрная головка — минимум четвертная, никогда не целая.
				c.Void = false
				c.Whole = false
				c.StemlessKind = "black"
				for _, h := range c.Heads {
					h.Hk = "black"
				}
			}
		}
		r.Chords[sid] = cur
	}
}

// ------------------------------------------------------------------ recover_void_heads

// RecoverVoidHeads — service.recover_void_heads: свободный штиль, чей конец сеть приняла
// за пиксели пучка или лиги, остаётся без головки; там, где свободный конец штиля
// заканчивается овалом чернил вокруг отверстия, на позиции стана, — стоит половинная нота.
func RecoverVoidHeads(gn *ml.Grid8, cls *ml.Grid8, r *ml.Result) int {
	var chords []*ml.Chord
	for _, lst := range r.Chords {
		chords = append(chords, lst...)
	}
	var blacks []*ml.Obj
	for _, c := range chords {
		if !c.Void {
			blacks = append(blacks, c.Heads...)
		}
	}
	if len(blacks) < 10 {
		return 0
	}
	var inkVals []float64
	for _, h := range blacks {
		y, x := int((h.Y0+h.Y1)/2), int((h.X0+h.X1)/2)
		if y >= 0 && y < gn.H && x >= 0 && x < gn.W {
			inkVals = append(inkVals, float64(gn.At(y, x)))
		}
	}
	ink := medianFloat(inkVals)
	paper := gnPercentile90(gn)
	if paper-ink < 100 {
		return 0
	}
	lvl := (ink + paper) / 2

	used := map[int]bool{}
	for _, c := range chords {
		if c.Stem != nil {
			used[*c.Stem] = true
		}
	}
	var heads []*ml.Obj
	for _, c := range chords {
		heads = append(heads, c.Heads...)
	}
	beam := r.BeamValid

	dotComps, _ := ml.CompsOf(cls, []uint8{ml.ClassDot}, 20)
	var dcs []ml.Component
	for _, d := range dotComps {
		h, w := float64(d.Y1-d.Y0), float64(d.X1-d.X0)
		if h >= 0.25*ml.IL && h <= 0.9*ml.IL && w >= 0.25*ml.IL && w <= 0.9*ml.IL {
			dcs = append(dcs, d)
		}
	}

	type best struct {
		sc, yc, cx, tip float64
		st              *ml.MLStaff
		k               int
		up              bool
	}
	found := 0
	for _, s := range r.Stems {
		if used[s.ID] || s.Y1-s.Y0 < 2.5*ml.IL {
			continue
		}
		var bst *best
		trials := [2]struct {
			up bool
			ye float64
			dx float64
		}{{true, s.Y1, -1}, {false, s.Y0, 1}}
		for _, tr := range trials {
			st := ml.NearestStaff(r.Staves, s.Cx, tr.ye)
			if st == nil {
				continue
			}
			cx := s.Cx + tr.dx*0.62*ml.IL
			for k := -7; k <= 7; k++ {
				yc := st.LineY(2, cx) + float64(k)*st.Interline(cx)/2
				target := tr.ye - 0.35*ml.IL
				if !tr.up {
					target = tr.ye + 0.35*ml.IL
				}
				if absf(yc-target) > 0.55*ml.IL {
					continue
				}
				boxY0, boxX0 := yc-0.5*ml.IL, cx-0.65*ml.IL
				boxY1, boxX1 := yc+0.5*ml.IL, cx+0.65*ml.IL
				tooClose := false
				for _, h := range heads {
					if absf(h.Cx-cx) < 0.9*ml.IL && absf(h.Cy-yc) < 0.8*ml.IL {
						tooClose = true
						break
					}
				}
				if tooClose {
					continue
				}
				nPix, inkf := boxFrac(gn, int(boxY0), int(boxX0), int(boxY1)+1, int(boxX1)+1,
					func(v uint8) bool { return float64(v) < lvl })
				if nPix == 0 {
					continue
				}
				hole := float64(enclosedArea(gn, boxY0, boxX0, boxY1, boxX1, lvl, false))
				coreN, coreFrac := boxFrac(gn, int(yc-0.12*ml.IL), int(cx-0.15*ml.IL), int(yc+0.12*ml.IL)+1, int(cx+0.15*ml.IL)+1,
					func(v uint8) bool { return float64(v) >= lvl })
				_, txtFrac := boxFrac(cls, int(boxY0), int(boxX0), int(boxY1)+1, int(boxX1)+1,
					func(v uint8) bool { return v == ml.ClassText })
				if hole < 0.04*ml.IL*ml.IL || hole > 0.5*ml.IL*ml.IL || inkf < 0.3 || coreN == 0 || coreFrac < 0.5 || txtFrac > 0.2 {
					continue
				}
				tip := s.Y0
				if !tr.up {
					tip = s.Y1
				}
				if beam != nil {
					xs := roundToInt(s.Cx)
					if gridAnyBool(beam, int(tip-1.5*ml.IL), int(tip+1.5*ml.IL), xs-6, xs+7) {
						continue
					}
				}
				sc := hole + 100*inkf
				if bst == nil || sc > bst.sc {
					bst = &best{sc, yc, cx, tip, st, k, tr.up}
				}
			}
		}
		if bst == nil {
			continue
		}
		h := ml.NewObj("head", bst.yc-ml.IL/2, bst.cx-0.65*ml.IL, bst.yc+ml.IL/2, bst.cx+0.65*ml.IL)
		h.Staff = bst.st.ID
		h.Step = bst.k
		h.Hk = "half"
		h.Pitch = float64(bst.k)
		h.Shape = "NOTEHEAD_VOID"
		dots := 0
		for _, d := range dcs {
			dmid := (float64(d.X0) + float64(d.X1)) / 2
			dcy := (float64(d.Y0) + float64(d.Y1)) / 2
			if h.X1-2 < dmid && dmid < h.X1+2.2*ml.IL && absf(dcy-h.Cy) < 0.8*ml.IL {
				dots = 1
				break
			}
		}
		stemX, tip, up, stemID := s.Cx, bst.tip, bst.up, s.ID
		nc := &ml.Chord{
			X: h.Cx, StemX: &stemX, Tip: &tip, Up: &up, Heads: []*ml.Obj{h},
			Flags: 0, Beams: 0, Stem: &stemID, Dots: dots, Void: true,
			BeamIDs: map[int]bool{}, Alters: map[int]string{}, Recovered: true,
		}
		if dots > 0 {
			nc.DotHeads = map[int]bool{h.ID: true}
		}
		r.Chords[bst.st.ID] = append(r.Chords[bst.st.ID], nc)
		heads = append(heads, h)
		found++
	}
	for sid, lst := range r.Chords {
		sorted := append([]*ml.Chord{}, lst...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].X < sorted[j].X })
		r.Chords[sid] = sorted
	}
	return found
}

// ------------------------------------------------------------------ split_stacked_systems

// loneLines — service._lone_lines: дальнейшие голоса хора напечатаны отдельными строками,
// одна под другой: скрипичные станы, тактовые черты которых не совпадают, — не система
// (станы настоящей системы делят общие тактовые черты).
func loneLines(r *ml.Result, system []*ml.MLStaff) bool {
	if len(system) < 4 {
		return false
	}
	clefs := StaffClefs(&PageInfo{Res: r}, system)
	for _, c := range clefs {
		if c != "TREBLE" {
			return false
		}
	}
	var bars [][]float64
	for _, st := range system {
		var b []float64
		for _, x := range r.Bars[st.ID] {
			if float64(st.Left)+2*ml.IL < x && x < float64(st.Right)-2*ml.IL {
				b = append(b, x)
			}
		}
		if len(b) == 0 {
			return false
		}
		sort.Float64s(b)
		bars = append(bars, b)
	}
	var shared []float64
	for i := 0; i+1 < len(bars); i++ {
		a, b := bars[i], bars[i+1]
		cnt := 0
		for _, x := range a {
			for _, y := range b {
				if absf(x-y) < 1.2*ml.IL {
					cnt++
					break
				}
			}
		}
		shared = append(shared, float64(cnt)/float64(len(a)))
	}
	sort.Float64s(shared)
	return shared[len(shared)/2] < 0.5
}

// SplitStackedSystems — service.split_stacked_systems: у рукописи часто нет скобки или
// тактовой черты, объединяющей станы системы, так что все станы страницы попадают в одну
// «систему». Распевный текст выдаёт системы: он идёт под теми же станами каждой системы
// (под верхним станом хора, напечатанного на трёх станах). Пробелы под станами, с текстом
// или без, повторяются с периодом системы; страница режется на системы этой длины.
func SplitStackedSystems(cls *ml.Grid8, r *ml.Result) bool {
	var out [][]*ml.MLStaff
	changed := false
	lone := map[int]bool{}
	for _, system := range r.Systems {
		n := len(system)
		if loneLines(r, system) {
			for _, st := range system {
				lone[st.ID] = true
				out = append(out, []*ml.MLStaff{st})
			}
			changed = true
			continue
		}
		// печатные партитуры объединяют свои системы (хор с фортепиано — до 7 станов):
		// только «система» выше любой настоящей — стек систем рукописи.
		if n < 8 {
			out = append(out, system)
			continue
		}
		var text []float64
		for i := 0; i+1 < len(system); i++ {
			a, b := system[i], system[i+1]
			xm := float64(a.Left+a.Right) / 2
			y0 := int(a.LineY(4, xm)) + 3
			y1 := int(b.LineY(0, xm)) - 3
			rowStart := maxInt(0, y0)
			rowEnd := minInt(maxInt(y0+1, y1), cls.H)
			colStart := clampI(a.Left, 0, cls.W)
			colEnd := clampI(a.Right, 0, cls.W)
			if rowEnd <= rowStart || colEnd <= colStart {
				text = append(text, 0)
				continue
			}
			nn, c := 0, 0
			for y := rowStart; y < rowEnd; y++ {
				for x := colStart; x < colEnd; x++ {
					nn++
					if cls.At(y, x) == ml.ClassText {
						c++
					}
				}
			}
			text = append(text, float64(c)/float64(nn))
		}
		hi := 0.0
		for _, t := range text {
			if t > hi {
				hi = t
			}
		}
		var pat []bool
		if hi > 0.004 {
			pat = make([]bool, len(text))
			for i, t := range text {
				pat[i] = t > 0.35*hi
			}
		}
		best := -1
		if pat != nil {
			anyT, allT := false, true
			for _, p := range pat {
				if p {
					anyT = true
				} else {
					allT = false
				}
			}
			if anyT && !allT {
				for k := 2; k <= n/2; k++ {
					if n%k != 0 {
						continue
					}
					ok, anyInner := true, false
					for i := range pat {
						if i%k == k-1 {
							continue
						}
						if pat[i] != pat[i%k] {
							ok = false
							break
						}
						if pat[i] {
							anyInner = true
						}
					}
					if ok && anyInner {
						best = k
						break
					}
				}
			}
		}
		if best < 0 {
			out = append(out, system)
			continue
		}
		for g := 0; g < n; g += best {
			end := minInt(g+best, n)
			out = append(out, system[g:end])
		}
		changed = true
	}
	if changed {
		old := r.Sysbars
		oldOf := map[int]int{}
		for si, sy := range r.Systems {
			for _, st := range sy {
				oldOf[st.ID] = si
			}
		}
		sb := map[int][]ml.SysBar{}
		for si, sy := range out {
			for k, st := range sy {
				st.System, st.IndexInSystem = si, k
			}
			if lone[sy[0].ID] {
				var l []ml.SysBar
				for _, x := range r.Bars[sy[0].ID] {
					l = append(l, ml.SysBar{X: x, N: 1})
				}
				sb[si] = l
			} else {
				var l []ml.SysBar
				for _, ob := range old[oldOf[sy[0].ID]] {
					n := minInt(ob.N, len(sy))
					l = append(l, ml.SysBar{X: ob.X, N: n})
				}
				sb[si] = l
			}
		}
		r.Systems = out
		r.Sysbars = sb
	}
	return changed
}

// ------------------------------------------------------------------ join_split_systems

// JoinSplitSystems — service.join_split_systems: система, которую начальная строка не
// объединила (станы хора над фортепиано без общей скобки) — станы стоят близко друг к
// другу, и их тактовые черты совпадают, значит, это одна система.
func JoinSplitSystems(r *ml.Result) bool {
	sy := r.Systems
	if len(sy) < 2 {
		return false
	}
	xm := func(s *ml.MLStaff) float64 { return float64(s.Left+s.Right) / 2 }
	gaps := make([]float64, len(sy)-1)
	for i := 0; i+1 < len(sy); i++ {
		a, b := sy[i], sy[i+1]
		gaps[i] = b[0].LineY(0, xm(b[0])) - a[len(a)-1].LineY(4, xm(a[len(a)-1]))
	}
	big := gaps[0]
	for _, g := range gaps[1:] {
		if g > big {
			big = g
		}
	}
	out := [][]*ml.MLStaff{append([]*ml.MLStaff{}, sy[0]...)}
	changed := false
	for i := 0; i+1 < len(sy); i++ {
		a, b := sy[i], sy[i+1]
		gap := gaps[i]
		var ba, bb []float64
		for _, x := range r.Bars[a[0].ID] {
			if float64(a[0].Left)+2*ml.IL < x && x < float64(a[0].Right)-2*ml.IL {
				ba = append(ba, x)
			}
		}
		for _, x := range r.Bars[b[0].ID] {
			if float64(b[0].Left)+2*ml.IL < x && x < float64(b[0].Right)-2*ml.IL {
				bb = append(bb, x)
			}
		}
		sort.Float64s(ba)
		sort.Float64s(bb)
		same := len(ba) > 0 && len(ba) == len(bb)
		if same {
			for k := range ba {
				if absf(ba[k]-bb[k]) >= 1.2*ml.IL {
					same = false
					break
				}
			}
		}
		same = same && len(a) >= 2 && len(b) >= 2
		if same && gap < 0.7*big && absf(float64(a[0].Left-b[0].Left)) < 2*ml.IL {
			out[len(out)-1] = append(out[len(out)-1], b...)
			changed = true
		} else {
			out = append(out, append([]*ml.MLStaff{}, b...))
		}
	}
	if changed {
		old := r.Sysbars
		oldOf := map[int]int{}
		for _, sy_ := range sy {
			for _, st := range sy_ {
				oldOf[st.ID] = st.System
			}
		}
		sb := map[int][]ml.SysBar{}
		for si, sy_ := range out {
			seen := map[int]bool{}
			for k, st := range sy_ {
				o := oldOf[st.ID]
				if !seen[o] {
					sb[si] = append(sb[si], old[o]...)
					seen[o] = true
				}
				st.System, st.IndexInSystem = si, k
			}
		}
		r.Systems = out
		r.Sysbars = sb
	}
	return changed
}

// ------------------------------------------------------------------ analyse_page

// AnalysePageStats — stats dict analyse_page: staves/systems/chords страницы.
type AnalysePageStats struct {
	Staves, Systems, Chords int
}

// AnalysePage — service.analyse_page: пост-обработка уже извлечённого результата
// сегментации (gray/cls — те же сетки, из которых worker.go строит ml.Result через
// ml.PredictONNX + ml.Extract). Выполняет split_stacked_systems/join_split_systems/
// fill_heads/recover_void_heads, find_system_bars/find_repeats/find_voltas (bars.go),
// lyrics.attach_lyrics (текст под нотами -> Chord.Syll), read_time_signatures (timesig.go),
// find_curves/attach_curves (curves.go: лиги/завязки -> Chord.SlurStart/SlurStop/TieHeads/
// TieStopHeads, клинья -> res.Directions), lyrics.find_marks (динамика p/pp/mf/sfz...) и
// marks.py: find_fermatas, find_rehearsal, find_staff_labels, find_words,
// find_chord_symbols, и для первой страницы прогона — lyrics.page_header (res.Header).
// lang — состояние детекции языка текста ОДНОГО прогона (создаётся вызывающим кодом перед
// первой страницей, см. ml.LangState). settle_rehearsal/finalize_syllabic — отдельно (across
// страниц, см. RunPages/Assemble, как close_open_slurs). find_words/find_chord_symbols пока
// не исключают занятые lyrics text_boxes из своего поиска (тот же
// deferred-паттерн, что у curve_mask в curves.go).
func AnalysePage(gray, cls *ml.Grid8, r *ml.Result, lang *ml.LangState, firstPage bool) AnalysePageStats {
	SplitStackedSystems(cls, r)
	JoinSplitSystems(r)
	FillHeads(gray, r)
	RecoverVoidHeads(gray, cls, r)
	ml.FindSystemBars(gray, r)
	ml.FindRepeats(gray, cls, r)
	ml.FindVoltas(gray, r)
	// lyrics.attach_lyrics: ТОЧНО тут в Python analyse_page (service.py:374-381) — после
	// find_system_bars/find_repeats/find_voltas, до read_time_signatures.
	ml.AttachLyrics(gray, cls, r, lang)
	ml.ReadTimeSignatures(gray, cls, r)
	slurs, hairpins := ml.FindCurves(gray, cls, r)
	ml.AttachCurves(r, slurs, hairpins)
	// lyrics.find_marks: после attach_curves, перед find_rehearsal (service.py:394-395).
	ml.FindMarks(gray, cls, r)
	ml.FindRehearsal(gray, r)
	ml.FindFermatas(gray, r)
	ml.FindAccents(gray, r)
	ml.FindWords(gray, cls, r)
	ml.FindStaffLabels(gray, r)
	ml.FindChordSymbols(gray, r)
	if firstPage {
		// lyrics.page_header: только для открывающей страницы прогона (service.py:401-402:
		// `if header: r['header'] = page_header(g, r, f)`).
		r.Header = ml.PageHeader(gray, r)
	}
	chords := 0
	for _, v := range r.Chords {
		chords += len(v)
	}
	return AnalysePageStats{Staves: len(r.Staves), Systems: len(r.Systems), Chords: chords}
}

// ------------------------------------------------------------------ gap-barlines (engine_pre.barlines.repair)

// InjectGapBarlines — analyse_page (service.py), последний шаг (строки `for b in rep['barlines']`):
// тактовая черта, которую ml.RepairBarlines нашёл и перерисовала только в разрыве между
// станами (Mensurstrich/рваный скан), могла всё равно не завестись в Sysbars через
// find_system_bars (стык систем, слабый штрих после перерисовки). Добавляет такую черту
// как дополнительную sysbar-запись напрямую — если её середина попадает в вертикальный
// диапазон системы и она не совпадает с уже отбракованным fake_bars или с выровненным
// штилем (аккорд, а не черта). scale — коэффициент normalize_page (f); в текущем конвейере
// (без масштабирования страницы) всегда 1.0.
func InjectGapBarlines(r *ml.Result, rep ml.RepairReport, scale float64) {
	for _, b := range rep.Barlines {
		x := float64(b.X) * scale
		ymid := (float64(b.Y0) + float64(b.Y1)) / 2 * scale
		for _, system := range r.Systems {
			sid := system[0].System
			top := system[0].LineY(0, x)
			bot := system[len(system)-1].LineY(4, x)
			if !(top-ml.IL <= ymid && ymid <= bot+ml.IL) {
				continue
			}
			fake := false
			for _, fx := range r.FakeBars[sid] {
				if math.Abs(x-fx) < ml.IL {
					fake = true
					break
				}
			}
			if fake {
				continue
			}
			aligned := false
			for _, st := range system {
				for _, c := range r.Chords[st.ID] {
					for _, h := range c.Heads {
						if h.X0-0.6*ml.IL < x && x < h.X1+0.6*ml.IL {
							aligned = true
						}
					}
				}
			}
			if aligned {
				continue
			}
			r.Sysbars[sid] = append(r.Sysbars[sid], ml.SysBar{X: x, N: len(system)})
		}
	}
}

// ------------------------------------------------------------------ assemble

// AssembleResult — service.assemble: measures/warnings/systems/unmetered. passport.build
// (app.dieza_ml.passport — текстовое резюме для UI) не перенесён, в Warnings не включён.
type AssembleResult struct {
	Measures  int
	Warnings  []string
	Systems   []SystemLog
	Unmetered bool
}

// Assemble — service.assemble: страницы -> score.musicxml + score.mxl в outDir. Основа
// сборки (build_measures/split_by_x/infer_meters/mark_pickup/full_measure_rests/
// repair_rhythm/align_rhythm) — та же, что у RunPages (pipeline.go, задача 1/9); Assemble
// добавляет запись .mxl (как Python assemble, а не только .musicxml, который использует
// RunPages/worker.go) и текстовые предупреждения о ритме.
func Assemble(pages []*PageInfo, outDir, title, layout string) (*AssembleResult, error) {
	results := make([]*ml.Result, len(pages))
	for i, p := range pages {
		results[i] = p.Res
	}
	// lyrics.finalize_syllabic: ПЕРВЫЙ шаг assemble() в Python (service.py:434), до
	// settle_rehearsal/close_open_slurs/build_measures — склеивает слоги в слова по всему
	// произведению (across страниц), пока Chord.Syll ещё указывает на те же *ml.Obj, что и
	// res.Lyrics (BuildMeasuresFromPages/mlChordToChord читают Chord.Syll уже после этого).
	ml.FinalizeSyllabic(results)
	ml.CloseOpenSlurs(results)
	ml.SettleRehearsal(results)
	for _, p := range pages {
		p.StaffLabels = staffLabelsOf(p.Res)
		p.Lyrics = lyricRefsOf(p.Res)
	}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, log := BuildMeasuresFromPages(pages, single, chordal, nil)
	if len(measures) == 0 {
		return nil, fmt.Errorf("на выбранных страницах не найдено нот")
	}
	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	// порядок как в RunPages: сначала выравнивание по голосам, потом минимальная правка сумм
	fixed := AlignRhythm(measures)
	fixed += RepairRhythm(measures)

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, err
	}
	xmlPath := filepath.Join(outDir, "score.musicxml")
	singleSet := map[int]bool{}
	for _, k := range single {
		singleSet[k] = true
	}
	twoVoiceSet := map[int]bool{}
	for k, v := range ratio {
		if v >= 0.3 && !intIn(chordal, k) {
			twoVoiceSet[k] = true
		}
	}
	if err := ExportMusicXML(measures, xmlPath, title, false, singleSet, twoVoiceSet, nil, layout); err != nil {
		return nil, err
	}
	mxlPath := filepath.Join(outDir, "score.mxl")
	if err := writeMXL(xmlPath, mxlPath); err != nil {
		return nil, err
	}
	if err := os.Remove(xmlPath); err != nil {
		return nil, err
	}

	badMeasures := map[int]bool{}
	for i, m := range measures {
		for _, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			s := RF(0)
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
			}
			if m.Meter == nil || s.Cmp(m.Meter) != 0 {
				badMeasures[i+1] = true
			}
		}
	}
	var warnings []string
	if len(badMeasures) > 0 {
		var nums []int
		for n := range badMeasures {
			nums = append(nums, n)
		}
		sort.Ints(nums)
		shown := nums
		if len(shown) > 40 {
			shown = shown[:40]
		}
		strs := make([]string, len(shown))
		for i, n := range shown {
			strs[i] = strconv.Itoa(n)
		}
		warnings = append(warnings, fmt.Sprintf("Тактов с неточным ритмом: %d. Номера: %s", len(badMeasures), strings.Join(strs, ", ")))
	}
	if fixed > 0 {
		warnings = append(warnings, fmt.Sprintf("Движок выровнял длительностей по размеру: %d.", fixed))
	}
	unmetered := true
	for _, p := range pages {
		if len(p.Res.Meters) > 0 || p.Res.TimeSymbol != "" {
			unmetered = false
			break
		}
	}
	return &AssembleResult{Measures: len(measures), Warnings: warnings, Systems: log, Unmetered: unmetered}, nil
}

// writeMXL — зеркало assemble()'s zipfile.ZipFile: mimetype без сжатия первым файлом,
// затем META-INF/container.xml и сам score.musicxml.
func writeMXL(xmlPath, mxlPath string) error {
	xmlData, err := os.ReadFile(xmlPath)
	if err != nil {
		return err
	}
	out, err := os.Create(mxlPath)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := mw.Write([]byte("application/vnd.recordare.musicxml")); err != nil {
		return err
	}
	cw, err := zw.Create("META-INF/container.xml")
	if err != nil {
		return err
	}
	container := `<?xml version="1.0" encoding="UTF-8"?><container><rootfiles>` +
		`<rootfile full-path="score.musicxml" media-type="application/vnd.recordare.musicxml+xml"/>` +
		`</rootfiles></container>`
	if _, err := cw.Write([]byte(container)); err != nil {
		return err
	}
	xw, err := zw.Create("score.musicxml")
	if err != nil {
		return err
	}
	if _, err := xw.Write(xmlData); err != nil {
		return err
	}
	return zw.Close()
}
