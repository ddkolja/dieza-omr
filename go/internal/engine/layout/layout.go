// Package layout сегментирует страницу на структурные элементы.
package layout

import (
	"image"
	"sort"
)

// Staff представляет нотный стан.
type Staff struct {
	Index  int       // Номер стана (0-based)
	Top    int       // Верхняя граница
	Bottom int       // Нижняя граница
	Lines  []int     // Y-координаты 5 линий
}

// System представляет систему (горизонтальную группу станов).
type System struct {
	Index  int
	Top    int
	Bottom int
	Staves []Staff
}

// Measure представляет такт.
type Measure struct {
	Index  int
	System int
	Staff  int
	Left   int
	Right  int
}

// PageLayout представляет структуру страницы.
type PageLayout struct {
	Width   int
	Height  int
	Systems []System
}

// Analyze анализирует бинарное изображение и возвращает структуру страницы.
func Analyze(binary *image.Gray) *PageLayout {
	bounds := binary.Bounds()
	width := bounds.Max.X - bounds.Min.X
	height := bounds.Max.Y - bounds.Min.Y

	// Детекция горизонтальных линий (нотные станы)
	staves := detectStaffLines(binary, width, height)

	// Группировка станов в системы (по 5 линий в стане)
	systems := groupStavesIntoSystems(staves, height)

	return &PageLayout{
		Width:   width,
		Height:  height,
		Systems: systems,
	}
}

// detectStaffLines находит горизонтальные линии нотных станов.
func detectStaffLines(img *image.Gray, width, height int) []int {
	// Подсчёт чёрных пикселей по строкам
	rowCounts := make([]int, height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if img.GrayAt(x, y).Y == 0 {
				rowCounts[y]++
			}
		}
	}

	// Порог: линия если >5% ширины чёрные пиксели
	threshold := width / 20
	var lines []int
	inLine := false
	lineStart := 0

	for y := 0; y < height; y++ {
		if rowCounts[y] > threshold {
			if !inLine {
				lineStart = y
				inLine = true
			}
		} else {
			if inLine {
				// Конец линии - добавляем центральную точку
				center := (lineStart + y) / 2
				lines = append(lines, center)
				inLine = false
			}
		}
	}

	return lines
}

// groupStavesIntoSystems группирует линии в системы по 5 линий.
func groupStavesIntoSystems(lines []int, pageHeight int) []System {
	if len(lines) == 0 {
		return nil
	}

	// Сортируем линии
	sort.Ints(lines)

	// Группируем по 5 линий с минимальным расстоянием
	const minGap = 5  // Минимальное расстояние между линиями
	const maxGap = 50 // Максимальное расстояние между линиями стана

	var systems []System
	var currentStaffLines []int
	systemIndex := 0

	for i, line := range lines {
		if len(currentStaffLines) == 0 {
			currentStaffLines = append(currentStaffLines, line)
			continue
		}

		lastLine := currentStaffLines[len(currentStaffLines)-1]
		gap := line - lastLine

		if gap >= minGap && gap <= maxGap && len(currentStaffLines) < 5 {
			// Продолжаем стан
			currentStaffLines = append(currentStaffLines, line)
		} else {
			// Завершаем стан/систему
			if len(currentStaffLines) >= 3 {
				staff := Staff{
					Index:  len(systems),
					Top:    currentStaffLines[0] - 5,
					Bottom: currentStaffLines[len(currentStaffLines)-1] + 5,
					Lines:  currentStaffLines,
				}

				system := System{
					Index:  systemIndex,
					Top:    staff.Top,
					Bottom: staff.Bottom,
					Staves: []Staff{staff},
				}
				systems = append(systems, system)
				systemIndex++
			}
			currentStaffLines = []int{line}
		}

		// Если набрали 5 линий - завершаем стан
		if len(currentStaffLines) == 5 && i < len(lines)-1 {
			nextGap := lines[i+1] - line
			if nextGap > maxGap {
				staff := Staff{
					Index:  len(systems),
					Top:    currentStaffLines[0] - 5,
					Bottom: currentStaffLines[len(currentStaffLines)-1] + 5,
					Lines:  currentStaffLines,
				}

				system := System{
					Index:  systemIndex,
					Top:    staff.Top,
					Bottom: staff.Bottom,
					Staves: []Staff{staff},
				}
				systems = append(systems, system)
				systemIndex++
				currentStaffLines = nil
			}
		}
	}

	// Добавляем последний стан если есть
	if len(currentStaffLines) >= 3 {
		staff := Staff{
			Index:  len(systems),
			Top:    currentStaffLines[0] - 5,
			Bottom: currentStaffLines[len(currentStaffLines)-1] + 5,
			Lines:  currentStaffLines,
		}

		system := System{
			Index:  systemIndex,
			Top:    staff.Top,
			Bottom: staff.Bottom,
			Staves: []Staff{staff},
		}
		systems = append(systems, system)
	}

	return systems
}
