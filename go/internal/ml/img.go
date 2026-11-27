package ml

import (
	"sort"
)

// ---------- Изображения ----------

// Grid8 — карта классов (uint8), как numpy uint8 [H][W].
type Grid8 struct {
	W, H int
	Pix  []uint8
}

func NewGrid8(w, h int) *Grid8 {
	return &Grid8{W: w, H: h, Pix: make([]uint8, w*h)}
}

func (g *Grid8) At(y, x int) uint8 {
	return g.Pix[y*g.W+x]
}

// GridB — бинарная маска (bool), как numpy bool [H][W].
type GridB struct {
	W, H int
	Pix  []bool
}

func NewGridB(w, h int) *GridB {
	return &GridB{W: w, H: h, Pix: make([]bool, w*h)}
}

func (g *GridB) At(y, x int) bool {
	return g.Pix[y*g.W+x]
}

// Count — number of true pixels.
func (g *GridB) Count() int {
	n := 0
	for _, v := range g.Pix {
		if v {
			n++
		}
	}
	return n
}

// Component — связная компонента; Y1/X1 исключительные (как в Python: y1+1, x1+1).
type Component struct {
	Y0, X0, Y1, X1, Cnt, Label int
}

// Components — 4-связные компоненты (heads.py components). Возвращает компоненты и label-карту (0 = фон).
func Components(g *GridB) ([]Component, []int32) {
	W, H := g.W, g.H
	lab := make([]int32, W*H)
	var out []Component
	n := int32(0)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if !g.At(y, x) || lab[y*W+x] != 0 {
				continue
			}
			n++
			// BFS
			queue := []int{y*W + x}
			lab[y*W+x] = n
			y0, y1, x0, x1 := y, y, x, x
			cnt := 0
			for len(queue) > 0 {
				p := queue[0]
				queue = queue[1:]
				cnt++
				cy, cx := p/W, p%W
				if cy < y0 {
					y0 = cy
				}
				if cy > y1 {
					y1 = cy
				}
				if cx < x0 {
					x0 = cx
				}
				if cx > x1 {
					x1 = cx
				}
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					ny, nx := cy+d[0], cx+d[1]
					if ny >= 0 && ny < H && nx >= 0 && nx < W && g.At(ny, nx) && lab[ny*W+nx] == 0 {
						lab[ny*W+nx] = n
						queue = append(queue, ny*W+nx)
					}
				}
			}
			out = append(out, Component{y0, x0, y1 + 1, x1 + 1, cnt, int(n)})
		}
	}
	return out, lab
}

// CompsOf — компоненты пикселей классов ids с числом пикселей >= minPx (symbols.comps_of).
func CompsOf(cls *Grid8, ids []uint8, minPx int) ([]Component, []int32) {
	mask := NewGridB(cls.W, cls.H)
	idSet := map[uint8]bool{}
	for _, id := range ids {
		idSet[id] = true
	}
	for i, v := range cls.Pix {
		mask.Pix[i] = idSet[v]
	}
	cs, lab := Components(mask)
	out := cs[:0]
	for _, c := range cs {
		if c.Cnt >= minPx {
			out = append(out, c)
		}
	}
	return out, lab
}

// Isin — маска пикселей, входящих в ids.
func Isin(cls *Grid8, ids []uint8) *GridB {
	idSet := map[uint8]bool{}
	for _, id := range ids {
		idSet[id] = true
	}
	m := NewGridB(cls.W, cls.H)
	for i, v := range cls.Pix {
		m.Pix[i] = idSet[v]
	}
	return m
}

// Bincount — число вхождений каждого класса (0..255).
func Bincount(cls *Grid8) []int {
	out := make([]int, 256)
	for _, v := range cls.Pix {
		out[v]++
	}
	return out
}

// ArgmaxI — индекс максимума (первый при равенстве), как np.argmax.
func ArgmaxI(vals []int) int {
	best := 0
	for i := 1; i < len(vals); i++ {
		if vals[i] > vals[best] {
			best = i
		}
	}
	return best
}

