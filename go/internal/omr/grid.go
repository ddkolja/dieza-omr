package omr

import (
	"math"
	"sort"
)

// Pt — точка в пикселях страницы.
type Pt struct{ X, Y float64 }

// Staff — стан: пять линий, каждая ломаная по страницы.
type Staff struct {
	Slope float64 // наклон линий, пикселей по вертикали на пиксель по горизонтали
	Lines [5][]Pt
	Left  int
	Right int
}

// YAt возвращает вертикальное положение линии i в столбце x.
func (s *Staff) YAt(i, x int) float64 {
	l := s.Lines[i]
	if len(l) == 0 {
		return 0
	}
	if float64(x) <= l[0].X {
		return l[0].Y + s.Slope*(float64(x)-l[0].X)
	}
	for k := 1; k < len(l); k++ {
		if float64(x) <= l[k].X {
			a, c := l[k-1], l[k]
			t := (float64(x) - a.X) / (c.X - a.X)
			return a.Y + t*(c.Y-a.Y)
		}
	}
	last := l[len(l)-1]
	return last.Y + s.Slope*(float64(x)-last.X)
}

// longRuns отмечает пиксели, лежащие в длинных горизонтальных чёрных пробегах — кандидаты в линии станов.
func longRuns(b *Bin, minLen int) []bool {
	m := make([]bool, b.W*b.H)
	for y := 0; y < b.H; y++ {
		x := 0
		for x < b.W {
			if !b.Pix[y*b.W+x] {
				x++
				continue
			}
			s := x
			for x < b.W && b.Pix[y*b.W+x] {
				x++
			}
			if x-s >= minLen {
				for i := s; i < x; i++ {
					m[y*b.W+i] = true
				}
			}
		}
	}
	return m
}

// EstimateSkew подбирает наклон страницы (тангенс угла), при котором линии станов лежат резче всего.
func EstimateSkew(m []bool, w, h int) float64 {
	best, bestScore := 0.0, -1.0
	for a := -0.012; a <= 0.01201; a += 0.0001 {
		proj := projection(m, w, h, a)
		var sc float64
		for _, v := range proj {
			sc += float64(v) * float64(v)
		}
		if sc > bestScore {
			best, bestScore = a, sc
		}
	}
	return best
}

func projection(m []bool, w, h int, slope float64) []int {
	proj := make([]int, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x += 2 {
			if m[y*w+x] {
				yy := y - int(math.Round(slope*float64(x)))
				if yy >= 0 && yy < h {
					proj[yy]++
				}
			}
		}
	}
	return proj
}

// FindStaves ищет станы страницы: пятёрки линий с шагом около интервала.
// Наклон оценивается отдельно по горизонтальным полосам: у сканов он меняется по высоте страницы.
func FindStaves(b *Bin, sc Scale) []Staff {
	minLen := max(sc.Interline*4, 60)
	m := longRuns(b, minLen)
	band := sc.Interline * 14
	step := sc.Interline * 5
	var staves []Staff
	for y0 := 0; y0 < b.H; y0 += step {
		y1 := min(b.H, y0+band)
		for _, st := range findInBand(b, m, sc, y0, y1) {
			mid := (st.Left + st.Right) / 2
			dup := false
			for k := range staves {
				if math.Abs(staves[k].YAt(0, mid)-st.YAt(0, mid)) < float64(sc.Interline)*2 {
					dup = true
					break
				}
			}
			if !dup {
				staves = append(staves, st)
			}
		}
		if y1 == b.H {
			break
		}
	}
	sort.Slice(staves, func(i, j int) bool {
		return staves[i].YAt(0, 1000) < staves[j].YAt(0, 1000)
	})
	return staves
}

// findInBand ищет станы, целиком лежащие в полосе строк [y0,y1).
func findInBand(b *Bin, m []bool, sc Scale, y0, y1 int) []Staff {
	w := b.W
	// маска только этой полосы (с запасом на наклон)
	mm := make([]bool, len(m))
	margin := int(0.012 * float64(w))
	for y := max(0, y0-margin); y < min(b.H, y1+margin); y++ {
		copy(mm[y*w:(y+1)*w], m[y*w:(y+1)*w])
	}
	slope := EstimateSkew(mm, w, b.H)
	proj := projection(mm, w, b.H, slope)

	thr := w / 24
	var peaks []float64
	y := y0
	for y < y1 {
		if proj[y] < thr {
			y++
			continue
		}
		var wsum, sum float64
		for y < b.H && proj[y] >= thr/2 {
			wsum += float64(y) * float64(proj[y])
			sum += float64(proj[y])
			y++
		}
		if sum > 0 {
			peaks = append(peaks, wsum/sum)
		}
	}
	sort.Float64s(peaks)

	var staves []Staff
	tol := float64(sc.Interline) * 0.3
	used := make([]bool, len(peaks))
	for i := range peaks {
		if used[i] || int(peaks[i])+sc.Interline*4+4 > y1 {
			continue
		}
		chain := []int{i}
		cur := peaks[i]
		for len(chain) < 5 {
			next, nd := -1, 1e9
			for j := chain[len(chain)-1] + 1; j < len(peaks); j++ {
				if peaks[j]-cur > float64(sc.Interline)+tol {
					break
				}
				d := math.Abs(peaks[j] - cur - float64(sc.Interline))
				if d <= tol && d < nd {
					next, nd = j, d
				}
			}
			if next < 0 {
				break
			}
			chain = append(chain, next)
			cur = peaks[next]
		}
		if len(chain) < 5 {
			continue
		}
		st := Staff{Slope: slope}
		for j, pi := range chain {
			used[pi] = true
			st.Lines[j] = traceLine(b, m, peaks[pi], slope, sc)
		}
		st.Left, st.Right = extent(&st)
		staves = append(staves, st)
	}
	return staves
}

// traceLine идёт вдоль линии шагами и в каждом берёт центр чернил возле ожидаемого положения.
func traceLine(b *Bin, m []bool, y0, slope float64, sc Scale) []Pt {
	const step = 32
	rad := sc.Line + 2
	var pts []Pt
	for x := 0; x < b.W; x += step {
		exp := y0 + slope*float64(x)
		var sum, n float64
		for yy := int(exp) - rad; yy <= int(exp)+rad; yy++ {
			for xx := x; xx < min(x+step, b.W); xx++ {
				if b.At(xx, yy) {
					sum += float64(yy)
					n++
				}
			}
		}
		if n >= float64(step)*0.85 {
			pts = append(pts, Pt{float64(x) + step/2, sum / n})
		}
	}
	return longestRun(pts, step)
}

// longestRun оставляет самый длинный непрерывный кусок линии (с разрывом не больше одного шага).
func longestRun(pts []Pt, step int) []Pt {
	if len(pts) == 0 {
		return pts
	}
	bestS, bestE, s := 0, 0, 0
	for i := 1; i <= len(pts); i++ {
		if i == len(pts) || pts[i].X-pts[i-1].X > float64(step)*2.1 {
			if pts[i-1].X-pts[s].X > pts[bestE].X-pts[bestS].X || bestE == 0 {
				bestS, bestE = s, i-1
			}
			s = i
		}
	}
	return pts[bestS : bestE+1]
}

func extent(s *Staff) (l, r int) {
	l, r = 1<<30, 0
	for _, ln := range s.Lines {
		if len(ln) == 0 {
			continue
		}
		l = min(l, int(ln[0].X))
		r = max(r, int(ln[len(ln)-1].X))
	}
	return
}
