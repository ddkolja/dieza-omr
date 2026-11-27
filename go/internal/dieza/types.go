package dieza

import (
	"math"
	"math/big"
	"strings"
)

// Чистые типы/функции из assemble.py: StaffContext, HeadPitch, ключ, длительности.
// Повтор включаем сознательно: этот пакет самодостаточный перенос движка на Go.

const (
	STEPS      = "CDEFGAB"
	sharpOrder = "FCGDAEB"
	flatOrder  = "BEADGCF"
)

// CLEFRef — middle line (step idx, octave) для каждого ключа.
var CLEFRef = map[string][2]int{
	"TREBLE8": {6, 3}, "TREBLE": {6, 4}, "BASS": {1, 3}, "ALTO": {0, 4}, "TENOR": {5, 3},
}

type StaffContext struct {
	Clef   string
	Fifths int
}

// KeyAlter — знак ступени в тональности.
func (s *StaffContext) KeyAlter(step string) int {
	if s.Fifths > 0 {
		if n := strings.Index(sharpOrder, step); n >= 0 && n < s.Fifths {
			return 1
		}
	}
	if s.Fifths < 0 {
		n := -s.Fifths
		if m := strings.Index(flatOrder, step); m >= 0 && m < n {
			return -1
		}
	}
	return 0
}

// HeadPitch — staff_step: 0 = средняя линия, положительное = вниз.
func HeadPitch(staffStep float64, clef string) (step string, octave int) {
	ref, ok := CLEFRef[clef]
	if !ok {
		ref = CLEFRef["TREBLE"]
	}
	si, oc := ref[0], ref[1]
	n := si + oc*7 - roundInt(staffStep)
	step = string(STEPS[((n%7)+7)%7])
	octave = floorDiv(n, 7)
	return
}

func roundInt(x float64) int {
	// Python round(): округление к чётному (banker's rounding)
	return int(math.RoundToEven(x))
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// ChordDuration — базовая длительность и полная (с точками).
func ChordDuration(void, whole bool, flags, beams, dots int) (base, total *big.Rat) {
	switch {
	case whole:
		base = RF(1)
	case void:
		base = RF(1, 2)
	default:
		exp := flags
		if beams > exp {
			exp = beams
		}
		denom := new(big.Int).Lsh(big.NewInt(1), uint(exp))
		base = big.NewRat(1, denom.Int64()*4)
	}
	total = new(big.Rat).Set(base)
	add := new(big.Rat).Set(base)
	for i := 0; i < dots; i++ {
		add = new(big.Rat).Quo(add, RF(2))
		total = new(big.Rat).Add(total, add)
	}
	return base, total
}

// RestDur — длительности пауз.
var RestDur = map[string]*big.Rat{
	"BREVE_REST":    RF(2),
	"WHOLE_REST":    RF(1),
	"HALF_REST":     RF(1, 2),
	"QUARTER_REST":  RF(1, 4),
	"EIGHTH_REST":   RF(1, 8),
	"ONE_16TH_REST": RF(1, 16),
	"ONE_32ND_REST": RF(1, 32),
}
