package ml

import "testing"

// mkRepairPage — синтетическая страница 600x320: два горизонтальных стана (интерлайн 15px,
// в допустимых для find_staves пределах 12..40), стан0 y=50..110, стан1 y=200..260,
// разрыв между ними 90px (gap_barlines: h = 90-8 = 82, в пределах 40..600). Линии станов
// нарисованы на всю ширину, чтобы все три скользящих окна (win=240, шаг 120, x0=0,120,240)
// увидели одинаковый паттерн и прошли фильтр len(group)>=3.
func mkRepairPage(w, h int) []uint8 {
	gray := make([]uint8, w*h)
	for i := range gray {
		gray[i] = 255
	}
	drawRow := func(y int) {
		for x := 0; x < w; x++ {
			gray[y*w+x] = 0
		}
	}
	for _, y := range []int{50, 65, 80, 95, 110} {
		drawRow(y)
	}
	for _, y := range []int{200, 215, 230, 245, 260} {
		drawRow(y)
	}
	return gray
}

func drawVStroke(gray []uint8, w, x0, y0, y1 int) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x0+3; x++ {
			gray[y*w+x] = 0
		}
	}
}

func TestRepairBarlinesNoGapStroke(t *testing.T) {
	const W, H = 600, 320
	gray := mkRepairPage(W, H)
	_, rep := RepairBarlines(gray, W, H)
	if rep.Staves != 2 {
		t.Fatalf("ожидал 2 найденных стана, получил %d", rep.Staves)
	}
	if len(rep.Barlines) != 0 {
		t.Fatalf("без штриха в разрыве ожидал 0 тактовых черт, получил %d: %+v", len(rep.Barlines), rep.Barlines)
	}
}

// TestRepairBarlinesFillsGap — штрих, видимый только в разрыве между станами (как
// Mensurstrich-печать), должен быть найден и перерисован сплошной чертой через ОБА стана
// целиком (от верхней линии верхнего стана до нижней линии нижнего — barlines.py repair:
// y0=up.top(x), y1=lo.bot(x)), а не только в самом разрыве.
func TestRepairBarlinesFillsGap(t *testing.T) {
	const W, H = 600, 320
	gray := mkRepairPage(W, H)
	// штрих в разрыве (114..196: внутри gap_barlines' окна g0=bot(110)+4=114, g1=top(200)-4=196)
	drawVStroke(gray, W, 239, 114, 196)

	out, rep := RepairBarlines(gray, W, H)
	if rep.Staves != 2 {
		t.Fatalf("ожидал 2 стана, получил %d", rep.Staves)
	}
	if len(rep.Barlines) != 1 {
		t.Fatalf("ожидал ровно 1 найденную тактовую черту, получил %d: %+v", len(rep.Barlines), rep.Barlines)
	}
	b := rep.Barlines[0]
	if b.X < 235 || b.X > 245 {
		t.Fatalf("x найденной черты=%d, ожидал около 240", b.X)
	}
	if b.Y0 != 50 || b.Y1 != 260 {
		t.Fatalf("черта должна перерисоваться через весь стан (50..260), получил y0=%d y1=%d", b.Y0, b.Y1)
	}
	// между станами (внутри исходного штриха) — чёрный и до, и после
	if out[150*W+240] != 0 {
		t.Fatalf("пиксель в разрыве (y=150,x=240) должен остаться чёрным")
	}
	// внутри стана 0, между линиями (y=72, не совпадает ни с одной линией) — изначально
	// фон (255), после ремонта должен стать чёрным: черта дотягивается через весь стан,
	// а не только через разрыв.
	if out[72*W+240] != 0 {
		t.Fatalf("пиксель внутри стана (y=72,x=240) должен стать чёрным после ремонта, получил %d", out[72*W+240])
	}
	// далеко от черты (x=0, тот же y=72) ничего не поменялось
	if out[72*W+0] != 255 {
		t.Fatalf("пиксель вдали от черты (x=0) не должен меняться, получил %d", out[72*W+0])
	}
}
