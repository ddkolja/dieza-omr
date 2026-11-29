// Package dieza — точный перенос app/dieza_engine/score.py: сборка партитуры и
// экспорт MusicXML. Логика скопирована строка в строку, имена повторяют Python.
package dieza

import (
	"encoding/xml"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"sort"
	"strconv"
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

var VOICE_NAMES = []string{"Сопрано", "Альт", "Тенор", "Бас"}

type Part struct {
	ID   string
	Name string
	Clef string
	Srcs [][2]int
}

func staffClef(measures []*Measure, k, n int) string {
	for _, m := range measures {
		if c, ok := m.Clefs[k]; ok && c != "" {
			return c
		}
	}
	if float64(k) < float64(n)/2 {
		return "TREBLE"
	}
	return "BASS"
}

func sig(evs []*Event) string {
	var b strings.Builder
	for _, e := range evs {
		for _, n := range e.Notes {
			fmt.Fprintf(&b, "%s%d%d,", n.Step, n.Octave, n.Alter)
		}
		b.WriteString(";")
		b.WriteString(e.Dur.RatString())
		b.WriteString("|")
	}
	return b.String()
}

func partLayout(measures []*Measure, n int, layout string, singleStaves, twoVoiceStaves map[int]bool) []Part {
	split := func(k int) bool {
		if singleStaves[k] {
			return false
		}
		if twoVoiceStaves[k] {
			return true
		}
		for _, m := range measures {
			if sig(m.Voices[[2]int{k, 1}]) != sig(m.Voices[[2]int{k, 2}]) {
				return true
			}
		}
		return false
	}
	srcs := func(k int) [][2]int {
		if split(k) {
			return [][2]int{{k, 1}, {k, 2}}
		}
		return [][2]int{{k, 1}}
	}

	if layout == "each" {
		var out []Part
		for k := 0; k < n; k++ {
			if n == 2 {
				nm := []string{VOICE_NAMES[2*k], VOICE_NAMES[2*k+1]}
				cl := []string{"TREBLE", "TREBLE"}
				if staffClef(measures, k, n) == "BASS" {
					cl = []string{"TREBLE8", "BASS"}
				}
				if split(k) {
					for i := 0; i < 2; i++ {
						out = append(out, Part{fmt.Sprintf("P%d", len(out)+1+i), nm[i], cl[i], [][2]int{{k, i + 1}}})
					}
				} else {
					out = append(out, Part{fmt.Sprintf("P%d", len(out)+1), strings.Join(nm, ", "), staffClef(measures, k, n), [][2]int{{k, 1}}})
				}
			} else {
				base := fmt.Sprintf("Партия %d", k+1)
				if n == 4 {
					base = VOICE_NAMES[k]
				}
				clef := staffClef(measures, k, n)
				if split(k) {
					for i, r := range []string{"I", "II"} {
						out = append(out, Part{fmt.Sprintf("P%d", len(out)+1+i), base + " " + r, clef, [][2]int{{k, i + 1}}})
					}
				} else {
					out = append(out, Part{fmt.Sprintf("P%d", len(out)+1), base, clef, [][2]int{{k, 1}}})
				}
			}
			_ = srcs
		}
		return out
	}
	if layout == "two" && n == 4 {
		return []Part{
			{"P1", "Сопрано, Альт", "TREBLE", append(srcs(0), srcs(1)...)},
			{"P2", "Тенор, Бас", "BASS", append(srcs(2), srcs(3)...)},
		}
	}

	var names []string
	pno := pianoStaves(measures, n)
	if pno != nil {
		switch n - 2 {
		case 1:
			names = []string{"Голос"}
		case 2:
			names = []string{"Сопрано, Альт", "Тенор, Бас"}
		case 3:
			names = []string{"Сопрано, Альт", "Тенор", "Бас"}
		case 4:
			names = append([]string{}, VOICE_NAMES...)
		case 5:
			names = append([]string{"Соло"}, VOICE_NAMES...)
		default:
			for k := 0; k < n-2; k++ {
				names = append(names, fmt.Sprintf("Партия %d", k+1))
			}
		}
		names = append(names, "Фортепиано", "Фортепиано")
	} else {
		switch n {
		case 1:
			names = []string{"Голос"}
		case 2:
			names = []string{"Сопрано, Альт", "Тенор, Бас"}
		case 3:
			names = []string{"Сопрано, Альт", "Тенор", "Бас"}
		case 4:
			names = append([]string{}, VOICE_NAMES...)
		default:
			for k := 0; k < n; k++ {
				names = append(names, fmt.Sprintf("Партия %d", k+1))
			}
		}
	}
	out := make([]Part, 0, n)
	for k := 0; k < n; k++ {
		var ss [][2]int
		if singleStaves[k] {
			ss = [][2]int{{k, 1}}
		} else {
			ss = [][2]int{{k, 1}, {k, 2}}
		}
		out = append(out, Part{fmt.Sprintf("P%d", k+1), names[k], staffClef(measures, k, n), ss})
	}
	return out
}

var SOUND = map[string][2]string{
	"Сопрано":       {"voice.soprano", "С."},
	"Альт":          {"voice.alto", "А."},
	"Тенор":         {"voice.tenor", "Т."},
	"Бас":           {"voice.bass", "Б."},
	"Сопрано, Альт": {"voice.soprano", "С. А."},
	"Тенор, Бас":    {"voice.bass", "Т. Б."},
	"Голос":         {"voice.vocals", "Гол."},
	"Соло":          {"voice.vocals", "Соло"},
	"Фортепиано":    {"keyboard.piano", "Ф-но"},
}

func scorePart(i int, pid, name string) string {
	base := name
	if _, ok := SOUND[name]; !ok {
		base = strings.TrimSuffix(strings.Split(name, " ")[0], ",")
	}
	sound, abbr := "voice.vocals", name
	if v, ok := SOUND[name]; ok {
		sound, abbr = v[0], v[1]
	} else if v, ok := SOUND[base]; ok {
		sound, abbr = v[0], v[1]
	} else {
		short := name
		if len([]rune(short)) > 4 {
			short = string([]rune(short)[:4])
		}
		abbr = short + "."
	}
	prog := 53
	if strings.HasPrefix(sound, "keyboard") {
		prog = 1
	}
	return fmt.Sprintf(`<score-part id="%s"><part-name>%s</part-name><part-abbreviation>%s</part-abbreviation><score-instrument id="%s-I1"><instrument-name>%s</instrument-name><instrument-sound>%s</instrument-sound></score-instrument><midi-instrument id="%s-I1"><midi-channel>%d</midi-channel><midi-program>%d</midi-program><volume>80</volume></midi-instrument></score-part>`,
		pid, escape(name), escape(abbr), pid, escape(name), sound, pid, i%15+1, prog)
}

// ------------------------------------------------------------------ piano detection

var pedalWordRE = regexp.MustCompile(`(?i)^(?:([*✱⊛#x×]+)\s*)?(?:P|R)?(?:ed|cd|od|d)[.,]?$`)

func isPedal(text string) bool { return pedalWordRE.MatchString(strings.TrimSpace(text)) }

func pianoStaves(measures []*Measure, n int) *[2]int {
	if n < 3 {
		return nil
	}
	for _, m := range measures {
		if m.PianoParts != nil && m.PianoParts[1] == n-1 {
			return m.PianoParts
		}
	}
	rh, lh := n-2, n-1
	clefOf := func(k int) string {
		for _, m := range measures {
			if c, ok := m.Clefs[k]; ok && c != "" {
				return c
			}
		}
		return ""
	}
	if c := clefOf(rh); c != "TREBLE" && c != "" {
		return nil
	}
	if clefOf(lh) != "BASS" {
		return nil
	}
	type stat struct {
		events     int
		lyr, heads float64
	}
	stats := make(map[int]stat)
	for k := 0; k < n; k++ {
		var ev []*Event
		for _, m := range measures {
			for _, v := range []int{1, 2} {
				for _, e := range m.Voices[[2]int{k, v}] {
					if len(e.Notes) > 0 {
						ev = append(ev, e)
					}
				}
			}
		}
		lyrCount, heads := 0, 0
		for _, e := range ev {
			has := false
			if e.Lyric != "" && !isPedal(e.Lyric) {
				has = true
			}
			if len(e.Lyrics) > 0 {
				all := true
				for _, v := range e.Lyrics {
					if !isPedal(v.Text) {
						all = false
						break
					}
				}
				if !all {
					has = true
				}
			}
			if has {
				lyrCount++
			}
			heads += len(e.Notes)
		}
		den := float64(len(ev))
		if den == 0 {
			den = 1
		}
		stats[k] = stat{len(ev), float64(lyrCount) / den, float64(heads) / den}
	}

	sung := false
	for k := 0; k < n-2; k++ {
		if stats[k].lyr > 0.15 {
			sung = true
			break
		}
	}
	quiet := stats[rh].lyr < 0.2 && stats[lh].lyr < 0.2
	voiceHeads := 1.0
	for k := 0; k < n-2; k++ {
		if stats[k].events > 0 && stats[k].heads > voiceHeads {
			voiceHeads = stats[k].heads
		}
	}
	denseMin := voiceHeads + 0.15
	if denseMin < 1.25 {
		denseMin = 1.25
	}
	dense := stats[rh].heads >= denseMin || stats[lh].heads >= denseMin
	if sung && quiet && dense && stats[rh].events > 0 && stats[lh].events > 0 {
		return &[2]int{rh, lh}
	}
	return nil
}

// ------------------------------------------------------------------ grand staff merge

type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Content string     `xml:",chardata"`
	Nodes   []*xmlNode `xml:",any"`
}

