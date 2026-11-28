package evaluate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "score.musicxml")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func score(parts string) string       { return `<score-partwise>` + parts + `</score-partwise>` }
func part(id, measures string) string { return `<part id="` + id + `">` + measures + `</part>` }
func bar(number, events string) string {
	return `<measure number="` + number + `">` + events + `</measure>`
}
func note(step, duration string) string {
	return `<note><pitch><step>` + step + `</step><octave>4</octave></pitch><duration>` + duration + `</duration></note>`
}

func check(t *testing.T, actual, reference string, notes, totalNotes, bars, totalBars int) {
	t.Helper()
	r, err := EvaluateFile(fixture(t, actual), fixture(t, reference))
	if err != nil {
		t.Fatal(err)
	}
	if r.CorrectNotes != notes || r.TotalNotes != totalNotes || r.CorrectMeasures != bars || r.TotalMeasures != totalBars {
		t.Fatalf("got notes %d/%d and measures %d/%d, want %d/%d and %d/%d", r.CorrectNotes, r.TotalNotes, r.CorrectMeasures, r.TotalMeasures, notes, totalNotes, bars, totalBars)
	}
}

func TestEvaluateFileTimingAndVoices(t *testing.T) {
	const div = `<attributes><divisions>2</divisions></attributes>`
	const rest = `<note><rest/><duration>2</duration></note>`
	const backup = `<backup><duration>4</duration></backup>`
	const forward = `<forward><duration>2</duration></forward>`
	secondVoice := strings.Replace(note("D", "2"), `</note>`, `<voice>2</voice></note>`, 1)
	chord := strings.Replace(note("E", "2"), `<note>`, `<note><chord/>`, 1)
	wrap := func(events string) string { return score(part("P1", bar("1", events))) }
	ref := wrap(div + rest + note("C", "2") + chord + backup + forward + secondVoice)
	t.Run("equivalent divisions", func(t *testing.T) {
		actual := strings.NewReplacer("<divisions>2", "<divisions>4", "<duration>2", "<duration>4", "<duration>4", "<duration>8").Replace(ref)
		check(t, actual, ref, 3, 3, 1, 1)
	})
	t.Run("voice change", func(t *testing.T) {
		check(t, strings.Replace(ref, "<voice>2", "<voice>3", 1), ref, 2, 3, 0, 1)
	})
	t.Run("onset change", func(t *testing.T) {
		check(t, strings.Replace(ref, forward, "", 1), ref, 2, 3, 0, 1)
	})
	t.Run("duration change", func(t *testing.T) {
		check(t, strings.Replace(ref, secondVoice, strings.Replace(secondVoice, "<duration>2", "<duration>1", 1), 1), ref, 2, 3, 0, 1)
	})
	t.Run("chord order", func(t *testing.T) {
		e := note("E", "2")
		c := strings.Replace(note("C", "2"), `<note>`, `<note><chord/>`, 1)
		check(t, wrap(div+rest+e+c+backup+forward+secondVoice), ref, 3, 3, 1, 1)
	})
}

func TestEvaluateFileRejectsInvalidScore(t *testing.T) {
	valid := score(part("P1", bar("1", note("C", "1"))))
	for name, input := range map[string]string{
		"empty file":             "",
		"broken XML":             `<score-partwise><part></score-partwise>`,
		"wrong root":             `<score-timewise/>`,
		"trailing root":          valid + `<extra/>`,
		"leading text":           `not XML` + valid,
		"empty score":            score(""),
		"empty measure":          score(part("P1", bar("1", ""))),
		"missing measure number": score(part("P1", `<measure>`+note("C", "1")+`</measure>`)),
		"duplicate part ID":      score(part("P1", bar("1", note("C", "1"))) + part("P1", bar("2", note("D", "1")))),
		"missing duration":       strings.Replace(valid, `<duration>1</duration>`, "", 1),
		"invalid octave":         strings.Replace(valid, `<octave>4</octave>`, "", 1),
		"zero divisions":         strings.Replace(valid, `<note>`, `<attributes><divisions>0</divisions></attributes><note>`, 1),
		"negative cursor":        strings.Replace(valid, `<note>`, `<backup><duration>2</duration></backup><note>`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := EvaluateFile(fixture(t, valid), fixture(t, input))
			if r != nil || err == nil || !strings.Contains(err.Error(), "parse reference") {
				t.Fatalf("expected reference error without metrics, got %v, %v", r, err)
			}
		})
	}
}

func TestEvaluateFileKeepsPartsAndMeasuresSeparate(t *testing.T) {
	ref := score(part("P1", bar("0", note("C", "1"))+bar("1a", note("D", "1"))) + part("P2", bar("0", note("E", "1"))))
	actual := score(part("P2", bar("0", note("C", "1"))) + part("P1", bar("0", note("D", "1"))+bar("1a", note("E", "1"))))
	check(t, actual, ref, 0, 3, 0, 3)
}

func TestEvaluateFilePenalizesExtraNotesAndMeasures(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))))
	duplicate := strings.Replace(note("C", "1"), `<note>`, `<note><chord/>`, 1)
	actual := score(part("P1", bar("1", note("C", "1")+duplicate)+bar("2", note("D", "1"))))
	check(t, actual, ref, 1, 3, 0, 2)
	check(t, ref, actual, 1, 3, 0, 2)
}

func TestEvaluateFileRestOnlyPrediction(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))))
	actual := score(part("P1", bar("1", `<note><rest/><duration>1</duration></note>`)))
	check(t, actual, ref, 0, 1, 0, 1)
	if result, err := EvaluateFile(fixture(t, actual), fixture(t, actual)); result != nil || err == nil {
		t.Fatalf("expected no pitched notes error, got %v, %v", result, err)
	}
}

func TestEvaluateFileAllowsUTF8BOM(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))))
	check(t, "\ufeff"+ref, ref, 1, 1, 1, 1)
}

func TestEvaluateFilePitchError(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))+bar("2", note("D", "1"))))
	actual := strings.Replace(ref, "<step>D", "<step>E", 1)
	check(t, ref, ref, 2, 2, 2, 2)
	check(t, actual, ref, 1, 2, 1, 2)
}

// Затакт: number="0" implicit="yes" в выводе движка против number="1" в эталоне —
// такты совпадают по порядку, а не по строке номера.
func TestEvaluateFilePickupNumberingIsOrdinal(t *testing.T) {
	ref := score(part("P1", bar("1", note("C", "1"))+bar("2", note("D", "4"))+bar("3", note("E", "4"))))
	actual := score(part("P1", `<measure number="0" implicit="yes">`+note("C", "1")+`</measure>`+bar("1", note("D", "4"))+bar("2", note("E", "4"))))
	check(t, actual, ref, 3, 3, 3, 3)
	// Пропущенный такт сдвигает остальные — это ошибка, а не совпадение по номерам.
	shifted := score(part("P1", bar("2", note("D", "4"))+bar("3", note("E", "4"))))
	check(t, shifted, ref, 0, 3, 0, 3)
}
