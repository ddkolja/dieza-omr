package ml

import (
	"math"
	"sort"
)

// Перенос dieza_ml/curves.py: лиги/связки/ties, найденные по остаточным чернилам (сеть не
// знает отдельного класса для них) — find_curves, attach_curves, close_open_slurs.
// text_boxes (lyrics.py, не перенесён) не учитываются при построении маски — тот же
// deferred-паттерн, что и для остальных ещё не перенесённых модулей плана; как только
// lyrics.py перейдёт на Go, сюда нужно добавить блокировку по его текстовым рамкам.
// Клинья (hairpins) находятся и прикрепляются в res.Directions так же, как в Python
// (res['directions']), но вывод в MusicXML (Measure.Dirs) ещё не подключён — это задача
// 6/9 плана (marks.py), которая подключает тот же res['directions'] для подписей.

// Slur — дуга лиги/завязки: концы (x0,y0)-(x1,y1) и направление дуги (above=выгнута вверх).
type Slur struct {
	X0, Y0, X1, Y1 float64
	Above          bool
}

// Hairpin — клин crescendo/diminuendo.
type Hairpin struct {
	X0, X1, Y float64
	Kind      string // "crescendo" | "diminuendo"
}

// Direction — направление MusicXML с привязкой по x (res['directions'][sid] в Python).
type Direction struct {
	X   float64
	XML string
}

// OpenSlurRef — незакрытая лига на конец системы: (sid, k-й стан системы, placement).
type OpenSlurRef struct {
	System int
	K      int
	Plc    string
}

// quadFit — МНК-подгонка параболы y=a*t^2+b*t+c через нормальные уравнения (3x3, метод
// Гаусса с выбором ведущего элемента). Приближение к numpy.linalg.lstsq (SVD): для хорошо
// обусловленной системы (t в [0,1], разные узлы) совпадает в пределах погрешности double —
// используется только как порог качества дуги (fit > fit_max), не как точное значение.
func quadFit(t, y []float64) (a, b, c float64) {
	var S0, S1, S2, S3, S4, Sy0, Sy1, Sy2 float64
	S0 = float64(len(t))
	for i := range t {
		ti := t[i]
		t2 := ti * ti
		S1 += ti
		S2 += t2
		S3 += t2 * ti
		S4 += t2 * t2
		Sy0 += y[i]
		Sy1 += ti * y[i]
		Sy2 += t2 * y[i]
	}
	m := [3][4]float64{
		{S4, S3, S2, Sy2},
		{S3, S2, S1, Sy1},
		{S2, S1, S0, Sy0},
	}
	for col := 0; col < 3; col++ {
		piv := col
		for r := col + 1; r < 3; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		m[col], m[piv] = m[piv], m[col]
		if m[col][col] == 0 {
			continue
		}
		for r := 0; r < 3; r++ {
			if r == col {
				continue
			}
			factor := m[r][col] / m[col][col]
			for cc := col; cc < 4; cc++ {
				m[r][cc] -= factor * m[col][cc]
			}
		}
	}
	if m[0][0] != 0 {
		a = m[0][3] / m[0][0]
	}
	if m[1][1] != 0 {
		b = m[1][3] / m[1][1]
	}
	if m[2][2] != 0 {
		c = m[2][3] / m[2][2]
	}
	return
}

func npMedianInts(vals []int) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]int(nil), vals...)
	sort.Ints(s)
	n := len(s)
	if n%2 == 1 {
		return float64(s[n/2])
	}
	return float64(s[n/2-1]+s[n/2]) / 2
}

