package ml

import (
	"math"
	"sort"
)

// Указатели и округления.

func FP(v float64) *float64 { return &v }
func BP(v bool) *bool       { return &v }
func IP(v int) *int         { return &v }

func floorF(v float64) float64 { return math.Floor(v) }
func ceilF(v float64) float64  { return math.Ceil(v) }

// roundF — Python round (банковское, half-even).
func roundF(v float64) float64 { return math.RoundToEven(v) }

// roundI — int(math.RoundToEven).
func roundI(v float64) int { return int(math.RoundToEven(v)) }

func absI(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ArgminI — индекс минимума (первый при равенстве), как np.argmin.
func ArgminI(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	best := 0
	for i := 1; i < len(vals); i++ {
		if vals[i] < vals[best] {
			best = i
		}
	}
	return best
}

func ternaryF(cond bool, a, b float64) float64 {
	if cond {
		return a
	}
	return b
}

// countRuns — число сегментов из подряд идущих единиц длиной >= thr (np.diff по краям).
func countRuns(seg []int, thr int) int {
	if len(seg) == 0 {
		return 0
	}
	// edges = diff(concat([[0], seg, [0]])); runs = idx(-1) - idx(+1); count runs >= thr
	n := 0
	inRun := false
	start := 0
	for i := 0; i < len(seg); i++ {
		if seg[i] == 1 && !inRun {
			inRun = true
			start = i
		} else if seg[i] == 0 && inRun {
			if i-start >= thr {
				n++
			}
			inRun = false
		}
	}
	if inRun && len(seg)-start >= thr {
		n++
	}
	return n
}

func meanObjCx(heads []*Obj) float64 {
	s := 0.0
	for _, h := range heads {
		s += h.Cx
	}
	return s / float64(len(heads))
}

func containsObj(lst []*Obj, o *Obj) bool {
	for _, x := range lst {
		if x == o {
			return true
		}
	}
	return false
}

func containsStr(lst []string, s string) bool {
	for _, x := range lst {
		if x == s {
			return true
		}
	}
	return false
}

func allLen1(systems [][]*MLStaff) bool {
	for _, s := range systems {
		if len(s) != 1 {
			return false
		}
	}
	return true
}

func dedupInts(xs []int) []int {
	if len(xs) == 0 {
		return xs
	}
	sort.Ints(xs)
	out := xs[:1]
	for _, x := range xs[1:] {
		if x != out[len(out)-1] {
			out = append(out, x)
		}
	}
	return out
}

// hasOtherStem — Python: `direct[h.id] - {s.id}` как булево (множество не пусто после
// удаления s.id). Истинно, если голова касается хотя бы одного штиля, отличного от s,
// даже если она при этом касается и самого s.
func hasOtherStem(stemIDs map[int]bool, sID int) bool {
	for id := range stemIDs {
		if id != sID {
			return true
		}
	}
	return false
}

func staffByID(staves []*MLStaff, id int) *MLStaff {
	for _, s := range staves {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// combinationsOf — все сочетания из k индексов 0..n-1 (порядок itertools.combinations).
func combinationsOf(n, k int) [][]int {
	if k < 0 || k > n {
		return nil
	}
	var out [][]int
	combo := make([]int, k)
	var rec func(start, depth int)
	rec = func(start, depth int) {
		if depth == k {
			c := make([]int, k)
			copy(c, combo)
			out = append(out, c)
			return
		}
		for i := start; i < n; i++ {
			combo[depth] = i
			rec(i+1, depth+1)
		}
	}
	rec(0, 0)
	return out
}
