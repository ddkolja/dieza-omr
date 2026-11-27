package api

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

type notePitch struct {
	Step   string `json:"step" xml:"step"`
	Alter  int    `json:"alter" xml:"alter"`
	Octave int    `json:"octave" xml:"octave"`
}

func (p notePitch) valid() bool {
	return len(p.Step) == 1 && strings.Contains("ABCDEFG", p.Step) && p.Alter >= -2 && p.Alter <= 2 && p.Octave >= 0 && p.Octave <= 9
}

type xmlSpan struct{ start, end int64 }

type pitchNote struct {
	id, staff             string
	pitch                 *notePitch
	alter                 float64
	pitchSpan, accidental xmlSpan
	accidentalAt          int64
	contextAlter          float64
	keyAlter              float64
	duration, onset       float64
	chord, grace          bool
}

// editNotePitch locates elements with a strict streaming decoder and splices
// the two changed elements only. In particular the declaration, DOCTYPE and
// unrelated notes are not reserialized. No DTD or external entity is loaded.
func editNotePitch(source []byte, id string, pitch notePitch) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(source))
	var path []xml.Name
	var notes []pitchNote
	seenRoot, seenDTD := false, false
	fifths := map[string]int{}
	var measureStart int
	var position, lastOnset float64
	for {
		start := d.InputOffset()
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name)
			if len(path) == 1 {
				if seenRoot || !inScorePath(path, "score-partwise") {
					return nil, fmt.Errorf("expected one score-partwise document")
				}
				seenRoot = true
			}
			switch {
			case inScorePath(path, "score-partwise", "part"):
				clear(fifths)
			case inScorePath(path, "score-partwise", "part", "measure"):
				measureStart, position, lastOnset = len(notes), 0, 0
			case inScorePath(path, "score-partwise", "part", "measure", "backup"),
				inScorePath(path, "score-partwise", "part", "measure", "forward"):
				var move struct {
					Duration float64 `xml:"duration"`
				}
				if err := d.DecodeElement(&move, &t); err != nil {
					return nil, err
				}
				if t.Name.Local == "backup" {
					position -= move.Duration
				} else {
					position += move.Duration
				}
				path = path[:len(path)-1]
			case inScorePath(path, "score-partwise", "part", "measure", "attributes", "key"):
				var key struct {
					Fifths *int `xml:"fifths"`
				}
				if err := d.DecodeElement(&key, &t); err != nil {
					return nil, err
				}
				staff := attribute(t, "number")
				if staff == "" {
					clear(fifths)
				}
				if key.Fifths != nil {
					fifths[staff] = *key.Fifths
				} else {
					fifths[staff] = 0
				}
				path = path[:len(path)-1]
			case inScorePath(path, "score-partwise", "part", "measure", "note"):
				n, err := readPitchNote(d, t)
				if err != nil {
					return nil, err
				}
				if !n.chord {
					lastOnset = position
					if !n.grace {
						position += n.duration
					}
				}
				n.onset = lastOnset
				f, ok := fifths[n.staff]
				if !ok {
					f = fifths[""]
				}
				n.keyAlter = keyAccidental(f, pitch.Step)
				notes = append(notes, n)
				path = path[:len(path)-1]
			}
		case xml.EndElement:
			if inScorePath(path, "score-partwise", "part", "measure") {
				setAccidentalContext(notes[measureStart:], pitch)
			}
			path = path[:len(path)-1]
		case xml.CharData:
			if len(path) == 0 && len(bytes.TrimSpace(t)) != 0 && !(start == 0 && bytes.Equal(t, []byte("\ufeff"))) {
				return nil, fmt.Errorf("text outside score")
			}
		case xml.Directive:
			if seenRoot || seenDTD || !bytes.HasPrefix(t, []byte("DOCTYPE score-partwise")) {
				return nil, fmt.Errorf("unexpected XML directive")
			}
			seenDTD = true
		}
	}
	if !seenRoot {
		return nil, fmt.Errorf("missing score-partwise root")
	}

	// Match score.js: explicit note IDs are reserved, then ID-less notes
	// (including rests) receive dz + a base-36 sequence in document order.
	used := make(map[string]bool)
	for _, n := range notes {
		if n.id == "" {
			continue
		}
		if used[n.id] {
			return nil, fmt.Errorf("duplicate note ID %q", n.id)
		}
		used[n.id] = true
	}
	seq := int64(0)
	for _, n := range notes {
		if n.id == "" {
			for {
				seq++
				n.id = "dz" + strconv.FormatInt(seq, 36)
				if !used[n.id] {
					break
				}
			}
		}
		if n.id != id {
			continue
		}
		if n.pitch == nil {
			return nil, fmt.Errorf("note %q has no editable pitch", id)
		}
		if (n.accidental.end != 0 && n.accidental.start < n.pitchSpan.end) || n.accidentalAt < n.pitchSpan.end {
			return nil, fmt.Errorf("invalid note element order")
		}
		if n.pitch.Step == pitch.Step && n.alter == float64(pitch.Alter) && n.pitch.Octave == pitch.Octave {
			return nil, fmt.Errorf("pitch is unchanged")
		}
		return splicePitch(source, n, pitch), nil
	}
	return nil, fmt.Errorf("note %q not found", id)
}

