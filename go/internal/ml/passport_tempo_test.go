package ml

import "testing"

func mkTempoResult(staffID, left, right int, dirs []Direction) *Result {
	st := &MLStaff{ID: staffID, Left: left, Right: right}
	return &Result{
		Systems:    [][]*MLStaff{{st}},
		Directions: map[int][]Direction{staffID: dirs},
	}
}

func TestTempoFindsWordAndBPM(t *testing.T) {
	r := mkTempoResult(1, 100, 1000, []Direction{
		{X: 500, XML: `<words default-y="20">Andante</words>`}, // слишком далеко от начала (>= third)
		{X: 150, XML: `<words default-y="20">Andante</words>`},
	})
	word, bpm := Tempo([]*Result{r})
	if word != "Andante" {
		t.Fatalf("Tempo: слово = %q, хотел Andante", word)
	}
	if bpm == nil || *bpm != 92 {
		t.Fatalf("Tempo: bpm = %v, хотел 92 (середина диапазона [76,108])", bpm)
	}
}

func TestTempoIgnoresNonTempoWords(t *testing.T) {
	r := mkTempoResult(1, 0, 300, []Direction{
		{X: 10, XML: `<words default-y="20">mf</words>`}, // не из категории tempo
	})
	word, bpm := Tempo([]*Result{r})
	if word != "" || bpm != nil {
		t.Fatalf("Tempo (не темп) = (%q, %v), хотел (\"\", nil)", word, bpm)
	}
}

func TestTempoNoDirections(t *testing.T) {
	r := mkTempoResult(1, 0, 300, nil)
	word, bpm := Tempo([]*Result{r})
	if word != "" || bpm != nil {
		t.Fatalf("Tempo (без direction) = (%q, %v), хотел (\"\", nil)", word, bpm)
	}
}

func TestTempoEmptyResults(t *testing.T) {
	word, bpm := Tempo(nil)
	if word != "" || bpm != nil {
		t.Fatalf("Tempo(nil) = (%q, %v), хотел (\"\", nil)", word, bpm)
	}
}
