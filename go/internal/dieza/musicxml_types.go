package dieza

import (
	"fmt"
	"math/big"
	"strings"
)

// ------------------------------------------------------------------ types

type F = *big.Rat

const DIV = 48

var METERS = []F{RF(3, 4), RF(4, 4), RF(2, 4), RF(3, 8), RF(3, 2), RF(9, 8), RF(5, 4)}

var METER_SIG = map[string][2]int{
	// ключи — нормализованная дробь (RatString): в Python F(4,4)==F(1) как ключ
	"3/4": {3, 4}, "1": {4, 4}, "1/2": {2, 4}, "3/8": {3, 8},
	"3/2": {3, 2}, "9/8": {9, 8}, "5/4": {5, 4},
}

// ключа Fraction.String() в Go выдаёт "a/b" в сокращённой форме — та же форма.
var ALTER = map[string]int{"SHARP": 1, "FLAT": -1, "NATURAL": 0, "DOUBLE_SHARP": 2, "DOUBLE_FLAT": -2}

func RF(n int64, d ...int64) *big.Rat {
	if len(d) == 0 {
		return big.NewRat(n, 1)
	}
	return big.NewRat(n, d[0])
}

func ratKey(r F) string { return r.RatString() }

func measureSigKey(r F) [2]int {
	if s, ok := METER_SIG[r.RatString()]; ok {
		return s
	}
	return [2]int{int(r.Num().Int64()), int(r.Denom().Int64())}
}

// ------------------------------------------------------------------ data model

type Note struct {
	Step          string
	Octave        int
	Alter         int
	ExplicitAlter bool
	TieStart      bool
	TieStop       bool
	HeadID        int
}

type Verse struct {
	Verse    int
	Where    string // "below" (default) | "above"
	Text     string
	Syllabic string
}

type Event struct {
	X          float64
	Dur        F
	Notes      []Note
	Dots       int
	Base       F // может быть nil
	Lyric      string
	Syllabic   string
	LyricWhere string
	Lyrics     []Verse
	Fermata    any // false | true | "below"
	Accent     bool
	Src        []int
	Hidden     bool
	ChordKey   any // stem value ('x', round(x)) иначе
	SlurStart  []string
	SlurStop   []string
	BeamIDs    map[any]bool
	Beams      int
}

func hasFermata(e *Event) bool {
	if e.Fermata == nil {
		return false
	}
	switch v := e.Fermata.(type) {
	case bool:
		return v
	case string:
		return v != ""
	}
	return true
}

func fermataBelow(e *Event) bool {
	s, ok := e.Fermata.(string)
	return ok && s == "below"
}

type Dir struct {
	X   float64
	XML string
}

type Measure struct {
	Sheet       int
	System      int
	Left        float64
	Right       float64
	Voices      map[[2]int][]*Event
	Fifths      map[int]int
	Clefs       map[int]string
	Dirs        map[int][]Dir
	TimeSig     *[2]int
	TimeSymbol  string // "common" | "cut" | "glyph" | ""
	BarLeft     string // "forward" | ""
	BarRight    string // "backward" | "final" | ""
	EndingStart string
	EndingStop  *[2]any // номер и ("stop"|"discontinue") как any для точного вывода
	Warnings    []string
	Meter       F
	Pickup      bool
	PianoParts  *[2]int

	pickupFlag bool // Python getattr(measure, 'pickup') общий для всей партитуры; пока копия Pickup.
}

func (m *Measure) pickupState() bool { return m.Pickup || m.pickupFlag }

func (m *Measure) Length() F {
	var sums []F
	for _, evs := range m.Voices {
		hasNotes := false
		var s F = RF(0)
		for _, e := range evs {
			if len(e.Notes) > 0 {
				hasNotes = true
			}
			s = new(big.Rat).Add(s, e.Dur)
		}
		if hasNotes {
			sums = append(sums, s)
		}
	}
	if len(sums) == 0 {
		for _, evs := range m.Voices {
			var s F = RF(0)
			for _, e := range evs {
				s = new(big.Rat).Add(s, e.Dur)
			}
			sums = append(sums, s)
		}
	}
	if len(sums) == 0 {
		return RF(0)
	}
	max := sums[0]
	for _, s := range sums[1:] {
		if s.Cmp(max) > 0 {
			max = s
		}
	}
	return max
}

