package ml

import "testing"

func TestStavesFromKeepsStaffLineLabelledOther(t *testing.T) {
	const w, h, top = 1200, 400, 100
	line := func(c *Grid8, y int, class uint8) {
		for x := 0; x < w; x++ {
			c.Pix[y*w+x], c.Pix[(y+1)*w+x] = class, class
		}
	}
	tests := []struct {
		name   string
		staff  int // сколько верхних линий размечено как ClassStaff
		otherY int // где проходит линия ClassOther
		want   int
	}{
		{"fifth line labelled other", 4, top + 4*ILI, 1},
		{"syllable extender below four lines", 4, top + 4*ILI + 50, 0},
		{"syllable extender below a full staff", 5, top + 4*ILI + 50, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewGrid8(w, h)
			for i := 0; i < tt.staff; i++ {
				line(c, top+i*ILI, ClassStaff)
			}
			line(c, tt.otherY, ClassOther)
			if got := len(StavesFrom(c, nil)); got != tt.want {
				t.Fatalf("staves = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestAddMissingStavesKeepsFoundOnes(t *testing.T) {
	at := func(top float64) *StaffLine { return &StaffLine{Xmax: 1000, TopB: top, BotB: top + 4*IL} }
	a, c := at(100), at(500)
	got := addMissingStaves([]*StaffLine{a, c}, []*StaffLine{at(103), at(300), at(498)}, 500)
	if len(got) != 3 || got[0] != a || got[2] != c || got[1].TopB != 300 {
		t.Fatalf("unexpected staves: %d", len(got))
	}
}
