package ml

import "testing"

// TestMedianFAveragesTwoMiddleElementsForEvenN — np.median при чётном n усредняет два
// средних элемента; до фикса MedianF брал только s[n/2] (верхний средний), сдвигая
// пороги (толщина луча, w_med мелких нот).
func TestMedianFAveragesTwoMiddleElementsForEvenN(t *testing.T) {
	// len=2: [5, 6] -> np.median = 5.5, не 6 (s[1]).
	if got := MedianF([]float64{5, 6}); got != 5.5 {
		t.Fatalf("MedianF([5,6]) = %v, want 5.5", got)
	}
	// len=4: [24, 24, 26, 26] -> median = (24+26)/2 = 25.
	if got := MedianF([]float64{24, 26, 24, 26}); got != 25 {
		t.Fatalf("MedianF([24,26,24,26]) = %v, want 25", got)
	}
	// len=1 (нечётное) — не меняется.
	if got := MedianF([]float64{7}); got != 7 {
		t.Fatalf("MedianF([7]) = %v, want 7", got)
	}
}

// TestMedianIMatchesPythonIntTruncation — symbols.py: cands.add(int(np.median(good_left))).
// np.median([100,103]) = 101.5, int(101.5) = 101 (Python int() усекает к нулю, не округляет).
// До фикса MedianI([100,103]) возвращал 103 (верхний средний элемент).
func TestMedianIMatchesPythonIntTruncation(t *testing.T) {
	if got := MedianI([]int{100, 103}); got != 101 {
		t.Fatalf("MedianI([100,103]) = %d, want 101 (int(np.median)=int(101.5)=101)", got)
	}
	if got := MedianI([]int{10}); got != 10 {
		t.Fatalf("MedianI([10]) = %d, want 10", got)
	}
}