// XML orders notes by voice when it uses backup/forward. Accidentals carry
// within the staff in musical order, not the order in which voices are stored.
func setAccidentalContext(notes []pitchNote, p notePitch) {
	order := make([]int, 0, len(notes))
	for i := range notes {
		if notes[i].pitch != nil {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return notes[order[i]].onset < notes[order[j]].onset })
	state := map[string]float64{}
	for _, i := range order {
		n := &notes[i]
		n.contextAlter = n.keyAlter
		if a, ok := state[n.staff]; ok {
			n.contextAlter = a
		}
		if n.pitch.Step == p.Step && n.pitch.Octave == p.Octave {
			state[n.staff] = n.alter
		}
	}
}

func attribute(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name == (xml.Name{Local: name}) {
			return a.Value
		}
	}
	return ""
}

func keyAccidental(fifths int, step string) float64 {
	if i := strings.Index("FCGDAEB", step); fifths > 0 && i >= 0 && i < fifths {
		return 1
	}
	if i := strings.Index("BEADGCF", step); fifths < 0 && i >= 0 && -i > fifths {
		return -1
	}
	return 0
}

func readPitchNote(d *xml.Decoder, t xml.StartElement) (pitchNote, error) {
	n := pitchNote{id: attribute(t, "id"), staff: "1", accidentalAt: -1}
	for {
		start := d.InputOffset()
		tok, err := d.Token()
		if err != nil {
			return n, err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			name := el.Name.Local
			if el.Name.Space != "" {
				name = ""
			}
			switch name {
			case "duration":
				if err := d.DecodeElement(&n.duration, &el); err != nil {
					return n, err
				}
			case "grace", "chord":
				if name == "chord" {
					n.chord = true
				} else {
					n.grace = true
				}
				if err := d.Skip(); err != nil {
					return n, err
				}
			case "pitch":
				var p struct {
					Step   string  `xml:"step"`
					Alter  float64 `xml:"alter"`
					Octave *int    `xml:"octave"`
				}
				if n.pitch != nil {
					return n, fmt.Errorf("multiple pitches in note")
				}
				if err := d.DecodeElement(&p, &el); err != nil {
					return n, err
				}
				if p.Octave == nil || len(p.Step) != 1 || !strings.Contains("ABCDEFG", p.Step) || *p.Octave < 0 || *p.Octave > 9 {
					return n, fmt.Errorf("invalid source pitch")
				}
				n.pitch = &notePitch{Step: p.Step, Octave: *p.Octave}
				n.alter = p.Alter
				n.pitchSpan = xmlSpan{start, d.InputOffset()}
			case "accidental":
				if n.accidental.end != 0 {
					return n, fmt.Errorf("multiple accidentals in note")
				}
				if err := d.Skip(); err != nil {
					return n, err
				}
				n.accidental = xmlSpan{start, d.InputOffset()}
			case "staff":
				if err := d.DecodeElement(&n.staff, &el); err != nil {
					return n, err
				}
				n.staff = strings.TrimSpace(n.staff)
				fallthrough
			case "time-modification", "stem", "notehead", "notehead-text", "beam", "notations", "lyric", "play", "listen":
				if n.accidentalAt < 0 {
					n.accidentalAt = start
				}
				if name != "staff" {
					if err := d.Skip(); err != nil {
						return n, err
					}
				}
			default:
				if err := d.Skip(); err != nil {
					return n, err
				}
			}
		case xml.EndElement:
			if n.accidentalAt < 0 {
				n.accidentalAt = start
			}
			return n, nil
		}
	}
}

func splicePitch(source []byte, n pitchNote, p notePitch) []byte {
	var out bytes.Buffer
	out.Write(source[:n.pitchSpan.start])
	fmt.Fprintf(&out, "<pitch><step>%s</step>", p.Step)
	if p.Alter != 0 {
		fmt.Fprintf(&out, "<alter>%d</alter>", p.Alter)
	}
	fmt.Fprintf(&out, "<octave>%d</octave></pitch>", p.Octave)
	acc := n.accidental
	if acc.end == 0 {
		acc = xmlSpan{n.accidentalAt, n.accidentalAt}
	}
	out.Write(source[n.pitchSpan.end:acc.start])
	if float64(p.Alter) != n.contextAlter {
		fmt.Fprintf(&out, "<accidental>%s</accidental>", [...]string{"flat-flat", "flat", "natural", "sharp", "double-sharp"}[p.Alter+2])
	}
	out.Write(source[acc.end:])
	return out.Bytes()
}
