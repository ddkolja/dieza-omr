// Package assemble собирает партитуру из результатов распознавания страниц.
package assemble

import (
	"dieza-omr/internal/engine/export"
)

// PageResult представляет результат распознавания одной страницы.
type PageResult struct {
	PageNumber int
	Measures   []export.Measure
	Notes      int
	Warnings   []string
}

// Assemble собирает партитуру из результатов по страницам.
//
// Простая версия: объединяет такты из всех страниц, перенумеровывает их.
// TODO: сложная версия - выравнивание по системам, учет повторений, etc.
func Assemble(results []PageResult, title string) *export.Score {
	score := &export.Score{
		Title: title,
		Parts: []export.Part{
			{ID: "P1", Name: "Music"},
		},
	}

	measureNumber := 1
	for _, page := range results {
		for _, measure := range page.Measures {
			// Перенумеровываем такты последовательно
			renumbered := measure
			renumbered.Number = measureNumber
			score.Measures = append(score.Measures, renumbered)
			measureNumber++
		}
	}

	return score
}

// AssembleFromDummy создаёт заглушечную партитуру для тестирования.
// TODO: удалить когда будет реальный распознаватель.
func AssembleFromDummy(numPages int, title string) *export.Score {
	score := &export.Score{
		Title: title,
		Parts: []export.Part{
			{ID: "P1", Name: "Music"},
		},
	}

	measureNumber := 1
	for page := 1; page <= numPages; page++ {
		// Создаём 4 такта на страницу с простой гаммой
		for i := 0; i < 4; i++ {
			measure := export.Measure{
				Number: measureNumber,
				Voices: map[string][]export.Note{
					"P1": {
						{
							Pitch:    export.Pitch{Step: "C", Octave: 4},
							Duration: 1,
							Type:     "quarter",
						},
						{
							Pitch:    export.Pitch{Step: "D", Octave: 4},
							Duration: 1,
							Type:     "quarter",
						},
						{
							Pitch:    export.Pitch{Step: "E", Octave: 4},
							Duration: 1,
							Type:     "quarter",
						},
						{
							Pitch:    export.Pitch{Step: "F", Octave: 4},
							Duration: 1,
							Type:     "quarter",
						},
					},
				},
			}
			score.Measures = append(score.Measures, measure)
			measureNumber++
		}
	}

	return score
}
