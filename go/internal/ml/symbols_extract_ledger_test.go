package ml

import "testing"

// Точная модель размечает добавочную линию одним рядом пикселей, середину — иногда как staff.
// Прежнее правило «не меньше двух рядов ledger» выбрасывало такие ноты (альт «Сосны», ля и си малой октавы).
func TestHasThinLedgerLine(t *testing.T) {
	const w, h = 60, 60
	const staffLine, headY = 10, 50
	row := func(cls *Grid8, y, x0, x1 int, class uint8) {
		for x := x0; x < x1; x++ {
			cls.Pix[y*w+x] = class
		}
	}
	cases := []struct {
		name string
		draw func(cls *Grid8)
		want bool
	}{
		{"thin ledger line", func(c *Grid8) { row(c, 30, 15, 45, ClassLedger) }, true},
		{"line labelled staff with ledger ends", func(c *Grid8) {
			row(c, 30, 15, 45, ClassStaff)
			row(c, 30, 15, 17, ClassLedger)
		}, true},
		{"stray ledger pixels", func(c *Grid8) { row(c, 30, 20, 25, ClassLedger) }, false},
		{"staff without ledger", func(c *Grid8) { row(c, 30, 0, w, ClassStaff) }, false},
		{"noise on the staff line itself", func(c *Grid8) {
			row(c, staffLine+1, 0, w, ClassStaff)
			row(c, staffLine+1, 20, 22, ClassLedger)
		}, false},
		{"empty", func(*Grid8) {}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cls := NewGrid8(w, h)
			tc.draw(cls)
			if got := hasThinLedgerLine(cls, staffLine, headY, 10, 50, true); got != tc.want {
				t.Errorf("head below staff: got %v, want %v", got, tc.want)
			}
			// То же зеркально: голова над станом, линия стана внизу диапазона.
			flipped := NewGrid8(w, h)
			for y := 0; y < h; y++ {
				copy(flipped.Pix[(h-1-y)*w:(h-y)*w], cls.Pix[y*w:(y+1)*w])
			}
			if got := hasThinLedgerLine(flipped, h-headY, h-staffLine, 10, 50, false); got != tc.want {
				t.Errorf("head above staff: got %v, want %v", got, tc.want)
			}
		})
	}
	// Границы за пределами страницы не должны ронять разбор.
	hasThinLedgerLine(NewGrid8(w, h), -5, h+50, -10, w+50, true)
}
