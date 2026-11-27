package ml

import (
	"math"
	"testing"
)

// стан из пяти линий с шагом il, толщиной 2 px, от x0 до x1; slope — наклон (px на px)
func drawStaff(g *GridB, top int, il int, x0, x1 int, slope float64) {
	for k := 0; k < 5; k++ {
		for x := x0; x < x1; x++ {
			y := top + k*il + int(math.Round(slope*float64(x)))
			for t := 0; t < 2; t++ {
				if y+t >= 0 && y+t < g.H {
					g.Pix[(y+t)*g.W+x] = true
				}
			}
		}
	}
}

func TestFindStavesWhiteMarginsDoNotShiftLines(t *testing.T) {
	// поля 200 px слева и справа пустые: прежняя «доводка» сдвигала линию примерно на 3 px
	g := NewGridB(2400, 900)
	drawStaff(g, 300, 20, 200, 2200, 0)
	st := FindStaves(g, 240)
	if len(st) != 1 {
		t.Fatalf("staves=%d", len(st))
	}
	for _, x := range []float64{300, 1200, 2100} {
		if d := math.Abs(st[0].Top(x) - 300.5); d > 1.5 {
			t.Fatalf("top at x=%v is %.1f, want ≈300.5", x, st[0].Top(x))
		}
		if d := math.Abs(st[0].Bot(x) - 380.5); d > 1.5 {
			t.Fatalf("bot at x=%v is %.1f, want ≈380.5", x, st[0].Bot(x))
		}
	}
}

func TestFindStavesTiltedAndTwoStaves(t *testing.T) {
	g := NewGridB(2400, 1400)
	drawStaff(g, 200, 20, 100, 2300, 0.004)
	drawStaff(g, 800, 20, 100, 2300, 0.004)
	st := FindStaves(g, 240)
	if len(st) != 2 {
		t.Fatalf("staves=%d", len(st))
	}
	if st[0].Top(0) >= st[1].Top(0) {
		t.Fatal("staves must be sorted top to bottom")
	}
	// наклон 0.004 px/px: у x=2000 линия ниже на 8 px
	if d := math.Abs((st[0].Top(2000) - st[0].Top(200)) - 0.004*1800); d > 1 {
		t.Fatalf("slope not followed: %.2f", st[0].Top(2000)-st[0].Top(200))
	}
}

func TestFindStavesIgnoresTextRows(t *testing.T) {
	g := NewGridB(1200, 600)
	drawStaff(g, 200, 20, 50, 1150, 0)
	for x := 100; x < 400; x++ { // сплошная строка текста-линии вне стана: не равноотстоящая пятёрка
		g.Pix[500*1200+x] = true
	}
	if n := len(FindStaves(g, 240)); n != 1 {
		t.Fatalf("staves=%d", n)
	}
}
