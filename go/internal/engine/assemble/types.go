// Package assemble — ядро движка Dieza: типы и чистые функции, точный перенос
// Python-логики из app/dieza_engine/assemble.py и score.py (без numpy).
//
// Длительности — рациональные числа (math/big.Rat), как Fraction в Python.
package assemble

import (
	"math/big"
)

// Константы из assemble.py
const (
	STEPS      = "CDEFGAB"
	SHARPOrder = "FCGDAEB"
	FLATOrder  = "BEADGCF"
)

// CLEF_REF — middle line (step idx, octave) для каждого ключа.
var CLEFRef = map[string][2]int{
	"TREBLE8": {6, 3},
	"TREBLE":  {6, 4},
	"BASS":    {1, 3},
	"ALTO":    {0, 4},
	"TENOR":   {5, 3},
}

// F — удобная обёртка над big.Rat для длительностей (Fraction).
type F = *big.Rat

// Rat создаёт рациональное число n/d (или n/1 если d опущен).
func Rat(n int64, d ...int64) *big.Rat {
	if len(d) == 0 || d[0] == 0 {
		return big.NewRat(n, 1)
	}
	return big.NewRat(n, d[0])
}

// Note — нота (assemble.py: dataclass Note).
type Note struct {
	Step          string // 'C'..'B'
	Octave        int
	Alter         int // -2..2
	ExplicitAlter bool
	TieStart      bool
	HeadID        int
}

// Event — событие в голосе (assemble.py: dataclass Event).
// notes пустой = пауза.
type Event struct {
	X        float64
	Dur      *big.Rat
	Notes    []Note
	Dots     int
	Base     *big.Rat
	Lyric    *string
	Syllabic *string
	Fermata  bool
	Src      []interface{}
	Hidden   bool // скрытая пауза (время перекрёстной ноты в этом голосе)
}

// StaffContext — ключ и знаки стана (assemble.py: class StaffContext).
type StaffContext struct {
	Clef   string
	Fifths int
}

// KeyAlter — знак ступени в тональности (assemble.py: key_alter).
func (s *StaffContext) KeyAlter(step string) int {
	if s.Fifths > 0 && indexOf(SHARPOrder, step) >= 0 && indexOf(SHARPOrder, step) < s.Fifths {
		return 1
	}
	if s.Fifths < 0 {
		n := -s.Fifths
		if n <= len(FLATOrder) && indexOf(FLATOrder, step) >= 0 && indexOf(FLATOrder, step) < n {
			return -1
		}
	}
	return 0
}

// HeadPitch — высота ноты по позиции на стане и ключу (assemble.py: head_pitch).
// staff_step: 0 = средняя линия, положительное = вниз.
func HeadPitch(staffStep float64, clef string) (step string, octave int) {
	ref, ok := CLEFRef[clef]
	if !ok {
		ref = CLEFRef["TREBLE"]
	}
	si, oc := ref[0], ref[1]
	n := si + oc*7 - int(round(staffStep))
	step = string(STEPS[((n%7)+7)%7])
	octave = floorDiv(n, 7)
	return
}

// ChordDuration — базовая длительность и полная (с точками) из assemble.py:
// chord_duration. whole -> целая, void -> половинная, иначе четверть / 2^(max(flags,beams)).
func ChordDuration(void, whole bool, flags, beams, dots int) (base, total *big.Rat) {
	switch {
	case whole:
		base = Rat(1)
	case void:
		base = Rat(1, 2)
	default:
		exp := flags
		if beams > exp {
			exp = beams
		}
		// 1/4 / 2^exp
		denom := new(big.Int).Lsh(big.NewInt(1), uint(exp))
		base = big.NewRat(1, denom.Int64()*4)
	}
	total = new(big.Rat).Set(base)
	add := new(big.Rat).Set(base)
	for i := 0; i < dots; i++ {
		add = new(big.Rat).Quo(add, Rat(2))
		total = new(big.Rat).Add(total, add)
	}
	return base, total
}

// RestDur — длительности пауз (assemble.py: REST_DUR).
var RestDur = map[string]*big.Rat{
	"BREVE_REST":    Rat(2),
	"WHOLE_REST":    Rat(1),
	"HALF_REST":     Rat(1, 2),
	"QUARTER_REST":  Rat(1, 4),
	"EIGHTH_REST":   Rat(1, 8),
	"ONE_16TH_REST": Rat(1, 16),
	"ONE_32ND_REST": Rat(1, 32),
}

// Meters — поддерживаемые размеры (score.py: METERS), ключ — (num, den).
var MeterSigs = []struct{ Num, Den int64 }{
	{3, 4}, {4, 4}, {2, 4}, {3, 8}, {3, 2}, {9, 8}, {5, 4},
}

// RestHome — позиция паузы (score.py: REST_HOME).
const (
	RestWholeHome = -1.5
	RestHalfHome  = -0.5
)

func indexOf(s string, ch string) int {
	for i := 0; i < len(s); i++ {
		if string(s[i]) == ch {
			return i
		}
	}
	return -1
}

func round(x float64) int {
	if x < 0 {
		return int(x - 0.5)
	}
	return int(x + 0.5)
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}
