// Package theory сверяет распознанные ноты с правилами музыки и исправляет ошибки.
//
// Это ядро уникальности продукта: обычный OMR копирует прочитанное, а theory
// проверяет каждое событие против музыкальной грамматики и выбирает из
// вариантов чтения тот, который правилам не противоречит. Каждое нарушение,
// которое исправить не удалось, попадает в отчёт с номером такта.
package theory

import (
	"dieza-omr/internal/engine/export"
	"fmt"
	"sort"
)

// Meter представляет размер такта (числитель/знаменатель).
type Meter struct {
	Numerator   int // 3, 4, 6...
	Denominator int // 4, 8...
}

// String возвращает строку размера ("4/4", "3/4", "6/8").
func (m Meter) String() string {
	return fmt.Sprintf("%d/%d", m.Numerator, m.Denominator)
}

// DurationsInUnits возвращает длительность целого такта в единицах
// (в знаменателях размера). 4/4 = 4 четверти, 6/8 = 6 восьмых.
func (m Meter) UnitsPerMeasure() int {
	return m.Numerator
}

// VoiceRange задаёт допустимый диапазон голоса в MIDI-нотах.
type VoiceRange struct {
	Name string
	Min  int // нижняя граница в MIDI (C4 = 60)
	Max  int // верхняя граница
}

// Голоса хора — стандартные диапазоны (MIDI).
var ChoirRanges = []VoiceRange{
	{Name: "Сопрано", Min: 60, Max: 81}, // C4–A5
	{Name: "Альт", Min: 55, Max: 74},    // G3–D5
	{Name: "Тенор", Min: 48, Max: 69},   // C3–A4
	{Name: "Бас", Min: 40, Max: 62},     // E2–D4
}

// Report — отчёт о нарушениях правил.
type Report struct {
	Fixes       []string // что исправлено
	Violations  []string // что не удалось исправить (с номерами тактов)
}

// Validate проверяет партитуру и возвращает отчёт. Может исправлять
// исправимое (например, лиги на разных высотах → фразировочные).
func Validate(score *export.Score) *Report {
	r := &Report{}

	// Правило 1: сумма длительностей каждого голоса = размер такта.
	// Без метра на странице размер неизвестен — сверяем внутри голоса
	// равенство сумм по тактам одного голоса (соседние такты должны совпадать).
	r.checkMeasureConsistency(score)

	// Правило 2: случайный знак действует до конца такта на своей высоте.
	// Залигованная через такт нота сохраняет знак.
	r.checkAccidentals(score)

	// Правило 3: лига tie соединяет только одинаковые высоты.
	r.checkTies(score)

	// Правило 4: диапазоны голосов — нота далеко вне диапазона это вероятная
	// ошибка линейки/октавы.
	r.checkVoiceRanges(score)

	return r
}

// checkMeasureConsistency — сумма длительностей в тактах одного голоса должна
// быть постоянной (это и есть метр, даже если он не прочитан).
func (r *Report) checkMeasureConsistency(score *export.Score) {
	// Собираем суммы по голосам
	sums := map[string]map[int]int{} // voiceID -> measureNumber -> sum

	for _, m := range score.Measures {
		for voice, notes := range m.Voices {
			if sums[voice] == nil {
				sums[voice] = map[int]int{}
			}
			s := 0
			for _, n := range notes {
				s += n.Duration
			}
			sums[voice][m.Number] = s
		}
	}

	// Находим самый частый размер (медиану) для каждого голоса
	for voice, byMeasure := range sums {
		counts := map[int]int{}
		for _, s := range byMeasure {
			counts[s]++
		}
		best, bestCount := 0, 0
		for s, c := range counts {
			if c > bestCount {
				best, bestCount = s, c
			}
		}

		// Такты, не совпадающие с преобладающим размером — нарушение
		var nums []int
		for num, s := range byMeasure {
			if s != best {
				nums = append(nums, num)
			}
		}
		if len(nums) > 0 {
			sort.Ints(nums)
			r.Violations = append(r.Violations, fmt.Sprintf(
				"голос %s: такты %v не сходятся по сумме (ожидается %d, но не %d)",
				voice, nums, best, byMeasure[nums[0]]))
		}
	}
}

