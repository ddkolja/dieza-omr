package dieza

import "testing"

func noteAt(step string, octave, alter int) Note {
	return Note{Step: step, Octave: octave, Alter: alter}
}

func measureWithNotes(notes ...Note) *Measure {
	return &Measure{Voices: map[[2]int][]*Event{{0, 0}: {{Notes: notes}}}}
}

func TestModeMinorWhenLowestNoteIsMinorTonic(t *testing.T) {
	// fifths=0 -> C/Am (clefs_keys.json): нижняя нота первого и последнего такта — A
	// (минорная тоника), мажорная тоника C не встречается среди них -> минор.
	fifths := 0
	first := measureWithNotes(noteAt("A", 3, 0), noteAt("E", 4, 0))
	last := measureWithNotes(noteAt("A", 2, 0))
	got := Mode([]*Measure{first, last}, &fifths, nil)
	if got == nil || *got != "minor" {
		t.Fatalf("Mode = %v, хотел \"minor\"", got)
	}
}

func TestModeMajorDefaultWhenMajorTonicPresent(t *testing.T) {
	fifths := 0
	first := measureWithNotes(noteAt("C", 3, 0))
	last := measureWithNotes(noteAt("C", 2, 0))
	got := Mode([]*Measure{first, last}, &fifths, nil)
	if got == nil || *got != "major" {
		t.Fatalf("Mode = %v, хотел \"major\"", got)
	}
}

func TestModeNilWithoutFifthsOrMeasures(t *testing.T) {
	if got := Mode(nil, nil, nil); got != nil {
		t.Fatalf("Mode(nil,nil,nil) = %v, хотел nil", got)
	}
	f := 0
	if got := Mode(nil, &f, nil); got != nil {
		t.Fatalf("Mode(без тактов) = %v, хотел nil", got)
	}
}

func TestDocTypePianoOnly(t *testing.T) {
	kind, _ := DocType(1, true, 0, nil)
	if kind != "piano" {
		t.Fatalf("DocType(фортепиано соло) = %q, хотел piano", kind)
	}
}

func TestDocTypeSongOneVoicePlusPiano(t *testing.T) {
	kind, _ := DocType(2, true, 1, nil)
	if kind != "song" {
		t.Fatalf("DocType(1 голос+ф-но) = %q, хотел song", kind)
	}
}

func TestDocTypeVocalScoreSeveralVoicesPlusPiano(t *testing.T) {
	kind, _ := DocType(3, true, 2, nil)
	if kind != "vocal_score" {
		t.Fatalf("DocType(2 голоса+ф-но) = %q, хотел vocal_score", kind)
	}
}

func TestDocTypeOrchestral(t *testing.T) {
	labels := map[int]PartLabel{0: {Instrument: "violin", Text: "Violino I"}}
	kind, _ := DocType(8, false, 8, labels)
	if kind != "orchestral" {
		t.Fatalf("DocType(скрипка, 8 станов) = %q, хотел orchestral", kind)
	}
}

func TestDocTypeOrchestralNeedsSixStaves(t *testing.T) {
	labels := map[int]PartLabel{0: {Instrument: "violin", Text: "Violino I"}}
	kind, _ := DocType(3, false, 3, labels)
	if kind == "orchestral" {
		t.Fatalf("DocType(скрипка, 3 стана) = %q, не хотел orchestral (< 6 станов)", kind)
	}
}

func TestDocTypeSingleLinePart(t *testing.T) {
	kind, _ := DocType(1, false, 1, nil)
	if kind != "part" {
		t.Fatalf("DocType(1 стан, без ф-но) = %q, хотел part", kind)
	}
}

func TestDocTypeChoirClosed(t *testing.T) {
	kind, _ := DocType(2, false, 2, nil)
	if kind != "choir_closed" {
		t.Fatalf("DocType(2 стана, без ф-но) = %q, хотел choir_closed", kind)
	}
}

func TestDocTypeChoirOpen(t *testing.T) {
	kind, _ := DocType(4, false, 4, nil)
	if kind != "choir_open" {
		t.Fatalf("DocType(4 стана, без ф-но) = %q, хотел choir_open", kind)
	}
}
