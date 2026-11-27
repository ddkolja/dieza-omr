package dieza

import (
	"testing"

	"dieza-omr/internal/ml"
)

func mkPage(systems ...[]string) *PageInfo {
	res := &ml.Result{Clefs: map[int][]*ml.Obj{}, Chords: map[int][]*ml.Chord{}}
	id := 0
	for si, cl := range systems {
		var sys []*ml.MLStaff
		for _, c := range cl {
			s := &ml.MLStaff{ID: id, System: si}
			res.Clefs[id] = []*ml.Obj{{Kindc: c, Cx: 0, W: 20, H: 60}}
			sys = append(sys, s)
			id++
		}
		res.Systems = append(res.Systems, sys)
	}
	return &PageInfo{Res: res}
}

func TestPartMapsSameStaves(t *testing.T) {
	p := mkPage([]string{"TREBLE", "TREBLE", "BASS", "BASS"}, []string{"TREBLE", "TREBLE", "BASS", "BASS"})
	m := PartMaps([]*PageInfo{p})
	if !eqInts(m.Maps[sysKey{1, 0}], 0, 1, 2, 3) || !eqInts(m.Maps[sysKey{1, 1}], 0, 1, 2, 3) {
		t.Fatalf("unexpected %v", m.Maps)
	}
}

func TestPartMapsMutePairIsPiano(t *testing.T) {
	p := mkPage([]string{"TREBLE", "TREBLE", "BASS", "BASS"}, []string{"TREBLE", "BASS"})
	m := PartMaps([]*PageInfo{p})
	// система из двух станов без текста — рояль отдельно (pianoish): две нижние партии
	if !eqInts(m.Maps[sysKey{1, 1}], 2, 3) {
		t.Fatalf("unexpected %v", m.Maps[sysKey{1, 1}])
	}
}

func TestPieceKeysContinuity(t *testing.T) {
	p := mkPage([]string{"TREBLE", "BASS"}, []string{"TREBLE", "BASS"}, []string{"TREBLE", "BASS"})
	for i, s := range []int{0, 1, 2} {
		_ = i
		_ = s
	}
	got := PieceKeys([]*PageInfo{p}, nil)
	for k, v := range got {
		if v != 0 {
			t.Fatalf("%v: %d", k, v)
		}
	}
	h := 2
	got = PieceKeys([]*PageInfo{p}, &h)
	if got[sysKey{1, 0}] != 2 || got[sysKey{1, 2}] != 2 {
		t.Fatalf("hint not applied: %v", got)
	}
}
