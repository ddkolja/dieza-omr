// Package evaluate compares recognized MusicXML with a reference score.
package evaluate

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"
)

// Result counts matching pitched notes and matching part-measures.
type Result struct {
	TotalNotes, CorrectNotes       int
	TotalMeasures, CorrectMeasures int
	// Parts — те же счётчики по партиям (ключ — id партии MusicXML): по ним видно, какая партия
	// тянет общий счёт вниз.
	Parts map[string]*PartResult
}

// PartResult — счётчики одной партии.
type PartResult struct {
	TotalNotes, CorrectNotes       int
	TotalMeasures, CorrectMeasures int
}

// EvaluateFile compares actual and reference MusicXML files.
func EvaluateFile(actual, expected string) (*Result, error) {
	a, err := parseMusicXML(actual)
	if err != nil {
		return nil, fmt.Errorf("parse actual %q: %w", actual, err)
	}
	b, err := parseMusicXML(expected)
	if err != nil {
		return nil, fmt.Errorf("parse reference %q: %w", expected, err)
	}
	result := compareScores(a, b)
	if result.TotalNotes == 0 {
		return nil, fmt.Errorf("neither score has pitched notes to compare")
	}
	return result, nil
}

// barKey идентифицирует такт партии по порядковому номеру (0-based), а не по атрибуту number:
// затакт по спецификации MusicXML имеет number="0" implicit="yes", а в части эталонов
// (Sibelius) — number="1"; сравнение номеров как строк сдвигало бы все такты.
type barKey struct {
	part  string
	index int
}

type event struct {
	step, alter, onset, duration string
	voice, staff                 string
	octave                       int
}

type scoreEvents map[barKey][]event

func parseMusicXML(path string) (scoreEvents, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	doc, err := decodeScore(f)
	if err != nil {
		return nil, err
	}
	bars := make(scoreEvents)
	seenParts := make(map[string]bool)
	hasMusic := false
	for _, part := range doc.Parts {
		if strings.TrimSpace(part.ID) == "" || seenParts[part.ID] {
			return nil, fmt.Errorf("missing or duplicate part ID %q", part.ID)
		}
		seenParts[part.ID] = true
		if len(part.Measures) == 0 {
			return nil, fmt.Errorf("part %q has no measures", part.ID)
		}
		divisions := big.NewRat(1, 1)
		for index, bar := range part.Measures {
			if strings.TrimSpace(bar.Number) == "" {
				return nil, fmt.Errorf("part %q has a measure without a number", part.ID)
			}
			key := barKey{part.ID, index}
			notes, err := parseMeasure(bar.Elements, divisions)
			if err != nil {
				return nil, fmt.Errorf("part %q measure %q: %w", part.ID, bar.Number, err)
			}
			bars[key] = notes
			if !hasMusic {
				for _, element := range bar.Elements {
					if element.XMLName.Local == "note" {
						hasMusic = true
						break
					}
				}
			}
		}
	}
	if !hasMusic {
		return nil, fmt.Errorf("score has no notes or rests")
	}
	return bars, nil
}

// DecodeElement consumes one score; check the rest of the document as well.
func decodeScore(r io.Reader) (*musicXML, error) {
	input := bufio.NewReader(r)
	if prefix, _ := input.Peek(3); string(prefix) == "\ufeff" {
		_, _ = input.Discard(3) // Peek confirmed that all three bytes are buffered.
	}
	d := xml.NewDecoder(input)
	var doc *musicXML
	for {
		token, err := d.Token()
		if err == io.EOF {
			if doc == nil {
				return nil, fmt.Errorf("missing score-partwise document")
			}
			return doc, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if doc != nil {
				return nil, fmt.Errorf("unexpected second XML root %q", t.Name.Local)
			}
			doc = new(musicXML)
			if err := d.DecodeElement(doc, &t); err != nil {
				return nil, err
			}
		case xml.CharData:
			if strings.Trim(string(t), " 	\r\n") != "" {
				return nil, fmt.Errorf("unexpected text outside score-partwise")
			}
		case xml.Directive:
			if doc != nil {
				return nil, fmt.Errorf("unexpected XML directive after score-partwise")
			}
		case xml.ProcInst:
			if doc != nil && t.Target == "xml" {
				return nil, fmt.Errorf("unexpected XML declaration after score-partwise")
			}
		}
	}
}

func compareScores(actual, expected scoreEvents) *Result {
	result := &Result{Parts: map[string]*PartResult{}}
	part := func(id string) *PartResult {
		if result.Parts[id] == nil {
			result.Parts[id] = &PartResult{}
		}
		return result.Parts[id]
	}
	for key, refNotes := range expected {
		pr := part(key.part)
		pr.TotalMeasures++
		result.TotalMeasures++
		notes, exists := actual[key]
		result.TotalNotes += max(len(notes), len(refNotes))
		pr.TotalNotes += max(len(notes), len(refNotes))
		remaining := make(map[event]int)
		for _, n := range refNotes {
			remaining[n]++
		}
		matched := 0
		for _, n := range notes {
			if remaining[n] > 0 {
				remaining[n]--
				matched++
			}
		}
		result.CorrectNotes += matched
		pr.CorrectNotes += matched
		if exists && matched == len(notes) && matched == len(refNotes) {
			result.CorrectMeasures++
			pr.CorrectMeasures++
		}
	}
	for key, notes := range actual {
		if _, exists := expected[key]; !exists {
			result.TotalMeasures++
			result.TotalNotes += len(notes)
		}
	}
	return result
}

type musicXML struct {
	XMLName xml.Name `xml:"score-partwise"`
	Parts   []struct {
		ID       string `xml:"id,attr"`
		Measures []struct {
			Number   string           `xml:"number,attr"`
			Elements []measureElement `xml:",any"`
		} `xml:"measure"`
	} `xml:"part"`
}
