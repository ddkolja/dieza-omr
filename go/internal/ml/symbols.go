package ml

// ProbMap — вероятности от сегментатора (пока только head).
type ProbMap struct {
	Head []float32 // [H*W]
}

// Obj — музыкальный символ (symbols.py Obj).
type Obj struct {
	ID             int
	Kind           string
	Y0, X0, Y1, X1 float64
	Cx, Cy, W, H   float64
	X, Y           float64

	// динамические атрибуты (__dict__.update)
	Staff     int
	Step      int
	Pitch     float64
	Hk        string // 'black'|'half'|'whole'
	Shape     string
	Sign      int
	Acy       float64
	NearClef  bool
	Dots      int
	Kindc     string // 'TREBLE'|'BASS' (clef)
	ShapeAttr string
}

var objCounter int

// NewObj — создаёт символ с уникальным ID (как Obj._n в Python).
func NewObj(kind string, y0, x0, y1, x1 float64) *Obj {
	objCounter++
	o := &Obj{Kind: kind, Y0: y0, X0: x0, Y1: y1, X1: x1}
	o.ID = objCounter
	o.Cx, o.Cy = (x0+x1)/2, (y0+y1)/2
	o.W, o.H = x1-x0, y1-y0
	o.X, o.Y = x0, y0
	return o
}

// Chord — аккорд (dict в res['chords']).
type Chord struct {
	X            float64
	StemX        *float64
	Tip          *float64
	Up           *bool
	Heads        []*Obj
	Flags        int
	Beams        int
	Stem         *int
	Dots         int
	Void         bool
	Whole        bool
	BeamIDs      map[int]bool
	Syll         []*Obj
	Fermata      bool
	Alters       map[int]string
	DotHeads     map[int]bool
	StemlessKind string
	Recovered    bool
}

// Result — результат extract (res dict).
type Result struct {
	Staves     []*MLStaff
	Systems    [][]*MLStaff
	Sysbars    map[int][][2]int
	Chords     map[int][]*Chord
	Rests      map[int][]*Obj
	Bars       map[int][]float64
	Keys       map[int][]*Obj
	Clefs      map[int][]*Obj
	Timesig    map[int][]*Obj
	Stems      []*Obj
	BeamValid  *GridB
	TimeSymbol string
	Amb        []Amb
	Accs       []*Obj // акциденции (не ставшие ключами)
	Header     map[string]any
	Meters     map[int]int
}

type Amb struct {
	Shape string
	Pairs [][2]any // (chord, head)
}

// MLStaff — стан (symbols.py MLStaff).
type MLStaff struct {
	ID            int
	Line          *StaffLine
	Left, Right   int
	System        int
	IndexInSystem int
}

func (s *MLStaff) lineY(k int, x float64) float64 {
	t, b := s.Line.Top(x), s.Line.Bot(x)
	return t + (b-t)*float64(k)/4.0
}

// LineY — exported обёртка.
func (s *MLStaff) LineY(k int, x float64) float64 {
	return s.lineY(k, x)
}

func (s *MLStaff) Interline(x float64) float64 {
	return (s.Line.Bot(x) - s.Line.Top(x)) / 4.0
}

func (s *MLStaff) Step(x, y float64) float64 {
	return (y - s.lineY(2, x)) / (s.Interline(x) / 2)
}

const IL = 20.0
const ILI = 20

// StavesFrom — symbols.py staves_from.
// FindStaves работает с маской ClassStaff+ClassLedger (без полного чёрного изображения),
// так как нотные символы создают ложные пики.
func StavesFrom(cls *Grid8, gray []uint8) []*MLStaff {
	// Используем только mask Staff+Ledger — U-Net уже хорошо выделил станы
	blackMask := NewGridB(cls.W, cls.H)
	for i, v := range cls.Pix {
		if v == ClassStaff || v == ClassLedger {
			blackMask.Pix[i] = true
		}
	}
	raw := FindStaves(blackMask, 240)
	var out []*MLStaff
	for _, s := range raw {
		bandCols := []int{}
		for x := 0; x < cls.W; x += 4 {
			t, b := s.Top(float64(x)), s.Bot(float64(x))
			y0 := int(maxf(0, t-2))
			y1 := int(minf(float64(cls.H), b+3))
			if y1 > y0 {
				cnt := 0
				for yy := y0; yy < y1; yy++ {
					if cls.At(yy, x) == ClassStaff {
						cnt++
					}
				}
				if cnt >= 3 {
					bandCols = append(bandCols, x)
				}
			}
		}
		var left, right int
		if len(bandCols) > 0 {
			type run struct{ s, e int }
			var runs []run
			start, prev := bandCols[0], bandCols[0]
			for _, x := range bandCols[1:] {
				if x-prev > int(3*IL) {
					runs = append(runs, run{start, prev})
					start = x
				}
				prev = x
			}
			runs = append(runs, run{start, prev})
			var solid []run
			for _, r := range runs {
				if r.e-r.s >= int(4*IL) {
					solid = append(solid, r)
				}
			}
			if len(solid) == 0 {
				best := runs[0]
				for _, r := range runs {
					if r.e-r.s > best.e-best.s {
						best = r
					}
				}
				solid = []run{best}
			}
			left, right = solid[0].s, solid[len(solid)-1].e
		} else {
			left, right = s.Xmin+110, s.Xmax-110
		}
		st := &MLStaff{ID: len(out) + 1, Line: s, Left: maxI(0, left), Right: right}
		xm := float64(left+right) / 2
		if len(out) > 0 && absf(out[len(out)-1].lineY(0, xm)-st.lineY(0, xm)) < 2*IL {
			if right-left > out[len(out)-1].Right-out[len(out)-1].Left {
				st.ID = out[len(out)-1].ID
				out[len(out)-1] = st
			}
			continue
		}
		out = append(out, st)
	}
	return out
}

func maskOf(cls *Grid8, id uint8) *GridB {
	m := NewGridB(cls.W, cls.H)
	for i, v := range cls.Pix {
		if v == id {
			m.Pix[i] = true
		}
	}
	return m
}

// NearestStaff — symbols.py nearest_staff.
func NearestStaff(staves []*MLStaff, x, y float64) *MLStaff {
	var best *MLStaff
	var bestD float64
	for _, s := range staves {
		if !(float64(s.Left)-40 <= x && x <= float64(s.Right)+40) {
			continue
		}
		d := absf((s.lineY(0, x)+s.lineY(4, x))/2 - y)
		if best == nil || d < bestD {
			bestD = d
			best = s
		}
	}
	if best != nil && bestD < 7*IL {
		return best
	}
	return nil
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minI(a, b int) int {
	if a < b {
		return a
	}
	return b
}
