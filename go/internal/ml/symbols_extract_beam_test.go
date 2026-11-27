package ml

import "testing"

// TestBeamRunsInWindowClipsUpperBoundLikeNumpySlice — symbols.py extract (строка 368):
// `seg = col[max(0,ya):max(0,yb)]`. numpy-срез клиппирует ОБЕ границы молча, даже если
// yb > len(col). До фикса Go клиппировал только нижнюю границу (max(0,ya)) и строил seg
// длиной (yb-ya) без ограничения по H — при штиле вниз у нижнего края страницы (yb > H)
// это обращение к col[i] с i>=len(col) панико­вало runtime-ом index out of range.
func TestBeamRunsInWindowClipsUpperBoundLikeNumpySlice(t *testing.T) {
	h := 50
	col := make([]bool, h)
	for y := 40; y < h; y++ {
		col[y] = true // луч тянется до самого низа страницы
	}
	ya, yb := 38, 100 // yb далеко за H=50, как у штиля вниз возле нижнего края
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("beamRunsInWindow паникует на yb>H (было до фикса): %v", r)
		}
	}()
	nb := beamRunsInWindow(col, ya, yb, h, 6) // thresh=0.3*IL=6
	if nb != 1 {
		t.Fatalf("beamRunsInWindow(col, %d, %d, %d, 6) = %d, want 1 (один run длиной 10 >= 6)", ya, yb, h, nb)
	}
}

// TestBeamRunsInWindowNegativeLowerBound — нижняя граница клиппируется к 0, как и раньше
// (col[max(0,ya):...] в Python), регрессия не должна менять это поведение.
func TestBeamRunsInWindowNegativeLowerBound(t *testing.T) {
	h := 50
	col := make([]bool, h)
	for y := 0; y < 8; y++ {
		col[y] = true
	}
	nb := beamRunsInWindow(col, -5, 10, h, 6)
	if nb != 1 {
		t.Fatalf("beamRunsInWindow с ya<0 = %d, want 1", nb)
	}
}

// TestBeamIDsInRunUsesFoundRunWindowNotOriginalWindow — symbols.py extract (строка 398):
// после through-поиска beam_ids пересчитывается по ОКНУ НАЙДЕННОГО ЛУЧА (bwin), а не по
// исходному ya/yb-окну, которое для through-поиска луч не содержало (иначе nb != 0 раньше).
// До фикса Go оставлял beamIDs от исходного окна (пустыми), из-за чего группировка по лучам
// дальше по пайплайну (build_chords/beam_states) ломалась.
func TestBeamIDsInRunUsesFoundRunWindowNotOriginalWindow(t *testing.T) {
	w, h := 40, 60
	beamMask := NewGridB(w, h)
	blab := make([]int32, w*h)
	// луч найден на строках 30..35 (run=6), метка label=7, далеко от исходного ya/yb окна стебля.
	for y := 30; y <= 35; y++ {
		for x := 10; x < 20; x++ {
			beamMask.Pix[y*w+x] = true
			blab[y*w+x] = 7
		}
	}
	x := 14
	dirn := 1 // штиль вниз, through-поиск идёт вниз (dirn=+1)
	run := 6
	yy := 36 // позиция ПОСЛЕ последнего совпавшего ряда (35+1)
	ids := beamIDsInRun(beamMask, blab, x, yy, dirn, run, w, h)
	if !ids[7] || len(ids) != 1 {
		t.Fatalf("beamIDsInRun() = %v, want {7}", ids)
	}
}
