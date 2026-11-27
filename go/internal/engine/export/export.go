// Package export генерирует MusicXML из модели партитуры.
//
// Первый модуль для переноса на Go - самый простой, вход и выход текстовые.
// Должен давать побайтное совпадение с Python-версией.
package export

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// Score представляет модель партитуры для экспорта.
type Score struct {
	Title    string
	Parts    []Part
	Measures []Measure
}

// Part представляет партию (инструмент/голос).
type Part struct {
	ID   string
	Name string
}

// Measure представляет такт.
type Measure struct {
	Number int
	Voices map[string][]Note // voice ID -> notes
}

// Note представляет нотное событие.
type Note struct {
	Pitch    Pitch
	Duration int    // в долях (например, 4 = четверть)
	Type     string // whole, half, quarter, eighth, sixteenth
	Stem     string // up, down, none
	Lyrics   []string
	TieStart bool
	TieStop  bool
}

// Pitch представляет высоту ноты.
type Pitch struct {
	Step   string // A-G
	Octave int
	Alter  int // -2..2 (double flat..double sharp)
}

// MusicXML генерирует файл MusicXML из модели партитуры.
func MusicXML(score *Score, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return MusicXMLWriter(f, score)
}

// MusicXMLWriter записывает MusicXML в writer.
func MusicXMLWriter(w io.Writer, score *Score) error {
	// Заголовок
	fmt.Fprintln(w, `<?xml version="1.0" encoding="UTF-8"?>`)
	fmt.Fprintln(w, `<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">`)
	fmt.Fprintln(w, `<score-partwise version="3.1">`)

	// Работа
	fmt.Fprintln(w, `  <work>`)
	fmt.Fprintf(w, "    <work-title>%s</work-title>\n", escapeXML(score.Title))
	fmt.Fprintln(w, `  </work>`)

	// Список партий
	fmt.Fprintln(w, `  <part-list>`)
	for _, part := range score.Parts {
		fmt.Fprintf(w, "    <score-part id=\"%s\">\n", escapeXML(part.ID))
		fmt.Fprintf(w, "      <part-name>%s</part-name>\n", escapeXML(part.Name))
		fmt.Fprintln(w, `    </score-part>`)
	}
	fmt.Fprintln(w, `  </part-list>`)

	// Партитура
	for _, part := range score.Parts {
		fmt.Fprintf(w, "  <part id=\"%s\">\n", escapeXML(part.ID))

		for _, measure := range score.Measures {
			fmt.Fprintf(w, "    <measure number=\"%d\">\n", measure.Number)

			// Получаем ноты для этой партии
			voiceKey := part.ID
			if notes, ok := measure.Voices[voiceKey]; ok {
				for _, note := range notes {
					writeNote(w, note)
				}
			}

			fmt.Fprintln(w, `    </measure>`)
		}

		fmt.Fprintln(w, `  </part>`)
	}

	fmt.Fprintln(w, `</score-partwise>`)
	return nil
}

func writeNote(w io.Writer, note Note) {
	fmt.Fprintln(w, `      <note>`)

	// Tie
	if note.TieStop {
		fmt.Fprintln(w, `        <tie type="stop"/>`)
	}

	// Pitch
	fmt.Fprintln(w, `        <pitch>`)
	fmt.Fprintf(w, "          <step>%s</step>\n", note.Pitch.Step)
	if note.Pitch.Alter != 0 {
		fmt.Fprintf(w, "          <alter>%d</alter>\n", note.Pitch.Alter)
	}
	fmt.Fprintf(w, "          <octave>%d</octave>\n", note.Pitch.Octave)
	fmt.Fprintln(w, `        </pitch>`)

	// Duration
	fmt.Fprintf(w, "        <duration>%d</duration>\n", note.Duration)

	// Type
	fmt.Fprintf(w, "        <type>%s</type>\n", note.Type)

	// Stem
	if note.Stem != "" && note.Stem != "none" {
		fmt.Fprintf(w, "        <stem>%s</stem>\n", note.Stem)
	}

	// Tie
	if note.TieStart {
		fmt.Fprintln(w, `        <tie type="start"/>`)
	}

	// Lyrics
	for i, lyric := range note.Lyrics {
		fmt.Fprintf(w, "        <lyric number=\"%d\">\n", i+1)
		fmt.Fprintf(w, "          <syllabic>%s</syllabic>\n", guessSyllabic(lyric))
		fmt.Fprintf(w, "          <text>%s</text>\n", escapeXML(lyric))
		fmt.Fprintln(w, `        </lyric>`)
	}

	fmt.Fprintln(w, `      </note>`)
}

func guessSyllabic(lyric string) string {
	if strings.HasSuffix(lyric, "-") {
		return "begin"
	}
	if strings.HasPrefix(lyric, " ") {
		return "middle"
	}
	return "single"
}

func escapeXML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "'", "&apos;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	return s
}

// SortMeasures сортирует такты по номеру.
func SortMeasures(measures []Measure) {
	sort.Slice(measures, func(i, j int) bool {
		return measures[i].Number < measures[j].Number
	})
}

// Validate проверяет модель партитуры на базовые ошибки.
func Validate(score *Score) []string {
	var errors []string

	if score.Title == "" {
		errors = append(errors, "missing title")
	}

	if len(score.Parts) == 0 {
		errors = append(errors, "no parts")
	}

	if len(score.Measures) == 0 {
		errors = append(errors, "no measures")
	}

	// Проверка суммы длительностей в каждом такте
	for _, measure := range score.Measures {
		for voiceID, notes := range measure.Voices {
			totalDuration := 0
			for _, note := range notes {
				totalDuration += note.Duration
			}
			// TODO: проверить что totalDuration == meter (когда добавим meter)
			_ = voiceID
			_ = totalDuration
		}
	}

	return errors
}

// UnmarshalMeasure парсит такт из JSON (для тестов).
func UnmarshalMeasure(data []byte) (*Measure, error) {
	var m Measure
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
