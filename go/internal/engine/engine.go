// Package engine реализует полный pipeline распознавания нот.
package engine

import (
	"fmt"
	"image"
	"os"
	"sort"
	"strings"

	"dieza-omr/internal/engine/assemble"
	"dieza-omr/internal/engine/export"
	"dieza-omr/internal/engine/ingest"
	"dieza-omr/internal/engine/layout"
	"dieza-omr/internal/engine/reader"
)

// Result представляет результат распознавания одной страницы.
type Result struct {
	PageNumber int
	Notes      []reader.Note
	Measures   []export.Measure
	Warnings   []string
}

// RecognizePage распознаёт одну страницу.
func RecognizePage(img image.Image) *Result {
	// Конвертируем в grayscale
	gray := ingest.ToGrayscale(img)

	// Бинаризация
	binary := ingest.Binarize(gray, 128)

	// Анализ структуры
	pageLayout := layout.Analyze(binary)

	// Чтение нот из каждого стана
	var allNotes []reader.Note
	for _, system := range pageLayout.Systems {
		for _, staff := range system.Staves {
			if len(staff.Lines) >= 5 {
				notes := reader.ReadNotes(binary, staff.Top, staff.Bottom, staff.Lines)
				allNotes = append(allNotes, notes...)
			}
		}
	}

	// Группировка нот в такты (упрощённо)
	measures := groupNotesIntoMeasures(allNotes)

	return &Result{
		Notes:    allNotes,
		Measures: measures,
		Warnings: generateWarnings(allNotes, pageLayout),
	}
}

// groupNotesIntoMeasures группирует ноты в такты по X-координате.
func groupNotesIntoMeasures(notes []reader.Note) []export.Measure {
	if len(notes) == 0 {
		return nil
	}

	// Сортируем ноты по позиции
	sortedNotes := make([]reader.Note, len(notes))
	copy(sortedNotes, notes)
	sort.Slice(sortedNotes, func(i, j int) bool {
		return sortedNotes[i].Position < sortedNotes[j].Position
	})

	// Группируем по X-координате (упрощённо - каждые 5 нот = 1 такт)
	var measures []export.Measure
	measureIndex := 1
	notesPerMeasure := 4

	for i := 0; i < len(sortedNotes); i += notesPerMeasure {
		end := i + notesPerMeasure
		if end > len(sortedNotes) {
			end = len(sortedNotes)
		}

		var measureNotes []export.Note
		for _, n := range sortedNotes[i:end] {
			pitch := parsePitch(n.Pitch)
			measureNotes = append(measureNotes, export.Note{
				Pitch:    pitch,
				Duration: int(n.Duration * 4), // Конвертируем в четверти
				Type:     durationToType(n.Duration),
			})
		}

		measures = append(measures, export.Measure{
			Number: measureIndex,
			Voices: map[string][]export.Note{
				"P1": measureNotes,
			},
		})
		measureIndex++
	}

	return measures
}

// parsePitch парсит строку ноты (например, "C4") в Pitch.
func parsePitch(pitchStr string) export.Pitch {
	if len(pitchStr) < 2 {
		return export.Pitch{Step: "C", Octave: 4}
	}

	step := strings.ToUpper(string(pitchStr[0]))
	octave := int(pitchStr[len(pitchStr)-1] - '0')

	return export.Pitch{
		Step:   step,
		Octave: octave,
		Alter:  0,
	}
}

// durationToType конвертирует длительность в строку типа ноты.
func durationToType(duration float64) string {
	if duration >= 1.0 {
		return "whole"
	} else if duration >= 0.5 {
		return "half"
	} else if duration >= 0.25 {
		return "quarter"
	} else if duration >= 0.125 {
		return "eighth"
	}
	return "16th"
}

// generateWarnings генерирует предупреждения о качестве распознавания.
func generateWarnings(notes []reader.Note, pageLayout *layout.PageLayout) []string {
	var warnings []string

	if len(notes) == 0 {
		warnings = append(warnings, "Не найдено нот на странице")
	}

	if len(pageLayout.Systems) == 0 {
		warnings = append(warnings, "Не найдено нотных станов")
	}

	// Средняя уверенность
	if len(notes) > 0 {
		totalConf := 0.0
		for _, n := range notes {
			totalConf += n.Confidence
		}
		avgConf := totalConf / float64(len(notes))
		if avgConf < 0.5 {
			warnings = append(warnings, fmt.Sprintf("Низкая средняя уверенность: %.2f", avgConf))
		}
	}

	return warnings
}

// ProcessFile обрабатывает файл и возвращает результат.
func ProcessFile(filePath string) (*Result, error) {
	// Создаём временную директорию для страниц
	tmpDir, err := os.MkdirTemp("", "omr-pages-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Конвертируем в страницы
	pages, err := ingest.Ingest(filePath, tmpDir)
	if err != nil {
		return nil, fmt.Errorf("ingest: %w", err)
	}

	if len(pages) == 0 {
		return nil, fmt.Errorf("no pages found")
	}

	// Обрабатываем первую страницу (для многостраничных документов нужна сборка)
	result := RecognizePage(pages[0].Image)
	result.PageNumber = 1

	return result, nil
}

// ProcessToMusicXML обрабатывает файл и генерирует MusicXML.
func ProcessToMusicXML(filePath, outputPath string) error {
	result, err := ProcessFile(filePath)
	if err != nil {
		return err
	}

	// Собираем партитуру
	score := assemble.Assemble([]assemble.PageResult{
		{
			PageNumber: result.PageNumber,
			Measures:   result.Measures,
			Notes:      len(result.Notes),
			Warnings:   result.Warnings,
		},
	}, "Score")

	// Экспортируем в MusicXML
	return export.MusicXML(score, outputPath)
}