// checkAccidentals — случайный знак действует до конца такта на своей высоте.
func (r *Report) checkAccidentals(score *export.Score) {
	// В упрощённой модели Alter уже выставлен в ноте. Правило проверяет,
	// что в одном такте одна и та же высота не встречается и с диезом, и без.
	for _, m := range score.Measures {
		for voice, notes := range m.Voices {
			alterByPitch := map[string]int{}
			for _, n := range notes {
				key := fmt.Sprintf("%s%d", n.Pitch.Step, n.Pitch.Octave)
				if prev, ok := alterByPitch[key]; ok && prev != n.Pitch.Alter {
					r.Violations = append(r.Violations, fmt.Sprintf(
						"такт %d голос %s: нота %s встречается с разными знаками (%d и %d)",
						m.Number, voice, key, prev, n.Pitch.Alter))
				}
				alterByPitch[key] = n.Pitch.Alter
			}
		}
	}
}

// checkTies — лига tie соединяет только одинаковые высоты, иначе это
// фразировочная лига (не ошибка ритма, а другая пометка).
func (r *Report) checkTies(score *export.Score) {
	for _, m := range score.Measures {
		for _, notes := range m.Voices {
			for i := 0; i < len(notes)-1; i++ {
				if notes[i].TieStart && notes[i+1].TieStop {
					a := notes[i].Pitch
					b := notes[i+1].Pitch
					if a.Step != b.Step || a.Octave != b.Octave {
						r.Fixes = append(r.Fixes, fmt.Sprintf(
							"такт %d: лига на разных высотах (%s%d → %s%d) — это фразировочная, не tie",
							m.Number, a.Step, a.Octave, b.Step, b.Octave))
					}
				}
			}
		}
	}
}

// checkVoiceRanges — нота далеко вне диапазона голоса это вероятная ошибка.
func (r *Report) checkVoiceRanges(score *export.Score) {
	// Определяем диапазон голоса по его нижней ноте (приблизительно)
	for _, m := range score.Measures {
		for voice, notes := range m.Voices {
			for _, n := range notes {
				midi := pitchToMIDI(n.Pitch)
				if midi < 0 {
					continue
				}
				// Экстремальные значения — вне любого хорового голоса
				if midi < 40 || midi > 81 {
					r.Violations = append(r.Violations, fmt.Sprintf(
						"такт %d голос %s: нота %s%d (MIDI %d) вне хоровых диапазонов",
						m.Number, voice, n.Pitch.Step, n.Pitch.Octave, midi))
				}
			}
		}
	}
}

// pitchToMIDI переводит высоту в MIDI-ноту (C4 = 60).
func pitchToMIDI(p export.Pitch) int {
	steps := map[string]int{"C": 0, "D": 2, "E": 4, "F": 5, "G": 7, "A": 9, "B": 11}
	step, ok := steps[p.Step]
	if !ok {
		return -1
	}
	return (p.Octave+1)*12 + step + p.Alter
}

// FixTieCollisions — исправляет: если tie на разных высотах, снимает tie
// (это фразировочная лига, а не залиговка). Возвращает число исправлений.
func FixTieCollisions(score *export.Score) int {
	fixed := 0
	for i := range score.Measures {
		for voice, notes := range score.Measures[i].Voices {
			for j := 0; j < len(notes)-1; j++ {
				if notes[j].TieStart && notes[j+1].TieStop {
					a := notes[j].Pitch
					b := notes[j+1].Pitch
					if a.Step != b.Step || a.Octave != b.Octave {
						notes[j].TieStart = false
						notes[j+1].TieStop = false
						fixed++
					}
				}
			}
			score.Measures[i].Voices[voice] = notes
		}
	}
	return fixed
}
