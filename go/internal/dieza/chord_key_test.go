package dieza

import "testing"

// TestChordKeyStemIDNeverCollidesWithStemlessXKey — score.py:198: chord_key аккорда со
// штилем — int (id штиля); без штиля — ТУПЛ ('x', round(x)). В Python `5 == ('x', 5)`
// всегда False из-за разных типов. До фикса Go хранил безтиповый int round(x) для
// бесштилевых аккордов, и chordKeyEq (сравнение через fmt.Sprint) ложно считал его
// равным stem-id другого аккорда при числовом совпадении — ломая divisi-слияние голосов
// на musicxml.go:1121/run.go:263.
func TestChordKeyStemIDNeverCollidesWithStemlessXKey(t *testing.T) {
	stemKey := 5                // аккорд со штилем id=5
	xKey := [2]any{"x", 5}      // бесштилевой аккорд, round(x)==5 — то же число, другой тип
	if chordKeyEq(stemKey, xKey) {
		t.Fatalf("chordKeyEq(stem-id=5, ('x',5)) = true, хотел false (разные типы ключа в Python никогда не равны)")
	}
	if !chordKeyEq(xKey, [2]any{"x", 5}) {
		t.Fatalf("chordKeyEq(('x',5), ('x',5)) = false, хотел true (одинаковые x-ключи равны)")
	}
	if !chordKeyEq(stemKey, 5) {
		t.Fatalf("chordKeyEq(5, 5) = false, хотел true (одинаковые stem-id равны)")
	}
}

// TestEventsStemlessChordKeyIsXTuple — _events (score.py:198) всегда кладёт для
// бесштилевого аккорда именно ('x', round(x)); проверяем форму, которую строит events().
func TestEventsStemlessChordKeyIsXTuple(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	h := &Sym{ID: 1, CX: 5, CY: 20}
	c := &Chord{X: 5, Heads: []*Sym{h}, Alters: map[int]string{}}
	items := []item{{kind: "c", chord: c, heads: []*Sym{h}, X: c.X}}
	evs := events(items, staff, ctx, map[[2]any]int{}, nil, 0)
	if len(evs) != 1 {
		t.Fatalf("events() вернул %d событий, хотел 1", len(evs))
	}
	key, ok := evs[0].ChordKey.([2]any)
	if !ok || key[0] != "x" {
		t.Fatalf("ChordKey бесштилевого аккорда = %#v (%T), хотел ('x', round(x))", evs[0].ChordKey, evs[0].ChordKey)
	}
}