// MedianF — медиана float64 (np.median: при чётном n усредняет два средних элемента).
func MedianF(vals []float64) float64 {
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

// MedianI — медиана int. В Python-вызовах результат подаётся в `int(...)`, который
// усекает дробную часть к нулю (не округляет) — np.median на целых даёт float.5 при чётном n.
func MedianI(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	s := append([]int(nil), vals...)
	sort.Ints(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return int(float64(s[n/2-1]+s[n/2]) / 2) // int() в Python усекает к нулю, как и Go int()
}

// Percentile — процентиль (как np.percentile, линейная интерполяция).
func Percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	rank := p / 100 * float64(n-1)
	lo := int(rank)
	hi := lo + 1
	if hi >= n {
		return s[n-1]
	}
	frac := rank - float64(lo)
	return s[lo]*(1-frac) + s[hi]*frac
}

// LinFit — линейная регрессия y = a*x + b (np.polyfit степени 1).
func LinFit(xs, ys []float64) (a, b float64) {
	n := float64(len(xs))
	if n == 0 {
		return 0, 0
	}
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, sy / n
	}
	a = (n*sxy - sx*sy) / den
	b = (sy - a*sx) / n
	return a, b
}

// ---------- Морфология (heads.py) ----------

// run1dE — для каждого пикселя: все k соседей вдоль оси == true (эрозия).
// run1dD — хотя бы один из k соседей == true (дилатация).
// Реализовано через бегущую сумму.

func run1d(R *GridB, k, axis int, erode bool) *GridB {
	W, H := R.W, R.H
	pad := k / 2
	out := NewGridB(W, H)
	if axis == 1 {
		// P ширина W+k-1, R[j] на позиции j+pad; скользящая сумма ширины k
		PW := W + k - 1
		row := make([]int, PW)
		for y := 0; y < H; y++ {
			for i := range row {
				row[i] = 0
			}
			for x := 0; x < W; x++ {
				if R.At(y, x) {
					row[x+pad] = 1
				}
			}
			run := 0
			for i := 0; i < PW; i++ {
				run += row[i]
				if i >= k {
					run -= row[i-k]
				}
				if i >= k-1 {
					idx := i - k + 1
					ok := run == k
					if !erode {
						ok = run > 0
					}
					if ok {
						out.Pix[y*W+idx] = true
					}
				}
			}
		}
	} else {
		PH := H + k - 1
		col := make([]int, PH)
		for x := 0; x < W; x++ {
			for i := range col {
				col[i] = 0
			}
			for y := 0; y < H; y++ {
				if R.At(y, x) {
					col[y+pad] = 1
				}
			}
			run := 0
			for i := 0; i < PH; i++ {
				run += col[i]
				if i >= k {
					run -= col[i-k]
				}
				if i >= k-1 {
					idx := i - k + 1
					ok := run == k
					if !erode {
						ok = run > 0
					}
					if ok {
						out.Pix[idx*W+x] = true
					}
				}
			}
		}
	}
	return out
}

// Closing — закрытие вдоль оси (heads.py closing).
func Closing(R *GridB, k, axis int) *GridB {
	if k <= 0 {
		k = 1
	}
	d := run1d(R, k, axis, false)
	return run1d(d, k, axis, true)
}

// Opening — открытие вдоль оси.
func Opening(R *GridB, k, axis int) *GridB {
	if k <= 0 {
		k = 1
	}
	e := run1d(R, k, axis, true)
	return run1d(e, k, axis, false)
}

// FillHolesBox — заполнить замкнутый фон в бинарном патче (heads.py fill_holes_box).
func FillHolesBox(P *GridB) *GridB {
	H, W := P.H, P.W
	bg := NewGridB(W, H)
	for i := range P.Pix {
		bg.Pix[i] = !P.Pix[i]
	}
	seen := NewGridB(W, H)
	var queue []int
	for y := 0; y < H; y++ {
		for _, x := range [2]int{0, W - 1} {
			if bg.At(y, x) {
				seen.Pix[y*W+x] = true
				queue = append(queue, y*W+x)
			}
		}
	}
	for x := 0; x < W; x++ {
		for _, y := range [2]int{0, H - 1} {
			if bg.At(y, x) {
				seen.Pix[y*W+x] = true
				queue = append(queue, y*W+x)
			}
		}
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		cy, cx := p/W, p%W
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			ny, nx := cy+d[0], cx+d[1]
			if ny >= 0 && ny < H && nx >= 0 && nx < W && bg.At(ny, nx) && !seen.At(ny, nx) {
				seen.Pix[ny*W+nx] = true
				queue = append(queue, ny*W+nx)
			}
		}
	}
	out := NewGridB(W, H)
	for i := range seen.Pix {
		out.Pix[i] = !seen.Pix[i]
	}
	return out
}
