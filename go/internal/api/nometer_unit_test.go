package api

import (
	"strings"
	"testing"
)

func scorePart(measures string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<score-partwise version="3.1"><part-list><score-part id="P1"><part-name>X</part-name></score-part></part-list>
<part id="P1">` + measures + `</part></score-partwise>`
}

// TestHideMeterLastMeasureKeepsFinalBarline — score.py nometer.strip_meters: "the last
// measure of every part keeps a final barline even when the score had none". Before this
// fix hideMeterNotation always converted an ordinary/missing right barline to
// bar-style=none, even on the very last measure of the part, leaving the piece looking
// unterminated.
func TestHideMeterLastMeasureKeepsFinalBarline(t *testing.T) {
	src := scorePart(`<measure number="1"><note><rest/><duration>4</duration></note></measure>` +
		`<measure number="2"><note><rest/><duration>4</duration></note></measure>`)
	out, err := hideMeterNotation([]byte(src))
	if err != nil {
		t.Fatalf("hideMeterNotation: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `<measure number="1"><note><rest/><duration>4</duration></note><barline location="right"><bar-style>none</bar-style></barline></measure>`) {
		t.Fatalf("первый (не последний) такт должен получить невидимую черту: %s", s)
	}
	if !strings.Contains(s, `<measure number="2"><note><rest/><duration>4</duration></note><barline location="right"><bar-style>light-heavy</bar-style></barline></measure>`) {
		t.Fatalf("последний такт партии должен сохранить финальную черту (light-heavy), не none: %s", s)
	}
}

// TestHideMeterEndingBarlineUntouched — score.py: b.find('ending') is None обязателен для
// конверсии в "none". Барлайн с volta-окончанием (ending) должен остаться БЕЗ изменений.
func TestHideMeterEndingBarlineUntouched(t *testing.T) {
	src := scorePart(`<measure number="1"><note><rest/><duration>4</duration></note>` +
		`<barline><ending number="1" type="stop"/></barline></measure>` +
		`<measure number="2"><note><rest/><duration>4</duration></note></measure>`)
	out, err := hideMeterNotation([]byte(src))
	if err != nil {
		t.Fatalf("hideMeterNotation: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `<barline><ending number="1" type="stop"/></barline>`) {
		t.Fatalf("барлайн с ending должен остаться нетронутым (без bar-style=none): %s", s)
	}
}

// TestHideMeterLeftBarlineUntouched — score.py: только barline с location="right"
// (default) попадает под правило; левые (реприза вперёд) не трогаются вовсе.
func TestHideMeterLeftBarlineUntouched(t *testing.T) {
	src := scorePart(`<measure number="1"><barline location="left"><bar-style>heavy-light</bar-style><repeat direction="forward"/></barline>` +
		`<note><rest/><duration>4</duration></note></measure>` +
		`<measure number="2"><note><rest/><duration>4</duration></note></measure>`)
	out, err := hideMeterNotation([]byte(src))
	if err != nil {
		t.Fatalf("hideMeterNotation: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `<barline location="left"><bar-style>heavy-light</bar-style><repeat direction="forward"/></barline>`) {
		t.Fatalf("левый барлайн не должен изменяться: %s", s)
	}
}

// TestHideMeterLastMeasurePerPart — последний такт определяется для КАЖДОЙ партии
// отдельно, а не глобально по документу.
func TestHideMeterLastMeasurePerPart(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>
<score-partwise version="3.1"><part-list><score-part id="P1"><part-name>A</part-name></score-part><score-part id="P2"><part-name>B</part-name></score-part></part-list>
<part id="P1"><measure number="1"><note><rest/><duration>4</duration></note></measure></part>
<part id="P2"><measure number="1"><note><rest/><duration>4</duration></note></measure><measure number="2"><note><rest/><duration>4</duration></note></measure></part>
</score-partwise>`
	out, err := hideMeterNotation([]byte(src))
	if err != nil {
		t.Fatalf("hideMeterNotation: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, `<part id="P1"><measure number="1"><note><rest/><duration>4</duration></note><barline location="right"><bar-style>light-heavy</bar-style></barline></measure></part>`) {
		t.Fatalf("единственный такт первой партии (её последний) должен получить light-heavy: %s", s)
	}
	if !strings.Contains(s, `<barline location="right"><bar-style>none</bar-style></barline></measure><measure number="2"><note><rest/><duration>4</duration></note><barline location="right"><bar-style>light-heavy</bar-style></barline></measure></part>`) {
		t.Fatalf("во второй партии последним должен быть именно её собственный последний такт: %s", s)
	}
}
