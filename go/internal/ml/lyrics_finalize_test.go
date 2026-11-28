package ml

import (
	"testing"
)

func TestSylLat(t *testing.T) {
	cases := map[string][]string{
		"sanctus": {"sanc", "tus"},
		"gloria":  {"glo", "ri", "a"},
		"laudate": {"lau", "da", "te"},
	}
	for word, want := range cases {
		got := SylLat(word)
		if len(got) != len(want) {
			t.Errorf("SylLat(%q) = %v, хотел %v", word, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("SylLat(%q) = %v, хотел %v", word, got, want)
				break
			}
		}
	}
}

// realign: классический случай из комментария lyrics._realign — потерянная буква не должна
// сдвигать границу между слогами неверно (ith-out должно чиниться в with-out, не it-hout).
func TestRealignKeepsSyllableSplit(t *testing.T) {
	o0 := NewObj("lyric-item", 0, 0, 0, 0)
	o0.LyricText = "ith"
	o1 := NewObj("lyric-item", 0, 0, 0, 0)
	o1.LyricText = "out"
	realign([]*Obj{o0, o1}, "without")
	if o0.LyricText != "with" || o1.LyricText != "out" {
		t.Fatalf("realign: получили %q+%q, хотел with+out", o0.LyricText, o1.LyricText)
	}
}

// Без каталога словарей (OMR_LEX_DIR не задан, как на этой машине) FinalizeSyllabic не должен
// падать, а печатный дефис должен всё равно склеить слоги в один span с syllabic BEGIN/END
// (dieza_ml/lyrics.py: forced-переход запрещает разрез независимо от словаря).
func TestFinalizeSyllabicForcedHyphenWithoutDictionary(t *testing.T) {
	t.Setenv("OMR_LEX_DIR", "")
	o0 := NewObj("lyric-item", 0, 0, 0, 0)
	o0.LyricText = "пес"
	o0.LyricWhere, o0.LyricVerse, o0.LyricKeyStaff = "below", 1, 0
	o0.LyricOrderSys, o0.LyricOrderX = 0, 0
	o0.LyricHyphAfter = true
	o1 := NewObj("lyric-item", 0, 0, 0, 0)
	o1.LyricText = "ня"
	o1.LyricWhere, o1.LyricVerse, o1.LyricKeyStaff = "below", 1, 0
	o1.LyricOrderSys, o1.LyricOrderX = 0, 10
	o1.LyricHyphBefore = true

	res := &Result{Lyrics: []*Obj{o0, o1}, Chords: map[int][]*Chord{}}
	FinalizeSyllabic([]*Result{res})

	if o0.LyricSyllabic != "BEGIN" {
		t.Errorf("o0.LyricSyllabic = %q, хотел BEGIN", o0.LyricSyllabic)
	}
	if o1.LyricSyllabic != "END" {
		t.Errorf("o1.LyricSyllabic = %q, хотел END", o1.LyricSyllabic)
	}
}

func TestDiffOpcodesSimpleInsertion(t *testing.T) {
	ops := diffOpcodes([]rune("ithout"), []rune("without"))
	if diffMapIndex(ops, 6, 7, 3) != 4 {
		t.Fatalf("diffMapIndex(3) = %d, хотел 4", diffMapIndex(ops, 6, 7, 3))
	}
}

func TestLyricCaseCyrillicByHeight(t *testing.T) {
	il := IL
	cases := []struct {
		in    string
		raise float64
		want  string
	}{
		{"СНИТ", 0, "снит"},      // OCR ошибся с регистром, высота как у строчных
		{"кой", 0.1 * il, "кой"}, // строчный
		{"на", 0.65 * il, "На"},  // заглавная выше строчных
		{"И", 0.65 * il, "И"},
		{"и", 0.65 * il, "И"}, // распознал строчной, но по высоте заглавная
		{"где СОЛН", 0, "где солн"},
		{"ЯСЬ", 0.1 * il, "ясь"},
		{"Бо", 0.05 * il, "Бо"}, // б: высота ничего не доказывает, верим OCR
		{"бо", 0.65 * il, "бо"},
		{"Бог", 0, "Бог"},
	}
	for _, c := range cases {
		if got := lyricCase(c.in, false, c.raise); got != c.want {
			t.Fatalf("lyricCase(%q, raise=%.1f)=%q, want %q", c.in, c.raise, got, c.want)
		}
	}
}

func TestLyricCaseLatinKeepsGeometry(t *testing.T) {
	if got := lyricCase("tHE", true, 0); got != "The" {
		t.Fatalf("латиница, высокий верх: %q", got)
	}
	if got := lyricCase("The", false, 0); got != "the" {
		t.Fatalf("латиница, низкий верх: %q", got)
	}
}