// measureHasPickup mirrors getattr(m, 'pickup') as used in export (piece-wide flag on each measure).
func measureHasPickup(measures []*Measure, no int) bool {
	if no >= 0 && no < len(measures) {
		return measures[no].pickupState()
	}
	return false
}

// ------------------------------------------------------------------ durations

var durationTypes = []struct {
	V    F
	T    string
	Dots int
}{
	{RF(1), "whole", 0},
	{RF(3, 2), "whole", 1},
	{RF(1, 2), "half", 0},
	{RF(3, 4), "half", 1},
	{RF(7, 8), "half", 2},
	{RF(1, 4), "quarter", 0},
	{RF(3, 8), "quarter", 1},
	{RF(7, 16), "quarter", 2},
	{RF(1, 8), "eighth", 0},
	{RF(3, 16), "eighth", 1},
	{RF(1, 16), "16th", 0},
	{RF(3, 32), "16th", 1},
	{RF(1, 32), "32nd", 0},
	{RF(2), "breve", 0},
}

func noteType(d F) (string, int) {
	for _, it := range durationTypes {
		if it.V.Cmp(d) == 0 {
			return it.T, it.Dots
		}
	}
	return "", 0
}

// ------------------------------------------------------------------ header

type HeaderLine struct {
	Text   string
	Align  string
	Bold   bool
	SizeSp float64
	TopSp  float64
	Role   string
}

type HeaderPage struct {
	WSp, HSp float64
	IlMM     float64
	LeftSp   float64
	RightSp  float64
}

type Header struct {
	Title      string
	Subtitle   string
	Composer   string
	Lyricist   string
	Lines      []HeaderLine
	Page       *HeaderPage
	PartLabels map[int][2]string
	PartNames  []string
	MeterSig   *[2]int
	TimeSymbol string
	TempoBPM   int
}

func escape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func defaultsAndCredits(h *Header, title string) string {
	var out strings.Builder
	W, H := 1200.0, 1697.0
	if h.Page != nil {
		W, H = h.Page.WSp*10, h.Page.HSp*10
		fmt.Fprintf(&out, "<defaults><scaling><millimeters>%.3f</millimeters><tenths>40</tenths></scaling>", h.Page.IlMM*4)
		topSp := 0.0
		if len(h.Lines) > 0 {
			topSp = h.Lines[0].TopSp * 10
		}
		fmt.Fprintf(&out, "<page-layout><page-height>%.0f</page-height><page-width>%.0f</page-width>", H, W)
		fmt.Fprintf(&out, "<page-margins type=\"both\"><left-margin>%.0f</left-margin><right-margin>%.0f</right-margin><top-margin>%.0f</top-margin><bottom-margin>%.0f</bottom-margin></page-margins></page-layout></defaults>",
			h.Page.LeftSp*10, h.Page.RightSp*10, topSp, h.Page.LeftSp*10)
	}
	lines := h.Lines
	if len(lines) == 0 {
		lines = []HeaderLine{{Text: title, Align: "center", Bold: true, SizeSp: 3.0, TopSp: 6.0, Role: "title"}}
	}
	for _, L := range lines {
		x := 70.0
		if L.Align == "center" {
			x = W / 2
		} else if L.Align == "right" {
			x = W - 70
			if h.Page != nil {
				x = W - h.Page.RightSp*10
			}
		} else if h.Page != nil {
			x = h.Page.LeftSp * 10
		}
		y := H - L.TopSp*10
		pt := creditFontPt(L.Text, L.SizeSp, L.Bold)
		typ := ""
		if L.Role != "" {
			typ = "<credit-type>" + L.Role + "</credit-type>"
		}
		bold := ""
		if L.Bold {
			bold = ` font-weight="bold"`
		}
		fmt.Fprintf(&out, `<credit page="1">%s<credit-words default-x="%.0f" default-y="%.0f" justify="%s" valign="top" font-size="%d"%s>%s</credit-words></credit>`,
			typ, x, y, L.Align, pt, bold, escape(L.Text))
	}
	return out.String()
}

// ------------------------------------------------------------------ parts layout
