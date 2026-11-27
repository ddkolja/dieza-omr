package evaluate

import (
	"encoding/xml"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

type measureElement struct {
	XMLName   xml.Name
	Divisions *string   `xml:"divisions"`
	Duration  string    `xml:"duration"`
	Voice     string    `xml:"voice"`
	Staff     string    `xml:"staff"`
	Rest      *struct{} `xml:"rest"`
	Chord     *struct{} `xml:"chord"`
	Grace     *struct{} `xml:"grace"`
	Unpitched *struct{} `xml:"unpitched"`
	Pitch     *struct {
		Step   string  `xml:"step"`
		Octave *int    `xml:"octave"`
		Alter  *string `xml:"alter"`
	} `xml:"pitch"`
}

var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)

func readDecimal(s string) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if decimal.MatchString(s) {
		if v, ok := new(big.Rat).SetString(s); ok {
			return v, nil
		}
	}
	return nil, fmt.Errorf("invalid decimal %q", s)
}

func readPositive(label, raw string) (*big.Rat, error) {
	v, err := readDecimal(raw)
	if err != nil || v.Sign() <= 0 {
		return nil, fmt.Errorf("invalid %s %q: expected a positive decimal", label, raw)
	}
	return v, nil
}

// Keep the MusicXML cursor in exact quarter-note units, including across voices.
func parseMeasure(elements []measureElement, divisions *big.Rat) ([]event, error) {
	var notes []event
	var cursor, chordOnset big.Rat
	var chordAnchor bool
	for _, el := range elements {
		switch el.XMLName.Local {
		case "attributes":
			if el.Divisions != nil {
				v, err := readPositive("divisions", *el.Divisions)
				if err != nil {
					return nil, err
				}
				divisions.Set(v)
			}
		case "backup", "forward", "note":
			if el.Grace != nil || el.Unpitched != nil {
				return nil, fmt.Errorf("grace and unpitched notes are not supported")
			}
			duration, err := readPositive("duration", el.Duration)
			if err != nil {
				return nil, err
			}
			duration.Quo(duration, divisions)
			switch el.XMLName.Local {
			case "backup":
				cursor.Sub(&cursor, duration)
				if cursor.Sign() < 0 {
					return nil, fmt.Errorf("backup goes before the start of the measure")
				}
				chordAnchor = false
			case "forward":
				cursor.Add(&cursor, duration)
				chordAnchor = false
			case "note":
				if (el.Rest == nil) == (el.Pitch == nil) {
					return nil, fmt.Errorf("note must have either pitch or rest")
				}
				if el.Chord == nil {
					chordOnset.Set(&cursor)
					cursor.Add(&cursor, duration)
					chordAnchor = el.Pitch != nil
				} else if !chordAnchor || el.Rest != nil {
					return nil, fmt.Errorf("chord note has no pitched anchor")
				}
				if el.Rest != nil {
					continue
				}
				p := el.Pitch
				step := strings.TrimSpace(p.Step)
				if len(step) != 1 || step[0] < 'A' || step[0] > 'G' || p.Octave == nil || *p.Octave < 0 || *p.Octave > 9 {
					return nil, fmt.Errorf("invalid pitch: expected step A–G and octave 0–9")
				}
				alter := "0"
				if p.Alter != nil {
					v, err := readDecimal(*p.Alter)
					if err != nil {
						return nil, fmt.Errorf("pitch alter: %w", err)
					}
					alter = v.RatString()
				}
				voice, staff := strings.TrimSpace(el.Voice), strings.TrimSpace(el.Staff)
				if voice == "" {
					voice = "1"
				}
				if staff == "" {
					staff = "1"
				}
				notes = append(notes, event{step, alter, chordOnset.RatString(), duration.RatString(), voice, staff, *p.Octave})
			}
		}
	}
	return notes, nil
}
