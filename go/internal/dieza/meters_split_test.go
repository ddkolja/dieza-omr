package dieza

import (
	"math/big"
	"testing"
)

// TestMulIntRatExactForValuesBeyondFloat64Mantissa — mulIntRat реализует Python
// `int(dur * v)` на Fraction, т.е. ТОЧНОЕ усечение рационального числа к нулю.
// До фикса здесь использовался переход через big.Rat.Float64(), который округляет
// целые значения за пределами 53-битной мантиссы float64 до соседнего чётного —
// 2^53+1 округлялся вниз до 2^53, и int() терял единицу.
func TestMulIntRatExactForValuesBeyondFloat64Mantissa(t *testing.T) {
	// 2^53+1 — наименьшее целое, которое float64 не может представить точно.
	r := big.NewRat(9007199254740993, 1)
	got := mulIntRat(r, 1)
	want := 9007199254740993
	if got != want {
		t.Fatalf("mulIntRat(2^53+1, 1) = %d, хотел %d (точное усечение, без потери через float64)", got, want)
	}
}

// TestExactFloorDivExactForValuesBeyondFloat64Mantissa — split_measures (score.py:365)
// вычисляет idx = int(start/M) на точных Fraction; переход через float64 (ratFloat) мог
// увести idx на единицу для той же причины, что и mulIntRat выше.
func TestExactFloorDivExactForValuesBeyondFloat64Mantissa(t *testing.T) {
	a := big.NewRat(9007199254740993, 1)
	b := RF(1)
	got := exactFloorDiv(a, b)
	want := 9007199254740993
	if got != want {
		t.Fatalf("exactFloorDiv(2^53+1, 1) = %d, хотел %d", got, want)
	}
}

// TestSplitMeasuresTwoBarSplit — функциональная проверка: такт длиной 2*M с нотами
// делится на 2 части ровно по M, события режутся на границе с tie_start.
func TestSplitMeasuresTwoBarSplit(t *testing.T) {
	M := RF(1, 4) // 1/4 meter (напр. 2/8 долей по школьной записи как 1/4)
	m := &Measure{
		Left: 0, Right: 100,
		Voices: map[[2]int][]*Event{
			{0, 0}: {
				{X: 0, Dur: RF(3, 8), Base: RF(3, 8), Notes: []Note{{Step: "C", Octave: 4}}},
				{X: 1, Dur: RF(1, 8), Base: RF(1, 8), Notes: []Note{{Step: "D", Octave: 4}}},
			},
		},
	}
	res := SplitMeasures([]*Measure{m}, []F{M})
	if len(res) != 2 {
		t.Fatalf("SplitMeasures вернул %d тактов, хотел 2 (длина такта 1/2 = 2*M=1/4)", len(res))
	}
	v0 := res[0].Voices[[2]int{0, 0}]
	v1 := res[1].Voices[[2]int{0, 0}]
	var s0, s1 big.Rat
	for _, e := range v0 {
		s0.Add(&s0, e.Dur)
	}
	for _, e := range v1 {
		s1.Add(&s1, e.Dur)
	}
	if s0.Cmp(M) != 0 {
		t.Fatalf("сумма длительностей первой половины = %v, хотел %v", &s0, M)
	}
	if s1.Cmp(M) != 0 {
		t.Fatalf("сумма длительностей второй половины = %v, хотел %v", &s1, M)
	}
	if len(v0) == 0 || len(v0[len(v0)-1].Notes) == 0 || !v0[len(v0)-1].Notes[0].TieStart {
		t.Fatalf("нота, разрезанная на границе такта, должна получить TieStart=true")
	}
}
