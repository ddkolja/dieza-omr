package ml

import "testing"

// Модель закрашивает нижнюю часть штиля флажком: обломок в 20 px продлевается до конца флажка,
// целые штили и обломки без флажка остаются как были.
func TestRestoreFlaggedStems(t *testing.T) {
	const w, h = 80, 140
	fill := func(cls *Grid8, y0, y1, x0, x1 int, class uint8) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				cls.Pix[y*w+x] = class
			}
		}
	}
	cases := []struct {
		name   string
		draw   func(cls *Grid8)
		y0, y1 int // ожидаемые границы первой компоненты штиля
	}{
		{"flag below", func(c *Grid8) {
			fill(c, 20, 40, 30, 33, ClassStem)
			fill(c, 40, 75, 29, 45, ClassFlag)
		}, 20, 75},
		{"flag above", func(c *Grid8) {
			fill(c, 60, 80, 30, 33, ClassStem)
			fill(c, 25, 60, 30, 45, ClassFlag)
		}, 25, 80},
		{"staff line crosses the flag", func(c *Grid8) {
			fill(c, 20, 40, 30, 33, ClassStem)
			fill(c, 40, 75, 29, 45, ClassFlag)
			fill(c, 55, 58, 0, w, ClassStaff)
		}, 20, 75},
		{"no flag", func(c *Grid8) { fill(c, 20, 40, 30, 33, ClassStem) }, 20, 40},
		{"flag too far", func(c *Grid8) {
			fill(c, 20, 40, 30, 33, ClassStem)
			fill(c, 60, 90, 29, 45, ClassFlag)
		}, 20, 40},
		{"full stem untouched", func(c *Grid8) {
			fill(c, 20, 60, 30, 33, ClassStem)
			fill(c, 60, 90, 29, 45, ClassFlag)
		}, 20, 60},
		{"flag at the page edge", func(c *Grid8) {
			fill(c, 100, 120, 30, 33, ClassStem)
			fill(c, 120, h, 29, 45, ClassFlag)
		}, 100, h},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cls := NewGrid8(w, h)
			tc.draw(cls)
			comps, _ := CompsOf(cls, []uint8{ClassStem}, 15)
			got := restoreFlaggedStems(cls, comps)
			if len(got) != 1 || got[0].Y0 != tc.y0 || got[0].Y1 != tc.y1 {
				t.Errorf("got %+v, want one stem %d..%d", got, tc.y0, tc.y1)
			}
		})
	}
}

// Обломок вплотную к целому штилю не становится вторым штилем той же ноты.
func TestRestoreFlaggedStemsSkipsFragmentOfFullStem(t *testing.T) {
	cls := NewGrid8(80, 140)
	for y := 20; y < 100; y++ {
		class := uint8(ClassStem)
		if y >= 60 && y < 63 {
			class = ClassStaff
		} else if y >= 80 {
			class = ClassFlag
		}
		for x := 30; x < 33; x++ {
			cls.Pix[y*80+x] = class
		}
	}
	comps, _ := CompsOf(cls, []uint8{ClassStem}, 15)
	got := restoreFlaggedStems(cls, comps)
	if len(got) != 2 || got[1].Y1 != 80 {
		t.Errorf("fragment must stay short: %+v", got)
	}
}
