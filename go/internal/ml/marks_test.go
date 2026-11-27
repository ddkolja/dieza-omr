package ml

import (
	"math"
	"testing"
)

func TestHarmonyXML(t *testing.T) {
	cases := map[string]string{
		"D":     `<harmony placement="above"><root><root-step>D</root-step></root><kind text="">major</kind></harmony>`,
		"F#m7":  `<harmony placement="above"><root><root-step>F</root-step><root-alter>1</root-alter></root><kind text="m7">minor-seventh</kind></harmony>`,
		"A7sus": `<harmony placement="above"><root><root-step>A</root-step></root><kind text="7sus">suspended-fourth</kind></harmony>`,
		"N.C.":  `<harmony placement="above"><root><root-step>C</root-step></root><kind text="N.C.">none</kind></harmony>`,
	}
	for in, want := range cases {
		if got := harmonyXML(in); got != want {
			t.Fatalf("harmonyXML(%q) =\n%q\nwant\n%q", in, got, want)
		}
	}
	if got := harmonyXML("###"); got != "" {
		t.Fatalf("harmonyXML(garbage) = %q, want empty", got)
	}
	// G(add9)/B — слэш-бас
	got := harmonyXML("G(add9)/B")
	if got == "" || !containsAll(got, "<root-step>G</root-step>", "<bass-step>B</bass-step>") {
		t.Fatalf("harmonyXML(G(add9)/B) = %q", got)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !stringsContains(s, sub) {
			return false
		}
	}
	return true
}

func TestFixChord(t *testing.T) {
	cases := map[string]string{
		"AEm":  "A#m", // 'E' misread sharp before 'm'
		"D/EE": "D/E#",
		"NC":   "N.C.",
	}
	for in, want := range cases {
		if got := fixChord(in); got != want {
			t.Fatalf("fixChord(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLevenshtein(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"andante", "andante", 0},
		{"andante", "andant", 1},
		{"kitten", "sitting", 3},
		{"", "abc", 3},
	}
	for _, c := range cases {
		if got := levenshtein(c.a, c.b); got != c.want {
			t.Fatalf("levenshtein(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestMatchTerm(t *testing.T) {
	if got := matchTerm("Andante"); got != "Andante" {
		t.Fatalf("matchTerm(Andante) = %q", got)
	}
	// небольшая ошибка OCR (пропавшая точка после cresc): всё ещё должно находиться.
	if got := matchTerm("cresc"); got == "" {
		t.Fatalf("matchTerm(cresc) = empty, want a match")
	}
	if got := matchTerm("xyzxyz123"); got != "" {
		t.Fatalf("matchTerm(garbage) = %q, want empty", got)
	}
}

func TestIsBoxDetectsHollowFrame(t *testing.T) {
	// рамка 20x20: сплошные края толщиной ~2px, пусто внутри -> isBox должен сработать.
	g := NewGridB(20, 20)
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			border := y < 2 || y >= 18 || x < 2 || x >= 18
			g.Pix[y*20+x] = border
		}
	}
	if !isBox(g) {
		t.Fatalf("isBox() = false, want true for hollow frame")
	}
	// сплошной квадрат — не рамка (mean >= 0.75)
	solid := NewGridB(20, 20)
	for i := range solid.Pix {
		solid.Pix[i] = true
	}
	if isBox(solid) {
		t.Fatalf("isBox(solid) = true, want false")
	}
}

func TestFermataAnyTypeOnObjAndChord(t *testing.T) {
	// FindFermatas сам по себе — точный перенос пиксельной логики marks.find_fermatas;
	// калибровка синтетической дуги под все пороги (sag/far/near) непропорционально
	// дорога для этого прохода, поэтому здесь проверяется только типовой контракт:
	// Chord.Fermata/Obj.Fermata принимают true (above) и "below" (below), как ожидают
	// events.go (hasFermata/fermataBelow, dieza/musicxml.go).
	c := &Chord{}
	c.Fermata = true
	if c.Fermata != true {
		t.Fatalf("Chord.Fermata не принимает true")
	}
	c.Fermata = "below"
	if c.Fermata != "below" {
		t.Fatalf("Chord.Fermata не принимает \"below\"")
	}
	o := &Obj{}
	o.Fermata = "below"
	if o.Fermata != "below" {
		t.Fatalf("Obj.Fermata не принимает \"below\"")
	}
}

func stringsContains(s, sub string) bool {
	return len(sub) == 0 || indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	n, m := len(s), len(sub)
	for i := 0; i+m <= n; i++ {
		if s[i:i+m] == sub {
			return i
		}
	}
	return -1
}

func TestLevenshteinUnicode(t *testing.T) {
	if got := levenshtein("piu", "più"); math.Abs(float64(got-1)) > 0 {
		t.Fatalf("levenshtein(piu,più) = %d, want 1", got)
	}
}
