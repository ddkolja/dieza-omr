package omr

// Scale — размеры страницы в пикселях: толщина линии стана и расстояние между линиями.
type Scale struct {
	Line      int // толщина линии стана
	Interline int // расстояние между центрами соседних линий
}

// ComputeScale находит самые частые длины вертикальных чёрных пробегов (толщина линии)
// и сумм «чёрный + белый» (интервал между линиями).
func ComputeScale(b *Bin) Scale {
	const maxRun = 80
	black := make([]int, maxRun+1)
	pair := make([]int, 2*maxRun+1)
	for x := 0; x < b.W; x++ {
		y := 0
		for y < b.H {
			if !b.Pix[y*b.W+x] {
				y++
				continue
			}
			s := y
			for y < b.H && b.Pix[y*b.W+x] {
				y++
			}
			bl := y - s
			if bl <= maxRun {
				black[bl]++
			}
			ws := y
			for y < b.H && !b.Pix[y*b.W+x] {
				y++
			}
			wl := y - ws
			if y < b.H && bl <= maxRun && wl <= maxRun {
				pair[bl+wl]++
			}
		}
	}
	line := argmax(black[1:]) + 1
	// интервал не может быть меньше 2 толщин линии
	inter := 0
	best := -1
	for i := 2*line + 2; i < len(pair); i++ {
		if pair[i] > best {
			best, inter = pair[i], i
		}
	}
	return Scale{Line: line, Interline: inter}
}

func argmax(a []int) int {
	bi, bv := 0, -1
	for i, v := range a {
		if v > bv {
			bi, bv = i, v
		}
	}
	return bi
}
