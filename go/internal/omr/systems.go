package omr

import (
	"math"
	"sort"
)

// System — группа станов, соединённых общей левой чертой (хор, фортепиано, партитура).
type System struct {
	Staves   []int // номера станов в списке страницы, сверху вниз
	Barlines []int // x-координаты тактовых черт, по возрастанию (включая левую и правую границы)
}

// inkFraction — доля чёрных пикселей столбца x между y0 и y1.
func inkFraction(b *Bin, x int, y0, y1 float64) float64 {
	a, c := int(y0), int(y1)
	if c <= a {
		return 0
	}
	n := 0
	for y := a; y <= c; y++ {
		if b.At(x, y) {
			n++
		}
	}
	return float64(n) / float64(c-a+1)
}

// GroupSystems объединяет станы, у которых слева есть чёрта, идущая через промежуток между ними.
func GroupSystems(b *Bin, staves []Staff, sc Scale) []System {
	order := make([]int, len(staves))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return staves[order[i]].YAt(0, staves[order[i]].Left) < staves[order[j]].YAt(0, staves[order[j]].Left)
	})
	var systems []System
	for k, si := range order {
		if k > 0 {
			prev := &staves[order[k-1]]
			cur := &staves[si]
			x0 := max(prev.Left, cur.Left)
			if joined(b, prev, cur, x0) {
				systems[len(systems)-1].Staves = append(systems[len(systems)-1].Staves, si)
				continue
			}
		}
		systems = append(systems, System{Staves: []int{si}})
	}
	return systems
}

func joined(b *Bin, upper, lower *Staff, x0 int) bool {
	for dx := -20; dx <= 100; dx++ {
		x := x0 + dx
		y0 := upper.YAt(4, x)
		y1 := lower.YAt(0, x)
		if inkFraction(b, x, y0, y1) > 0.85 {
			return true
		}
	}
	return false
}

// FindBarlines находит тактовые черты системы: столбцы, где чёрная вертикаль идёт через все станы системы.
func FindBarlines(b *Bin, staves []Staff, sys *System, sc Scale) {
	if len(sys.Staves) == 0 {
		return
	}
	left, right := 1<<30, 0
	for _, si := range sys.Staves {
		left = min(left, staves[si].Left)
		right = max(right, staves[si].Right)
	}
	// покрытие чёрточкой для каждого стана и каждого столбца
	cov := make([][]float64, len(sys.Staves))
	for k, si := range sys.Staves {
		st := &staves[si]
		cov[k] = make([]float64, right+2)
		for x := left; x <= right; x++ {
			cov[k][x] = inkFraction(b, x, st.YAt(0, x)+float64(sc.Line), st.YAt(4, x)-float64(sc.Line))
		}
	}
	// на разных станах одна и та же черта может стоять на 2-4 пикселя в сторону: смотрим окно
	win := max(3, sc.Interline/5)
	var cols []int
	for x := left; x <= right; x++ {
		minC, sum := 1.0, 0.0
		for k := range sys.Staves {
			best := 0.0
			for dx := -win; dx <= win; dx++ {
				if xx := x + dx; xx >= left && xx <= right {
					best = math.Max(best, cov[k][xx])
				}
			}
			minC = math.Min(minC, best)
			sum += best
		}
		// сама точка должна быть чёрной хотя бы на одном стане
		own := 0.0
		for k := range sys.Staves {
			own = math.Max(own, cov[k][x])
		}
		if minC >= 0.8 && sum/float64(len(sys.Staves)) >= 0.9 && own >= 0.8 {
			cols = append(cols, x)
		}
	}
	// соседние столбцы — одна черта; жирные и двойные склеиваем в одну
	var bars []int
	for i := 0; i < len(cols); {
		j := i
		for j+1 < len(cols) && cols[j+1]-cols[j] <= sc.Interline/2 {
			j++
		}
		bars = append(bars, (cols[i]+cols[j])/2)
		i = j + 1
	}
	sys.Barlines = bars
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