func npMedianFloats(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// ------------------------------------------------------------------ find_curves

// FindCurves — curves.find_curves: -> slurs, hairpins.
func FindCurves(gray, cls *Grid8, res *Result) (slurs []Slur, hairpins []Hairpin) {
	M := curveMask(gray, cls, res)
	frags, hpFromFrags := fragments(M, res)
	ink := NewGridB(gray.W, gray.H)
	for i, v := range gray.Pix {
		ink.Pix[i] = v < 150
	}
	chains, lines := chainFrags(frags, ink)
	var heads []*Obj
	for _, lst := range res.Chords {
		for _, c := range lst {
			heads = append(heads, c.Heads...)
		}
	}

	var dbgChains [][2][]float64
	for _, ch := range chains {
		cx, cy := ch.Cx, ch.Cy
		n := len(cx)
		if n == 0 {
			continue
		}
		w := cx[n-1] - cx[0]
		edge := false
		for _, st := range res.Staves {
			if math.Min(math.Abs(cx[0]-float64(st.Left)), math.Abs(cx[n-1]-float64(st.Right))) < 2.5*IL {
				edge = true
				break
			}
		}
		thresh := 1.8
		if edge {
			thresh = 1.0
		}
		if w < thresh*IL {
			continue
		}
		denom := w
		if denom < 1 {
			denom = 1
		}
		dev := make([]float64, n)
		maxAbsDev, devIdx := -1.0, 0
		for i := range cx {
			chordY := cy[0] + (cy[n-1]-cy[0])*(cx[i]-cx[0])/denom
			dev[i] = cy[i] - chordY
			if math.Abs(dev[i]) > maxAbsDev {
				maxAbsDev = math.Abs(dev[i])
				devIdx = i
			}
		}
		sag := dev[devIdx]
		if math.Abs(sag) < 0.25*IL || math.Abs(sag) > 0.35*w+IL {
			continue
		}
		if w > 8*IL && math.Abs(sag) < 0.025*w {
			continue // длинная плоская цепочка вдоль стана: остаток линии, не дуга
		}
		tie := tieLike(cx, cy, heads)
		// дно лиги с плоским прогибом ≥ 0.45 интервала нередко совпадает с позицией линии стана — это ещё не остаток линии
		if (!tie && math.Abs(sag) < 0.45*IL && onLineGrid(cx, cy, res.Staves)) ||
			(!tie && onInkLines(cx, cy, ink, 0.7)) ||
			(!tie && w > 6*IL && math.Abs(sag) < 0.042*w && onInkLines(cx, cy, ink, 0.4)) {
			continue
		}
		t := make([]float64, n)
		for i := range cx {
			t[i] = (cx[i] - cx[0]) / denom
		}
		a2, b2, c2 := quadFit(t, cy)
		sumSq := 0.0
		for i := range t {
			d := (a2*t[i]*t[i] + b2*t[i] + c2) - cy[i]
			sumSq += d * d
		}
		fit := math.Sqrt(sumSq/float64(n)) / math.Abs(sag)
		peak := t[devIdx]
		edgeL := peak < 0.1
		if edgeL {
			edgeL = false
			for _, st := range res.Staves {
				if math.Abs(cx[0]-float64(st.Left)) < 2.5*IL {
					edgeL = true
					break
				}
			}
		}
		edgeR := peak > 0.9
		if edgeR {
			edgeR = false
			for _, st := range res.Staves {
				if math.Abs(cx[n-1]-float64(st.Right)) < 2.5*IL {
					edgeR = true
					break
				}
			}
		}
		fitMax := 0.12
		if math.Abs(sag) >= 1.0*IL {
			fitMax = 0.25
		}
		if (!(peak >= 0.1 && peak <= 0.9) && !(edgeL || edgeR)) || (fit > fitMax && w < 8*IL && !(edgeL || edgeR)) {
			continue
		}
		slurs = append(slurs, Slur{X0: cx[0], Y0: cy[0], X1: cx[n-1], Y1: cy[n-1], Above: sag < 0})
		dbgChains = append(dbgChains, [2][]float64{cx, cy})
	}
	dumpCurveOverlay(gray, dbgChains)

	hairpins = append(hairpins, hpFromFrags...)
	used := make([]bool, len(lines))
	for i := 0; i < len(lines); i++ {
		if used[i] {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if used[j] {
				continue
			}
			a, b := lines[i], lines[j]
			lo := math.Max(a.Cx[0], b.Cx[0])
			hi := math.Min(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1])
			span := math.Max(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1]) - math.Min(a.Cx[0], b.Cx[0])
			if hi-lo < 0.55*span || span < 2*IL {
				continue
			}
			ya := func(f fragment, x float64) float64 { return f.Cy[0] + f.Slope*(x-f.Cx[0]) }
			gl := math.Abs(ya(a, lo) - ya(b, lo))
			gr := math.Abs(ya(a, hi) - ya(b, hi))
			if math.Max(gl, gr) > 2.0*IL || math.Max(gl, gr) < 0.5*IL || math.Min(gl, gr) > 0.45*IL {
				continue
			}
			// «клин» на самом деле линия стана; штрих, идущий в стороне от линий стана (≥ 0.7 интервала), — край клина,
			// хотя почти горизонтальный штрих длиннее окна onInkLines и выглядит как линия
			if (onInkLines(a.Cx, a.Cy, ink, 0.7) && !farFromStaffLines(a, res.Staves, 0.7*IL)) ||
				(onInkLines(b.Cx, b.Cy, ink, 0.7) && !farFromStaffLines(b, res.Staves, 0.7*IL)) {
				continue
			}
			used[i], used[j] = true, true
			kind := "diminuendo"
			if gl < gr {
				kind = "crescendo"
			}
			hairpins = append(hairpins, Hairpin{
				X0: math.Min(a.Cx[0], b.Cx[0]), X1: math.Max(a.Cx[len(a.Cx)-1], b.Cx[len(b.Cx)-1]),
				Y: (ya(a, lo) + ya(b, lo)) / 2, Kind: kind,
			})
			break
		}
	}
	// клинья живут у стана (над/под/между станами), не в заголовочной области страницы, и
	// не пересекают сами пять линий.
	var filtered []Hairpin
	for _, hp := range hairpins {
		xm := (hp.X0 + hp.X1) / 2
		near, inside := false, false
		for _, st := range res.Staves {
			if st.LineY(0, xm)-4.5*IL <= hp.Y && hp.Y <= st.LineY(4, xm)+4.5*IL {
				near = true
			}
			if st.LineY(0, xm)+0.3*IL < hp.Y && hp.Y < st.LineY(4, xm)-0.3*IL {
				inside = true
			}
		}
		if near && !inside {
			filtered = append(filtered, hp)
		}
	}
	return slurs, filtered
}
