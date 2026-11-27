package dieza

// Точные типы reader.py: Staff, Sym, Sheet. Поля и семантика повторяют Python.

// StaffPoint — точка линии стана (x, y).
type StaffPoint struct{ X, Y float64 }

// Staff — reader.py: Staff. Lines — 5 списков точек (x, y), сверху вниз.
type Staff struct {
	ID            int
	Left, Right   int
	Lines         [5][]StaffPoint
	System        int
	IndexInSystem int
}

// LineY — line_y(k, x): интерполяция по точкам линии k (np.interp).
func (s *Staff) LineY(k int, x float64) float64 {
	pts := s.Lines[k]
	if len(pts) == 0 {
		return 0
	}
	// np.interp: до первой точки — значение первой, после последней — последней
	if x <= pts[0].X {
		return pts[0].Y
	}
	for i := 1; i < len(pts); i++ {
		if x <= pts[i].X {
			t := (x - pts[i-1].X) / (pts[i].X - pts[i-1].X)
			return pts[i-1].Y + t*(pts[i].Y-pts[i-1].Y)
		}
	}
	return pts[len(pts)-1].Y
}

// Interline — interline(x).
func (s *Staff) Interline(x float64) float64 {
	return (s.LineY(4, x) - s.LineY(0, x)) / 4.0
}

// Step — staff step точки (0 = средняя линия, +1 на каждые пол-интерлайна вниз).
func (s *Staff) Step(x, y float64) float64 {
	mid := s.LineY(2, x)
	return (y - mid) / (s.Interline(x) / 2.0)
}

// Sym — reader.py: Sym. CX/CY материализованы при загрузке (cx = x + w/2).
type Sym struct {
	ID    int
	Kind  string
	Shape string
	X, Y  float64
	W, H  float64
	CX    float64
	CY    float64
	Staff int
	Pitch *float64
	Grade float64
	Attrs map[string]any
}

// Sheet — reader.py: Sheet.
type Sheet struct {
	Number    int
	Width     int
	Height    int
	Interline float64
	Staves    []*Staff
	StaffByID map[int]*Staff
	Systems   [][]int
	Syms      map[int]*Sym
	SymsList  []*Sym // порядок вставки (Python dict сохраняет порядок вставки)
	Rel       []Rel
	Binary    *Grid
	Stacks    [][][2]int
	HeadW     float64
	HeadH     float64
	LineT     float64
}

// Of — of(kind): символы указанного вида в порядке вставки.
func (s *Sheet) Of(kind string) []*Sym {
	var out []*Sym
	for _, sy := range s.SymsList {
		if sy.Kind == kind {
			out = append(out, sy)
		}
	}
	return out
}

// StaffOf — стан по id; nil, если нет.
func (s *Sheet) StaffOf(id int) *Staff {
	if s.StaffByID == nil {
		return nil
	}
	return s.StaffByID[id]
}

// Grid — бинарное изображение (numpy bool-массив). true = чернила.
type Grid struct {
	W, H int
	Pix  [][]bool
}

func NewGrid(pix [][]bool) *Grid {
	g := &Grid{Pix: pix}
	if len(pix) > 0 {
		g.W = len(pix[0])
	}
	g.H = len(pix)
	return g
}

func (g *Grid) At(y, x int) bool {
	if g == nil || y < 0 || y >= len(g.Pix) || x < 0 || x >= len(g.Pix[y]) {
		return false
	}
	return g.Pix[y][x]
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// SubGrid — копия прямоугольника A[y0:y1, x0:x1].
func (g *Grid) SubGrid(y0, y1, x0, x1 int) *Grid {
	h, w := g.H, g.W
	y0 = clamp(y0, 0, h)
	y1 = clamp(y1, 0, h)
	x0 = clamp(x0, 0, w)
	x1 = clamp(x1, 0, w)
	rows := make([][]bool, 0, y1-y0)
	for y := y0; y < y1; y++ {
		r := make([]bool, x1-x0)
		copy(r, g.Pix[y][x0:x1])
		rows = append(rows, r)
	}
	return &Grid{Pix: rows, W: x1 - x0, H: y1 - y0}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// AnyCol — R[y0:y1, x].any()
func (g *Grid) AnyCol(y0, y1, x int) bool {
	for i := y0; i < y1; i++ {
		if g.At(i, x) {
			return true
		}
	}
	return false
}

// CountCol — R[y0:y1, x].sum()
func (g *Grid) CountCol(y0, y1, x int) int {
	n := 0
	for i := y0; i < y1; i++ {
		if g.At(i, x) {
			n++
		}
	}
	return n
}

// AnyRow — R[y, x0:x1].any()
func (g *Grid) AnyRow(y, x0, x1 int) bool {
	for i := x0; i < x1; i++ {
		if g.At(y, i) {
			return true
		}
	}
	return false
}

// CountRow — R[y, x0:x1].sum()
func (g *Grid) CountRow(y, x0, x1 int) int {
	n := 0
	for i := x0; i < x1; i++ {
		if g.At(y, i) {
			n++
		}
	}
	return n
}

// ColsAny — R.any(axis=0)
func (g *Grid) ColsAny() []bool {
	out := make([]bool, g.W)
	for x := 0; x < g.W; x++ {
		for y := 0; y < g.H; y++ {
			if g.Pix[y][x] {
				out[x] = true
				break
			}
		}
	}
	return out
}

// RowsAny — R.any(axis=1)
func (g *Grid) RowsAny() []bool {
	out := make([]bool, g.H)
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			if g.Pix[y][x] {
				out[y] = true
				break
			}
		}
	}
	return out
}

// Rel — ребро графа (kind, source, target, attrs).
type Rel struct {
	Kind  string
	Src   int
	Tgt   int
	Attrs map[string]any
}