func parsePart(body string) (*xmlNode, error) {
	var root xmlNode
	err := xml.Unmarshal([]byte("<part>"+body+"</part>"), &root)
	return &root, err
}

func (n *xmlNode) render(b *strings.Builder) {
	b.WriteString("<" + n.XMLName.Local)
	for _, a := range n.Attrs {
		fmt.Fprintf(b, ` %s="%s"`, a.Name.Local, escape(a.Value))
	}
	if len(n.Nodes) == 0 && n.Content == "" {
		b.WriteString("/>")
		return
	}
	b.WriteString(">")
	b.WriteString(escape(n.Content))
	for _, c := range n.Nodes {
		c.render(b)
	}
	b.WriteString("</" + n.XMLName.Local + ">")
}

func (n *xmlNode) find(name string) *xmlNode {
	for _, c := range n.Nodes {
		if c.XMLName.Local == name {
			return c
		}
	}
	return nil
}

func (n *xmlNode) findAll(name string) []*xmlNode {
	var out []*xmlNode
	var walk func(x *xmlNode)
	walk = func(x *xmlNode) {
		for _, c := range x.Nodes {
			if c.XMLName.Local == name {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(n)
	return out
}

func (n *xmlNode) remove(c *xmlNode) {
	for i, x := range n.Nodes {
		if x == c {
			n.Nodes = append(n.Nodes[:i], n.Nodes[i+1:]...)
			return
		}
	}
}

func (n *xmlNode) putStaff(no int) {
	idx := len(n.Nodes)
	if n.XMLName.Local == "note" {
		for i, c := range n.Nodes {
			switch c.XMLName.Local {
			case "beam", "notations", "lyric", "play":
				idx = i
			}
			if idx == i {
				break
			}
		}
	} else {
		for i, c := range n.Nodes {
			if c.XMLName.Local == "sound" {
				idx = i
				break
			}
		}
	}
	st := &xmlNode{XMLName: xml.Name{Local: "staff"}, Content: fmt.Sprint(no)}
	n.Nodes = append(n.Nodes[:idx], append([]*xmlNode{st}, n.Nodes[idx:]...)...)
}

func measureLength(m *xmlNode) int {
	pos, mx := 0, 0
	for _, c := range m.Nodes {
		switch c.XMLName.Local {
		case "note":
			if c.find("chord") == nil {
				dur := 0
				if d := c.find("duration"); d != nil {
					fmt.Sscanf(d.Content, "%d", &dur)
				}
				pos += dur
				if pos > mx {
					mx = pos
				}
			}
		case "backup":
			dur := 0
			if d := c.find("duration"); d != nil {
				fmt.Sscanf(d.Content, "%d", &dur)
			}
			pos -= dur
		case "forward":
			dur := 0
			if d := c.find("duration"); d != nil {
				fmt.Sscanf(d.Content, "%d", &dur)
			}
			pos += dur
			if pos > mx {
				mx = pos
			}
		}
	}
	return mx
}

func mergeGrandStaff(aBody, bBody string) string {
	A, err1 := parsePart(aBody)
	B, err2 := parsePart(bBody)
	if err1 != nil || err2 != nil {
		return aBody + bBody
	}
	ma := A.findAll("measure")
	mb := B.findAll("measure")
	var out strings.Builder
	for i := 0; i < len(ma) && i < len(mb); i++ {
		at := ma[i].find("attributes")
		bt := mb[i].find("attributes")
		if at != nil {
			if i == 0 {
				kids := at.Nodes
				idx := len(kids)
				for j, c := range kids {
					switch c.XMLName.Local {
					case "clef", "staff-details", "transpose":
						idx = j
					}
					if idx == j {
						break
					}
				}
				stv := &xmlNode{XMLName: xml.Name{Local: "staves"}, Content: "2"}
				at.Nodes = append(kids[:idx], append([]*xmlNode{stv}, kids[idx:]...)...)
			}
			for _, c := range at.findAll("clef") {
				c.Attrs = setAttr(c.Attrs, "number", "1")
			}
		}
		if bt != nil {
			for _, c := range bt.findAll("clef") {
				c.Attrs = setAttr(c.Attrs, "number", "2")
				if at == nil {
					at = &xmlNode{XMLName: xml.Name{Local: "attributes"}}
					ma[i].Nodes = append([]*xmlNode{at}, ma[i].Nodes...)
				}
				at.Nodes = append(at.Nodes, c)
			}
		}
		for _, c := range ma[i].Nodes {
			switch c.XMLName.Local {
			case "note", "direction":
				c.putStaff(1)
			}
		}
		bk := &xmlNode{XMLName: xml.Name{Local: "backup"},
			Nodes: []*xmlNode{{XMLName: xml.Name{Local: "duration"}, Content: fmt.Sprint(measureLength(ma[i]))}}}
		var tail []*xmlNode
		for _, c := range ma[i].Nodes {
			if c.XMLName.Local == "barline" && attrVal(c.Attrs, "location", "right") == "right" {
				tail = append(tail, c)
			}
		}
		for _, c := range tail {
			ma[i].remove(c)
		}
		ma[i].Nodes = append(ma[i].Nodes, bk)
		for _, c := range mb[i].Nodes {
			switch c.XMLName.Local {
			case "note":
				if v := c.find("voice"); v != nil {
					iv := 0
					fmt.Sscanf(v.Content, "%d", &iv)
					v.Content = fmt.Sprint(iv + 4)
				}
				for _, sl := range c.findAll("slur") {
					n := 1
					fmt.Sscanf(attrVal(sl.Attrs, "number", "1"), "%d", &n)
					sl.Attrs = setAttr(sl.Attrs, "number", fmt.Sprint(n+2))
				}
				c.putStaff(2)
				ma[i].Nodes = append(ma[i].Nodes, c)
			case "direction":
				c.putStaff(2)
				ma[i].Nodes = append(ma[i].Nodes, c)
			case "backup":
				ma[i].Nodes = append(ma[i].Nodes, c)
			}
		}
		ma[i].Nodes = append(ma[i].Nodes, tail...)
		ma[i].render(&out)
	}
	return out.String()
}

func attrVal(attrs []xml.Attr, name, def string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return def
}

func setAttr(attrs []xml.Attr, name, val string) []xml.Attr {
	for i, a := range attrs {
		if a.Name.Local == name {
			attrs[i].Value = val
			return attrs
		}
	}
	return append(attrs, xml.Attr{Name: xml.Name{Local: name}, Value: val})
}

// ------------------------------------------------------------------ beam groups

func beamStates(evs []*Event) map[int][][2]string {
	out := map[int][][2]string{}
	base := func(e *Event) F {
		if e.Base != nil {
			return e.Base
		}
		return e.Dur
	}
	shares := func(a, b *Event) bool {
		if a.BeamIDs == nil || b.BeamIDs == nil {
			return false
		}
		for k := range a.BeamIDs {
			if b.BeamIDs[k] {
				return true
			}
		}
		return false
	}
	i := 0
	for i < len(evs) {
		j := i
		for j+1 < len(evs) && len(evs[j].Notes) > 0 && len(evs[j+1].Notes) > 0 &&
			base(evs[j]).Cmp(RF(1, 8)) <= 0 && base(evs[j+1]).Cmp(RF(1, 8)) <= 0 && shares(evs[j], evs[j+1]) {
			j++
		}
		if j > i {
			for k := i; k <= j; k++ {
				st := "continue"
				if k == i {
					st = "begin"
				} else if k == j {
					st = "end"
				}
				lv := [][2]string{{"1", st}}
				if base(evs[k]).Cmp(RF(1, 16)) <= 0 {
					prev16 := k > i && base(evs[k-1]).Cmp(RF(1, 16)) <= 0
					next16 := k < j && base(evs[k+1]).Cmp(RF(1, 16)) <= 0
					var st2 string
					switch {
					case prev16 && next16:
						st2 = "continue"
					case next16:
						st2 = "begin"
					case prev16:
						st2 = "end"
					case k == i:
						st2 = "forward hook"
					default:
						st2 = "backward hook"
					}
					lv = append(lv, [2]string{"2", st2})
				}
				out[k] = lv
			}
		}
		i = j + 1
	}
	return out
}

// ------------------------------------------------------------------ export

func ExportMusicXML(measures []*Measure, path, title string, choir bool, singleStaves, twoVoiceStaves map[int]bool, header *Header, layout string) error {
	if header == nil {
		header = &Header{}
	}
	if title == "" {
		title = "Score"
	}
	if header.Title != "" {
		title = header.Title
	}
	staffCount := 0
	for _, m := range measures {
		for k := range m.Voices {
			if k[0]+1 > staffCount {
				staffCount = k[0] + 1
			}
		}
	}
	if singleStaves == nil {
		singleStaves = map[int]bool{}
	}
	if twoVoiceStaves == nil {
		twoVoiceStaves = map[int]bool{}
	}
	names := partLayout(measures, staffCount, layout, singleStaves, twoVoiceStaves)
	// part labels from knowledge base — см. Go-версию knowledge при переносе K.ru_name.
	if len(header.PartLabels) > 0 && layout == "original" {
		// labels применяются после переноса dieza_ml.knowledge; оставляем имена как есть.
	}
	if len(header.PartNames) > 0 && layout == "original" {
		pno := pianoStaves(measures, staffCount)
		i := 0
		pianoDone := false
		for x := range names {
			k := names[x].Srcs[0][0]
			inPno := pno != nil && (k == pno[0] || k == pno[1])
			if inPno {
				if !pianoDone && i < len(header.PartNames) {
					i++
				}
				pianoDone = true
				continue
			}
			if i < len(header.PartNames) {
				names[x].Name = header.PartNames[i]
				i++
			}
		}
	}
	maxVerse := 1
	for _, m := range measures {
		for _, evs := range m.Voices {
			for _, e := range evs {
				for _, v := range e.Lyrics {
					if v.Where == "below" && v.Verse > maxVerse {
						maxVerse = v.Verse
					}
				}
			}
		}
	}
	piano := pianoStaves(measures, staffCount)
	inPno := func(k int) bool { return piano != nil && (k == piano[0] || k == piano[1]) }
	fullPages := map[int]bool{}
	for _, m := range measures {
		fullPages[m.Sheet] = true
	}
	for _, m := range measures {
		seen := map[int]bool{}
		for k := range m.Voices {
			seen[k[0]] = true
		}
		if len(seen) < staffCount {
			delete(fullPages, m.Sheet)
		}
	}

	var xmlParts []struct {
		Pid, Name, Body string
	}
	for _, part := range names {
		k := part.Srcs[0][0]
		var ms strings.Builder
		var prevMeter F
		prevSet := false
		prevVal := 0
		prevShown := true
		for no, m := range measures {
			// Нумерация как в печати: затакт (если он есть) — такт 1, дальше 2, 3, … Всегда no+1.
			pickup := no == 0 && measureHasPickup(measures, 0)
			var x []string
			if pickup {
				x = append(x, `<measure number="1" implicit="yes">`)
			} else {
				x = append(x, fmt.Sprintf(`<measure number="%d">`, no+1))
			}
			if no == 0 {
				// Номера тактов проставляет движок (как Sibelius): показывать в начале каждой
				// системы. Печатные номера с листа не читаются — счёт ведётся по тактам.
				x = append(x, `<print><measure-numbering>system</measure-numbering></print>`)
			}
			if no > 0 {
				pm := measures[no-1]
				if pm.Sheet != m.Sheet && fullPages[m.Sheet] {
					x = append(x, `<print new-page="yes"/>`)
				} else if pm.System != m.System {
					x = append(x, `<print new-system="yes"/>`)
				}
			}
			var att []string
			if no == 0 {
				att = append(att, fmt.Sprintf("<divisions>%d</divisions>", DIV))
			}
			// Python: cur = m.fifths.get(k) → None, если стана нет в такте; None != любое число.
			cur, present := m.Fifths[k]
			if present {
				if !prevSet || prevVal != cur {
					att = append(att, fmt.Sprintf("<key><fifths>%d</fifths></key>", cur))
					prevSet, prevVal = true, cur
				}
			} else if prevSet {
				// None != число → перезаписать нулём; prev снова None
				att = append(att, "<key><fifths>0</fifths></key>")
				prevSet = false
			}
			mm := m
			if no == 0 && measureHasPickup(measures, 0) && len(measures) > 1 {
				mm = measures[1]
			}
			skipMeterWrite := prevMeter != nil && prevMeter.Cmp(mm.Meter) == 0
			if no == 1 && prevMeter == nil {
				skipMeterWrite = false
			}
			if !skipMeterWrite {
				b, t := 0, 0
				if mm.TimeSig != nil {
					b, t = mm.TimeSig[0], mm.TimeSig[1]
				} else {
					bs := measureSigKey(mm.Meter)
					b, t = bs[0], bs[1]
				}
				if RF(int64(b), int64(t)).Cmp(mm.Meter) != 0 {
					bs := measureSigKey(mm.Meter)
					b, t = bs[0], bs[1]
				}
				cs := header.MeterSig
				if cs != nil && RF(int64(cs[0]), int64(cs[1])).Cmp(mm.Meter) == 0 {
					if mm.TimeSig == nil || no == 0 {
						b, t = cs[0], cs[1]
					}
				}
				sym := ""
				if mm.TimeSig != nil || mm.TimeSymbol == "glyph" {
					sym = mm.TimeSymbol
				} else if no == 0 {
					sym = header.TimeSymbol
				}
				tsym := ""
				if (sym == "common" || sym == "cut" || sym == "glyph") && b == 4 && t == 4 {
					tsym = ` symbol="common"`
				} else if (sym == "common" || sym == "cut" || sym == "glyph") && b == 2 && t == 2 {
					tsym = ` symbol="cut"`
				}
				att = append(att, fmt.Sprintf("<time%s><beats>%d</beats><beat-type>%d</beat-type></time>", tsym, b, t))
				prevMeter = mm.Meter
			}
			if no == 0 {
				cl := CLEF_XML[part.Clef]
				if cl == "" {
					cl = CLEF_XML["TREBLE"]
				}
				att = append(att, cl)
			}
			if no == 0 || measures[no-1].System != m.System || measures[no-1].Sheet != m.Sheet {
				shown := false
				for _, src := range part.Srcs {
					for key := range m.Voices {
						if key[0] == src[0] {
							shown = true
						}
					}
				}
				if shown != prevShown {
					val := "no"
					if shown {
						val = "yes"
					}
					att = append(att, fmt.Sprintf(`<staff-details print-object="%s"/>`, val))
					prevShown = shown
				}
			}
			if len(att) > 0 {
				x = append(x, "<attributes>"+strings.Join(att, "")+"</attributes>")
			}
			if no == 0 && part.ID == names[0].ID && header.TempoBPM > 0 {
				x = append(x, fmt.Sprintf(`<sound tempo="%d"/>`, header.TempoBPM))
			}
			if m.BarLeft == "forward" || m.EndingStart != "" {
				s := "<barline location=\"left\">"
				if m.BarLeft == "forward" {
					s += "<bar-style>heavy-light</bar-style>"
				}
				if m.EndingStart != "" {
					s += fmt.Sprintf(`<ending number="%s" type="start">%s.</ending>`, m.EndingStart, m.EndingStart)
				}
				if m.BarLeft == "forward" {
					s += `<repeat direction="forward"/>`
				}
				s += "</barline>"
				x = append(x, s)
			}

			type vlistT struct {
				idx int
				evs []*Event
			}
			var vl []vlistT
			for i, src := range part.Srcs {
				vl = append(vl, vlistT{i, m.Voices[src]})
			}
			if len(part.Srcs) == 2 && part.Srcs[0][0] == part.Srcs[1][0] && !twoVoiceStaves[k] && len(vl) == 2 {
				e1, e2 := vl[0].evs, vl[1].evs
				same := len(e1) == len(e2)
				if same {
					for i := range e1 {
						if e1[i].Dur.Cmp(e2[i].Dur) != 0 {
							same = false
							break
						}
					}
				}
				if same {
					for i := range e1 {
						a, b := e1[i], e2[i]
						aEmpty, bEmpty := len(a.Notes) == 0, len(b.Notes) == 0
						if aEmpty != bEmpty {
							same = false
							break
						}
						if !aEmpty && !chordKeyEq(a.ChordKey, b.ChordKey) {
							same = false
							break
						}
					}
				}
				if same {
					var merged []*Event
					for i := range e1 {
						a, b := e1[i], e2[i]
						ids := map[string]bool{}
						for _, n := range a.Notes {
							ids[n.Step+fmt.Sprint(n.Octave)] = true
						}
						c := *a
						c.Notes = append([]Note{}, a.Notes...)
						for _, n := range b.Notes {
							if !ids[n.Step+fmt.Sprint(n.Octave)] {
								c.Notes = append(c.Notes, n)
							}
						}
						merged = append(merged, &c)
					}
					vl = []vlistT{{0, merged}}
				}
			}
			two := len(vl) >= 2

			v1Lyr := map[string]string{}
			v1Notes := map[string]bool{}
			type restT struct {
				onset F
				ev    *Event
			}
			var v1Rests []restT
			t1 := RF(0)
			for _, e := range vl[0].evs {
				if e.Lyric != "" {
					v1Lyr[t1.RatString()] = e.Lyric
				}
				if len(e.Notes) > 0 {
					v1Notes[t1.RatString()] = true
				} else {
					v1Rests = append(v1Rests, restT{t1, e})
				}
				t1 = new(big.Rat).Add(t1, e.Dur)
			}
			if t1.Cmp(m.Meter) < 0 {
				gap := new(big.Rat).Sub(m.Meter, t1)
				v1Rests = append(v1Rests, restT{t1, &Event{Notes: []Note{}, Dur: gap}})
			}

			for vi, vv := range vl {
				if vi > 0 {
					x = append(x, fmt.Sprintf("<backup><duration>%d</duration></backup>", mulIntRat(m.Meter, 4*DIV)))
				}
				evs := vv.evs
				onset := RF(0)
				beamOf := beamStates(evs)
				tot := RF(0)
				dirs := append([]Dir(nil), m.Dirs[k]...)
				if vi != 0 {
					dirs = nil
				}
				for eIdx, e := range evs {
					nx := m.Right
					if eIdx+1 < len(evs) {
						nx = evs[eIdx+1].X
					}
					for len(dirs) > 0 && dirs[0].X < nx-0.5*20 {
						d := dirs[0]
						dirs = dirs[1:]
						xml_ := d.XML
						if d.X > e.X+20 && nx > e.X {
							off := (d.X - e.X) / (nx - e.X)
							if off > 1.0 {
								off = 1.0
							}
							o := int(off*ratFloat(e.Dur)*4*DIV + 0.5)
							if o > 0 {
								xml_ = strings.Replace(xml_, "</direction>", fmt.Sprintf("<offset>%d</offset></direction>", o), 1)
							}
						}
						x = append(x, xml_)
					}
					eOn := onset
					onset = new(big.Rat).Add(onset, e.Dur)
					tot = new(big.Rat).Add(tot, e.Dur)
					d := mulIntRat(e.Dur, 4*DIV)
					t, dots := noteType(e.Dur)
					if len(e.Notes) == 0 {
						hide := e.Hidden
						if vi > 0 && !hide {
							for _, rr := range v1Rests {
								if rr.ev == e || rr.ev == nil {
									continue
								}
								if len(rr.ev.Notes) == 0 && rr.onset.Cmp(eOn) == 0 && rr.ev.Dur.Cmp(e.Dur) == 0 {
									hide = true
									break
								}
							}
						}
						wholeBar := len(evs) == 1 && e.Dur.Cmp(m.Meter) == 0 && !m.pickupState()
						ownFerm := false
						if hasFermata(e) && ((fermataBelow(e) == (vi == len(vl)-1)) || len(vl) == 1) {
							ownFerm = true
						}
						ferm := ""
						if !hide && ownFerm {
							ftp := "upright"
							if fermataBelow(e) {
								ftp = "inverted"
							}
							ferm = fmt.Sprintf(`<notations><fermata type="%s"/></notations>`, ftp)
						}
						s := "<note"
						if hide {
							s += ` print-object="no"`
						}
						s += "><rest"
						if wholeBar {
							s += ` measure="yes"`
						}
						s += fmt.Sprintf("/><duration>%d</duration><voice>%d</voice>", d, vi+1)
						if t != "" && !wholeBar {
							s += fmt.Sprintf("<type>%s</type>%s", t, strings.Repeat("<dot/>", dots))
						}
						s += ferm + "</note>"
						x = append(x, s)
						continue
					}
					// собрать sorted notes по убыванию высоты: -(octave*7 + stepIdx)
					idxNotes := append([]Note(nil), e.Notes...)
					sort.SliceStable(idxNotes, func(i, j int) bool {
						return noteHeight(idxNotes[i]) > noteHeight(idxNotes[j])
					})
					for ci, n := range idxNotes {
						var y []string
						y = append(y, "<note>")
						if ci > 0 {
							y = append(y, "<chord/>")
						}
						s := fmt.Sprintf("<pitch><step>%s</step>", n.Step)
						if n.Alter != 0 {
							s += fmt.Sprintf("<alter>%d</alter>", n.Alter)
						}
						s += fmt.Sprintf("<octave>%d</octave></pitch><duration>%d</duration>", n.Octave, d)
						y = append(y, s)
						if n.TieStop {
							y = append(y, `<tie type="stop"/>`)
						}
						if n.TieStart {
							y = append(y, `<tie type="start"/>`)
						}
						y = append(y, fmt.Sprintf("<voice>%d</voice>", vi+1))
						if t != "" {
							y = append(y, fmt.Sprintf("<type>%s</type>", t)+strings.Repeat("<dot/>", dots))
						}
						if n.ExplicitAlter {
							acc := map[int]string{1: "sharp", -1: "flat", 0: "natural", 2: "double-sharp", -2: "flat-flat"}[n.Alter]
							y = append(y, "<accidental>"+acc+"</accidental>")
						}
						if two {
							if float64(vi) < float64(len(vl))/2 {
								y = append(y, "<stem>up</stem>")
							} else {
								y = append(y, "<stem>down</stem>")
							}
						}
						if beams, ok := beamOf[eIdx]; ok && ci == 0 {
							for _, lv := range beams {
								y = append(y, fmt.Sprintf(`<beam number="%s">%s</beam>`, lv[0], lv[1]))
							}
						}
						var nots []string
						if n.TieStop {
							nots = append(nots, `<tied type="stop"/>`)
						}
						if n.TieStart {
							nots = append(nots, `<tied type="start"/>`)
						}
						if ci == 0 {
							for range e.SlurStop {
								nots = append(nots, fmt.Sprintf(`<slur type="stop" number="%d"/>`, vi+1))
							}
							for _, p := range e.SlurStart {
								nots = append(nots, fmt.Sprintf(`<slur type="start" number="%d" placement="%s"/>`, vi+1, p))
							}
						}
						if e.Accent && ci == 0 {
							nots = append(nots, `<articulations><accent placement="above"/></articulations>`)
						}
						if hasFermata(e) && ci == 0 && ((fermataBelow(e) == (vi == len(vl)-1)) || len(vl) == 1) {
							ftp := "upright"
							if fermataBelow(e) {
								ftp = "inverted"
							}
							nots = append(nots, fmt.Sprintf(`<fermata type="%s"/>`, ftp))
						}
						if len(nots) > 0 {
							y = append(y, "<notations>"+strings.Join(nots, "")+"</notations>")
						}
						sameStaff := vi > 0 && sameStaffCount(part.Srcs) == 1
						if ci == 0 && e.Lyric != "" && !inPno(k) && !(vi > 0 && v1Lyr[eOn.RatString()] == e.Lyric) &&
							!(sameStaff && v1Notes[eOn.RatString()]) {
							lyr := e.Lyrics
							if len(lyr) == 0 {
								where := e.LyricWhere
								if where == "" {
									where = "below"
								}
								lyr = []Verse{{1, where, e.Lyric, e.Syllabic}}
							}
							for _, v := range lyr {
								syl := map[string]string{"BEGIN": "begin", "MIDDLE": "middle", "END": "end"}[v.Syllabic]
								if syl == "" {
									syl = "single"
								}
								num := fmt.Sprint(v.Verse)
								plc := ""
								if v.Where == "above" {
									num = fmt.Sprint(maxVerse + 1)
									plc = ` placement="above"`
								}
								y = append(y, fmt.Sprintf(`<lyric number="%s"%s><syllabic>%s</syllabic><text>%s</text></lyric>`,
									num, plc, syl, escape(v.Text)))
							}
						}
						y = append(y, "</note>")
						if ci == 0 && inPno(k) && e.Lyric != "" && vi == 0 {
							if pt := pedalWordRE.FindStringSubmatch(strings.TrimSpace(e.Lyric)); pt != nil {
								kind := "start"
								if pt[1] != "" {
									kind = "change"
								}
								x = append(x, fmt.Sprintf(`<direction placement="below"><direction-type><pedal type="%s" line="no"/></direction-type></direction>`, kind))
							}
						}
						x = append(x, strings.Join(y, ""))
					}
				}
				for _, d := range dirs {
					x = append(x, d.XML)
				}
				if tot.Cmp(m.Meter) < 0 {
					gap := new(big.Rat).Sub(m.Meter, tot)
					t, dots := noteType(gap)
					hide := false
					if vi > 0 {
						for _, rr := range v1Rests {
							if rr.ev == nil || len(rr.ev.Notes) > 0 {
								continue
							}
							if rr.onset.Cmp(tot) == 0 && rr.ev.Dur.Cmp(gap) == 0 {
								hide = true
								break
							}
						}
					}
					s := "<note"
					if hide {
						s += ` print-object="no"`
					}
					s += fmt.Sprintf("><rest/><duration>%d</duration><voice>%d</voice>", mulIntRat(gap, 4*DIV), vi+1)
					if t != "" {
						s += fmt.Sprintf("<type>%s</type>", t) + strings.Repeat("<dot/>", dots)
					}
					s += "</note>"
					x = append(x, s)
				}
			}
			// right-side barline
			last := no == len(measures)-1
			heavy := m.BarRight == "backward" || (last && (m.BarRight == "" || m.BarRight == "final"))
			double := m.BarRight == "final" && !last
			if heavy || m.EndingStop != nil || double {
				s := "<barline location=\"right\">"
				if heavy {
					s += "<bar-style>light-heavy</bar-style>"
				} else if double {
					s += "<bar-style>light-light</bar-style>"
				}
				if m.EndingStop != nil {
					s += fmt.Sprintf(`<ending number="%v" type="%v"/>`, m.EndingStop[0], m.EndingStop[1])
				}
				if m.BarRight == "backward" {
					s += `<repeat direction="backward"/>`
				}
				s += "</barline>"
				x = append(x, s)
			}
			x = append(x, "</measure>")
			ms.WriteString(strings.Join(x, ""))
		}
		xmlParts = append(xmlParts, struct{ Pid, Name, Body string }{part.ID, part.Name, ms.String()})
	}
	if piano != nil && len(xmlParts) >= 2 {
		var ia, ib = -1, -1
		for i := range xmlParts {
			for _, p := range names {
				if p.ID == xmlParts[i].Pid && len(p.Srcs) > 0 {
					if p.Srcs[0][0] == piano[0] {
						ia = i
					}
					if p.Srcs[0][0] == piano[1] {
						ib = i
					}
				}
			}
		}
		if ia >= 0 && ib >= 0 {
			a, b := xmlParts[ia], xmlParts[ib]
			merged := struct{ Pid, Name, Body string }{a.Pid, "Фортепиано", mergeGrandStaff(a.Body, b.Body)}
			var out []struct{ Pid, Name, Body string }
			for i := range xmlParts {
				if i == ib {
					continue
				}
				if i == ia {
					out = append(out, merged)
				} else {
					out = append(out, xmlParts[i])
				}
			}
			xmlParts = out
		}
	}
	pl := strings.Builder{}
	for i, p := range xmlParts {
		pl.WriteString(scorePart(i, p.Pid, p.Name))
	}
	body := strings.Builder{}
	for _, p := range xmlParts {
		body.WriteString(fmt.Sprintf("<part id=\"%s\">%s</part>", p.Pid, p.Body))
	}

	// identification присутствует всегда (как в Python, даже пустой)
	id := "<identification>" + tagIf("composer", header.Composer) + tagIf("lyricist", header.Lyricist) +
		"</identification>"
	movTitle := ""
	if header.Subtitle != "" {
		movTitle = "<movement-title>" + escape(header.Subtitle) + "</movement-title>"
	}
	xml := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">` + "\n" +
		`<score-partwise version="3.1"><work><work-title>` + escape(title) + "</work-title></work>" + movTitle + id +
		defaultsAndCredits(header, title) + "<part-list>" + pl.String() + "</part-list>" + body.String() + "</score-partwise>"
	return os.WriteFile(path, []byte(xml), 0644)
}

func tagIf(t, v string) string {
	if v == "" {
		return ""
	}
	return fmt.Sprintf(`<creator type="%s">%s</creator>`, t, escape(v))
}

func noteHeight(n Note) int {
	steps := map[string]int{"C": 0, "D": 1, "E": 2, "F": 3, "G": 4, "A": 5, "B": 6}
	return n.Octave*7 + steps[n.Step]
}

func sameStaffCount(srcs [][2]int) int {
	seen := map[int]bool{}
	for _, s := range srcs {
		seen[s[0]] = true
	}
	return len(seen)
}

// mulIntRat — int(dur * v) как в score.py (`int(e.dur * DIV * 4)` и т.п.): Python берёт
// Fraction и усекает к нулю ТОЧНО, без перехода через float. Раньше здесь шли через
// big.Rat.Float64(), что для рациональных значений с числителем/знаменателем за пределами
// 53-битной мантиссы округляется до соседнего float64 и может увести int() на единицу —
// усекаем числитель/знаменатель уже приведённой дроби целочисленным делением, как Python.
func mulIntRat(r F, v int64) int {
	p := new(big.Rat).Mul(r, RF(v))
	q := new(big.Int).Quo(p.Num(), p.Denom())
	return int(q.Int64())
}

func ratFloat(r F) float64 {
	f, _ := r.Float64()
	return f
}

var CLEF_XML = map[string]string{
	"TREBLE":  "<clef><sign>G</sign><line>2</line></clef>",
	"BASS":    "<clef><sign>F</sign><line>4</line></clef>",
	"TREBLE8": "<clef><sign>G</sign><line>2</line><clef-octave-change>-1</clef-octave-change></clef>",
	"TENOR8":  "<clef><sign>G</sign><line>2</line><clef-octave-change>-1</clef-octave-change></clef>",
}

// creditFontPt — кегль строки шапки в пунктах по высоте её рамки на скане (в интерлайнах).
// Высота рамки у строк с выносными элементами (р, у, д, б, ...) примерно равна кеглю, у строк
// из заглавных и «круглых» строчных (Сосна) — только высоте заглавной (≈0.7 кегля). Один
// интерлайн печатного листа соответствует ≈4.0 пт кегля. Проверено на «Сосне»: заголовок
// получается ≈18.9 пт, авторы ≈9.6 пт (в печати Sibelius 18.9 и 9.45). Множитель
// OMR_CREDIT_FONT_SCALE (по умолчанию 1) позволяет уменьшить или увеличить шапку целиком.
func creditFontPt(text string, sizeSp float64, bold bool) int {
	em := sizeSp
	if !strings.ContainsAny(text, "рузфдбщцйpqgjydbhklft") {
		em = sizeSp / 0.7
	} else if bold {
		// жирная строка с заглавной и выносным элементом («Ныне отпущаеши», «муз. П. Чеснокова»):
		// рамка = заглавная + выносной ≈ 0.88 кегля, а не весь кегль (замер по листу: заглавная Н 64 px при
		// рамке строки 85 px на 300 dpi). Нежирные авторы «Сосны» остаются как были.
		em = sizeSp / 0.88
	}
	pt := em * 4.0 * creditFontScale()
	// score.py:420 — round() = банковское округление (round-half-to-even), не "+0.5".
	n := roundInt(pt)
	if n < 6 {
		n = 6
	}
	return n
}

func creditFontScale() float64 {
	if s := os.Getenv("OMR_CREDIT_FONT_SCALE"); s != "" {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0.2 && v < 5 {
			return v
		}
	}
	return 1
}
