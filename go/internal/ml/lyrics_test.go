package ml

import "testing"

// chordAt — минимальный аккорд для тестов Columns (достаточно X и, опционально, StemX).
func chordAt(x float64, stemX *float64) *Chord {
	return &Chord{X: x, StemX: stemX}
}

func TestColumnsProximity(t *testing.T) {
	chords := []*Chord{chordAt(0, nil), chordAt(5, nil), chordAt(10, nil), chordAt(50, nil)}
	cols := Columns(chords)
	if len(cols) != 2 {
		t.Fatalf("Columns: got %d колонок, хотел 2 (0/5/10 близко, 50 далеко)", len(cols))
	}
	if len(cols[0]) != 3 {
		t.Fatalf("Columns[0]: got %d аккордов, хотел 3", len(cols[0]))
	}
	if len(cols[1]) != 1 || cols[1][0].X != 50 {
		t.Fatalf("Columns[1] = %v, хотел [{X:50}]", cols[1])
	}
}

func TestColumnsStemJoin(t *testing.T) {
	sx1, sx2 := 100.0, 100.2 // |100-100.2| = 0.2 < 0.3*IL(=6) -> один штиль, одна колонка
	chords := []*Chord{chordAt(0, &sx1), chordAt(25, &sx2)}
	cols := Columns(chords)
	if len(cols) != 1 || len(cols[0]) != 2 {
		t.Fatalf("Columns (общий штиль, x далеко): got %v, хотел одну колонку из двух аккордов", cols)
	}
}

func TestColumnsStemMismatchSplits(t *testing.T) {
	sx1, sx2 := 100.0, 500.0
	chords := []*Chord{chordAt(0, &sx1), chordAt(25, &sx2)}
	cols := Columns(chords)
	if len(cols) != 2 {
		t.Fatalf("Columns (далёкий x, разный штиль): got %d колонок, хотел 2", len(cols))
	}
}

func TestSyllabifyRussian(t *testing.T) {
	// осанна: о-сан-на (группы гласных о|а|а, кластер 'нн' режется перед последней согласной)
	got := Syllabify("осанна")
	want := []string{"о", "сан", "на"}
	if !equalStrs(got, want) {
		t.Fatalf("Syllabify(осанна) = %v, хотел %v", got, want)
	}
}

func TestSyllabifyLatinDiphthong(t *testing.T) {
	// alleluia: al-le-lui-a — 'ui' читается как один дифтонг (не режется между u и i)
	got := Syllabify("alleluia")
	want := []string{"al", "le", "lui", "a"}
	if !equalStrs(got, want) {
		t.Fatalf("Syllabify(alleluia) = %v, хотел %v", got, want)
	}
}

func TestSyllabifySingleVowelGroup(t *testing.T) {
	got := Syllabify("mi")
	want := []string{"mi"}
	if !equalStrs(got, want) {
		t.Fatalf("Syllabify(mi) = %v, хотел %v (меньше двух гласных групп — слово не режется)", got, want)
	}
}

func equalStrs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSplitWide(t *testing.T) {
	IL := 20.0
	col1 := []*Chord{chordAt(10, nil)}
	col2 := []*Chord{chordAt(30, nil)}
	cols := [][]*Chord{col1, col2}
	s := Syllable{Text: "sancta,", X0: 0, X1: 40}
	out := SplitWide([]Syllable{s}, cols)
	if len(out) != 2 {
		t.Fatalf("SplitWide: got %d слогов, хотел 2 (sanc|ta,): %v", len(out), out)
	}
	if out[0].Text != "sanc" || out[0].X0 != 0 || out[0].X1 != 20 || out[0].DashAfter != true {
		t.Fatalf("SplitWide[0] = %+v, хотел {sanc, 0, 20, dashAfter=true}", out[0])
	}
	// суффикс (запятая), отрезанный TrimRight при syllabify, переносится на последний кусок
	if out[1].Text != "ta," || out[1].X0 != 20 || out[1].X1 != 40 || out[1].DashBefore != true {
		t.Fatalf("SplitWide[1] = %+v, хотел {ta,, 20, 40, dashBefore=true}", out[1])
	}
	_ = IL
}

func TestSplitWideUntouchedWhenSyllableCountMismatches(t *testing.T) {
	cols := [][]*Chord{{chordAt(10, nil)}, {chordAt(30, nil)}, {chordAt(50, nil)}}
	s := Syllable{Text: "sancta", X0: 0, X1: 60} // 2 слога, но 3 колонки внутри рамки — не делится
	out := SplitWide([]Syllable{s}, cols)
	if len(out) != 1 || out[0].Text != "sancta" {
		t.Fatalf("SplitWide (несовпадение числа) = %v, хотел слово нетронутым", out)
	}
}

func TestAlignSyllablesOneToOne(t *testing.T) {
	sylls := []Syllable{
		{Text: "ал", X0: 0, X1: 10},
		{Text: "ле", X0: 20, X1: 30},
		{Text: "лу", X0: 40, X1: 50},
	}
	cols := [][]*Chord{
		{chordAt(5, nil)},
		{chordAt(25, nil)},
		{chordAt(45, nil)},
		{chordAt(1000, nil)}, // далёкая лишняя колонка — должна остаться без слога (skipcol)
	}
	out := AlignSyllables(sylls, cols)
	if len(out) != 3 {
		t.Fatalf("AlignSyllables: got %d пар, хотел 3: %v", len(out), out)
	}
	for i, want := range []struct {
		text string
		x    float64
	}{{"ал", 5}, {"ле", 25}, {"лу", 45}} {
		if len(out[i].Syllables) != 1 || out[i].Syllables[0].Text != want.text || out[i].Col[0].X != want.x {
			t.Fatalf("AlignSyllables[%d] = %+v, хотел слог %q -> колонка X=%v", i, out[i], want.text, want.x)
		}
	}
}

func TestAlignSyllablesGroupsTwoSyllablesOnOneColumn(t *testing.T) {
	// "ал"+"ле" не разделены дефисом и близко друг к другу по x — одна колонка далеко
	// от любой из них в одиночку, но её x совпадает с их общим центром: ДП должен
	// предпочесть взять обе за раз (штраф 0.6), а не бросить одну из них.
	sylls := []Syllable{
		{Text: "ал", X0: 0, X1: 10, DashAfter: false},
		{Text: "ле", X0: 14, X1: 24, DashAfter: false},
	}
	cols := [][]*Chord{{chordAt(12, nil)}}
	out := AlignSyllables(sylls, cols)
	if len(out) != 1 || len(out[0].Syllables) != 2 {
		t.Fatalf("AlignSyllables (группа из 2): got %+v, хотел одну пару с двумя слогами", out)
	}
}
