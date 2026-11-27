// Package reader читает ноты из сегментированного изображения.
package reader

import (
	"image"
	"math"
)

// Note представляет распознанную ноту.
type Note struct {
	Pitch      string  // Нотное имя (C4, D4, E4, etc.)
	Duration   float64 // Длительность в долях (1.0 = целая, 0.5 = половинная, etc.)
	Position   int     // Y-позиция в пикселях
	Confidence float64 // Уверенность распознавания (0-1)
}

// MeasureNotes представляет ноты в такте.
type MeasureNotes struct {
	Notes []Note
}

// ReadNotes читает ноты из области стана.
func ReadNotes(img *image.Gray, staffTop, staffBottom int, staffLines []int) []Note {
	if len(staffLines) < 5 {
		return nil
	}

	// Вычисляем среднее расстояние между линиями
	lineSpacing := float64(staffLines[4]-staffLines[0]) / 4.0

	// Детектируем нотные головки
	notes := detectNoteHeads(img, staffTop, staffBottom, staffLines, lineSpacing)

	return notes
}

// detectNoteHeads находит и классифицирует нотные головки.
func detectNoteHeads(img *image.Gray, staffTop, staffBottom int, staffLines []int, lineSpacing float64) []Note {
	bounds := img.Bounds()
	var notes []Note

	// Сканируем область стана
	for y := staffTop; y < staffBottom; y++ {
		for x := 0; x < bounds.Max.X; x++ {
			// Ищем тёмные пиксели (нотные головки)
			if img.GrayAt(x, y).Y < 80 {
				// Проверяем что это не линия стана
				if !isOnStaffLine(y, staffLines, 2) {
					// Пытаемся распознать нотную головку
					if note, ok := recognizeNoteHead(img, x, y, staffLines, lineSpacing); ok {
						notes = append(notes, note)
						// Пропускаем область чтобы не детектировать ту же ноту дважды
						x += 5
					}
				}
			}
		}
	}

	return notes
}

// isOnStaffLine проверяет находится ли Y-координата на линии стана.
func isOnStaffLine(y int, staffLines []int, tolerance int) bool {
	for _, line := range staffLines {
		if abs(y-line) <= tolerance {
			return true
		}
	}
	return false
}

// recognizeNoteHead распознаёт нотную головку и определяет её высоту.
func recognizeNoteHead(img *image.Gray, x, y int, staffLines []int, lineSpacing float64) (Note, bool) {
	// Проверяем размер и форму нотной головки
	width, height := measureNoteHeadSize(img, x, y)

	// Нотная головка обычно 8-15 пикселей шириной
	if width < 6 || width > 20 || height < 5 || height > 15 {
		return Note{}, false
	}

	// Определяем высоту ноты по позиции относительно стана
	pitch := determinePitch(y, staffLines, lineSpacing)

	// Определяем длительность по форме (упрощённо)
	duration := determineDuration(img, x, y, width, height)

	confidence := 0.7 // Базовая уверенность

	return Note{
		Pitch:      pitch,
		Duration:   duration,
		Position:   y,
		Confidence: confidence,
	}, true
}

// measureNoteHeadSize измеряет размер нотной головки.
func measureNoteHeadSize(img *image.Gray, startX, startY int) (int, int) {
	bounds := img.Bounds()

	// Ищем границы по горизонтали
	width := 0
	for x := startX; x < bounds.Max.X && x < startX+25; x++ {
		if img.GrayAt(x, startY).Y > 128 {
			break
		}
		width++
	}

	// Ищем границы по вертикали
	height := 0
	for y := startY; y < bounds.Max.Y && y < startY+20; y++ {
		if img.GrayAt(startX, y).Y > 128 {
			break
		}
		height++
	}

	return width, height
}

// determinePitch определяет высоту ноты по Y-позиции относительно стана.
func determinePitch(y int, staffLines []int, lineSpacing float64) string {
	// Нотные имена в октаве
	noteNames := []string{"C", "D", "E", "F", "G", "A", "B"}

	// Определяем позицию относительно первой линии стана
	firstLine := staffLines[0]
	position := float64(firstLine-y) / lineSpacing

	// Вычисляем ноту
	stepsFromE4 := int(math.Round(position * 2)) // Каждая позиция = пол-шага

	var note string
	var octave int

	// Корректировка для правильных нот
	if stepsFromE4 >= 0 {
		// Выше E4
		note = noteNames[(4+stepsFromE4)%7]
		octave = 4 + stepsFromE4/7
	} else {
		// Ниже E4
		absSteps := -stepsFromE4
		note = noteNames[(4-absSteps%7+7)%7]
		octave = 4 - (absSteps+6)/7
	}

	return note + string(rune('0'+octave))
}

// determineDuration определяет длительность ноты по форме.
func determineDuration(img *image.Gray, x, y, width, height int) float64 {
	// Подсчитываем заполненность области
	bounds := img.Bounds()
	filled := 0
	total := width * height

	for dy := 0; dy < height && y+dy < bounds.Max.Y; dy++ {
		for dx := 0; dx < width && x+dx < bounds.Max.X; dx++ {
			if img.GrayAt(x+dx, y+dy).Y < 128 {
				filled++
			}
		}
	}

	fillRatio := float64(filled) / float64(total)

	// Упрощённая классификация:
	// Заполненная (>0.7) = чёрная нота (четверть)
	// Пустая (<0.4) = белая нота (половинная)
	// С штилем = четверть
	// Без штиля = целая

	if fillRatio > 0.6 {
		return 0.25 // Четвертная
	} else if fillRatio > 0.3 {
		return 0.5 // Половинная
	}
	return 1.0 // Целая
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
