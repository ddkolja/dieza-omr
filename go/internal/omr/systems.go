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
	return InkFraction(b, x, y0, y1)
}

// InkFraction — экспортируемая обёртка inkFraction для отладочных команд.
func InkFraction(b *Bin, x int, y0, y1 float64) float64 {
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
	// края стана отстают от начала/конца чернил до полушага трассировки: ищем шире,
	// левая и финальная черты часто стоят прямо на краю чернил
	lo := max(0, left-sc.Interline*2)
	hi := min(b.W-1, right+sc.Interline*2)
	// покрытие чёрточкой для каждого стана и каждого столбца: меряем по полному
	// росту стана — трассировка линий ошибается до пары пикселей, и обрезка краёв
	// незаслуженно опустошала столбец настоящей черты
	cov := make([][]float64, len(sys.Staves))
	for k, si := range sys.Staves {
		st := &staves[si]
		cov[k] = make([]float64, hi+2)
		for x := lo; x <= hi; x++ {
			cov[k][x] = inkFraction(b, x, st.YAt(0, x)-float64(sc.Line), st.YAt(4, x)+float64(sc.Line))
		}
	}
	// на разных станах одна и та же черта может стоять на 6-8 пикселей в сторону
	// (плохая печать, остаточный наклон): мостим широким окном
	win := max(3, sc.Interline/3)
	// в многостановой системе настоящая черта проходит и через промежуток между
	// станами; штили нот в разных станах на близких x — нет. Это главный фильтр
	// ложных черт, поэтому отдельные столбцы промежутка не трогаем
	var gap []float64
	if len(sys.Staves) > 1 {
		top := &staves[sys.Staves[0]]
		bot := &staves[sys.Staves[len(sys.Staves)-1]]
		gap = make([]float64, hi+2)
		for x := lo; x <= hi; x++ {
			gap[x] = inkFraction(b, x, top.YAt(4, x)+float64(sc.Line), bot.YAt(0, x)-float64(sc.Line))
		}
	}
	var cols []int
	for x := lo; x <= hi; x++ {
		minC, sum := 1.0, 0.0
		for k := range sys.Staves {
			best := 0.0
			for dx := -win; dx <= win; dx++ {
				if xx := x + dx; xx >= lo && xx <= hi {
					best = math.Max(best, cov[k][xx])
				}
			}
			minC = math.Min(minC, best)
			sum += best
		}
		// пороги ниже, чем кажется нужным: у сканов черта за краем стана и линии
		// стана с ошибкой трассировки дают покрытие 0.75-0.85
		if minC < 0.75 || sum/float64(len(sys.Staves)) < 0.8 {
			continue
		}
		if len(gap) > 0 {
			// промежуток меряем узким окном: с широким он «кровоточит» в стороны
			// от настоящей черты и склеивает её со скобкой и краем стана.
			// Порог ниже станного: печать в промежутке часто разорвана (0.55-0.75),
			// а буквы и тире текста дают не больше 0.1 колонки
			best := 0.0
			for dx := -2; dx <= 2; dx++ {
				if xx := x + dx; xx >= lo && xx <= hi {
					best = math.Max(best, gap[xx])
				}
			}
			if best < 0.55 {
				continue
			}
		}
		cols = append(cols, x)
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
