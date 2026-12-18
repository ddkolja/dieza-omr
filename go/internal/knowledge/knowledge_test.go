package knowledge

import "testing"

func TestFoldStripsDiacriticsAndCase(t *testing.T) {
	if got := Fold("Più mosso"); got != "piu mosso" {
		t.Fatalf("Fold(%q) = %q", "Più mosso", got)
	}
	if got := Fold("Maßig  bewegt"); got != "massig bewegt" {
		t.Fatalf("Fold(ß) = %q", got)
	}
}

func TestMidiOf(t *testing.T) {
	cases := map[string]int{"B♭3": 58, "C#4": 61, "C4": 60, "A0": 21}
	for in, want := range cases {
		got := MidiOf(in)
		if got == nil || *got != want {
			t.Fatalf("MidiOf(%q) = %v, want %d", in, got, want)
		}
	}
	if MidiOf("nonsense") != nil {
		t.Fatalf("expected nil for garbage input")
	}
}

func TestTermEntryAndTempoBPM(t *testing.T) {
	e := TermEntry("Andante")
	if e == nil || e.Cat != "tempo" {
		t.Fatalf("TermEntry(Andante) = %+v", e)
	}
	bpm := TempoBPM(e)
	// bpm диапазон [76,108] в terms.json -> середина round(92) = 92
	if bpm == nil || *bpm != 92 {
		t.Fatalf("TempoBPM(Andante) = %v, want 92", bpm)
	}
	// написанная форма из 'v' тоже находит ту же запись (sf -> sforzando)
	e2 := TermEntry("sf")
	if e2 == nil || e2.T != "sforzando" {
		t.Fatalf("TermEntry(sf) = %+v", e2)
	}
}

func TestInstrumentOfLabel(t *testing.T) {
	it := InstrumentOfLabel("TENOR SOLO.", 0.75)
	if it == nil {
		t.Fatalf("instrument_of_label(TENOR SOLO.) = nil")
	}
	// "tenor solo" начинается с имени tenor (len>=3): правило 0.9 в instrument_of_label
	// должно сработать, если прямое SequenceMatcher-сравнение не дотягивает до 0.75.
	it2 := InstrumentOfLabel("Accomp", 0.75)
	if it2 == nil || it2.ID != "piano" {
		t.Fatalf("instrument_of_label(Accomp) = %+v, want piano", it2)
	}
	if InstrumentOfLabel("###", 0.75) != nil {
		t.Fatalf("expected nil for junk label")
	}
}

func TestKnownMeterAndBeamGroups(t *testing.T) {
	if !KnownMeter(3, 4) {
		t.Fatalf("3/4 should be known")
	}
	if !KnownMeter(13, 8) { // 13/8: не в common, но 8 входит в beat_types и 13<=32
		t.Fatalf("13/8 should be known via beat_types fallback")
	}
	if KnownMeter(5, 3) { // 3 не входит в beat_types
		t.Fatalf("5/3 must not be known")
	}
	bg := BeamGroups(6, 8)
	if len(bg) != 2 || bg[0] != 3 || bg[1] != 3 {
		t.Fatalf("BeamGroups(6/8) = %v, want [3 3]", bg)
	}
}

func TestKeyByFifthsAndRuName(t *testing.T) {
	major, minor, ok := KeyByFifths(-7)
	if !ok || major != "Cb" || minor != "Ab" {
		t.Fatalf("KeyByFifths(-7) = %q %q %v", major, minor, ok)
	}
	name := RuName("soprano", "")
	if name == nil || *name != "Сопрано" {
		t.Fatalf("RuName(soprano) = %v, want Сопрано", name)
	}
	solo := RuName("solo_voice", "Тенор соло")
	if solo == nil || *solo != "Тенор соло" {
		t.Fatalf("RuName(solo_voice, 'Тенор соло') = %v", solo)
	}
}

func TestVocalRange(t *testing.T) {
	lo, hi := VocalRange("tenor")
	if lo == nil || hi == nil {
		t.Fatalf("VocalRange(tenor) returned nil")
	}
	// tenor range B2..C5: B2=47, C5=72
	if *lo != 47 || *hi != 72 {
		t.Fatalf("VocalRange(tenor) = (%d,%d), want (47,72)", *lo, *hi)
	}
}

func TestLoadMissingDoesNotPanic(t *testing.T) {
	var out map[string]any
	if load("does-not-exist", &out) {
		t.Fatal("expected load of missing data to return false without panicking")
	}
}
