// Command sosna_eval проверяет вывод движка на «Сосне» (Танеев) против эталона и музыкальных
// инвариантов: счёт по партиям, затакт, диапазон сопрано (нет призрачной ноты метронома),
// регистр текста, нумерация тактов.
//
//	go run ./test/sosna_eval -actual out.musicxml [-reference ../reference/sosna-reference.musicxml]
//
// Вывод получают тем же конвейером, что worker, без правки руками:
//
//	go run ./cmd/dieza-page testsets/choir/scores/sosna-taneev.pdf out 1 2   # out.full.musicxml
//
// Код возврата 1, если хоть одна проверка не прошла.
package main

import (
	"bytes"
	"encoding/xml"
	"flag"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"dieza-omr/internal/evaluate"
)

// Известное расхождение эталона. Эталон получен старым Python-движком, а не независимо; бас в нём
// на одну диатоническую ступень выше напечатанного (первая нота затакта: эталон E3, на листе
// нота лежит на средней линии басового ключа — D3; замер по пикселям: линии стана y=245..297,
// центр головки 270,5, средняя линия 271). Пока владелец не сверил, тест фиксирует именно это
// расхождение (ровно −1 ступень во всех нотах баса), а не прячет и не «подгоняет» движок.
const bassStepOffset = -1

// Такты (считая затакт первым, как Sibelius), где ритм баса эталона расходится с печатью. После
// исправления эталона владельцем (28.11, такт 11: ч — 8 — 8 — ч — 8 — 8) таких тактов нет; любое
// расхождение ритма баса теперь — ошибка движка, а не эталона.
var knownBassRhythmDeviations = []int{}

// Известный остаток: в одной из партий последнее «тёт.» всё ещё читается как «тет.».
const knownYoMisses = 1

type finding struct {
	Name   string
	OK     bool
	Detail string
}

type xmlScore struct {
	Parts []struct {
		ID       string `xml:"id,attr"`
		Measures []struct {
			Number   string `xml:"number,attr"`
			Implicit string `xml:"implicit,attr"`
			Elements []struct {
				XMLName   xml.Name
				Divisions int  `xml:"divisions"`
				Duration  int  `xml:"duration"`
				Chord     *int `xml:"chord"`
				Rest      *int `xml:"rest"`
				Pitch     *struct {
					Step   string `xml:"step"`
					Alter  int    `xml:"alter"`
					Octave int    `xml:"octave"`
				} `xml:"pitch"`
				Lyrics []struct {
					Text string `xml:"text"`
				} `xml:"lyric"`
				Numbering string `xml:"measure-numbering"`
				Notations *struct {
					Slurs []struct {
						Type string `xml:"type,attr"`
					} `xml:"slur"`
				} `xml:"notations"`
			} `xml:",any"`
		} `xml:"measure"`
	} `xml:"part"`
}

type event struct {
	Onset, Dur string
	Step       int // диатоническая высота: октава*7 + номер ступени (C=0)
}

type partData struct {
	Events [][]event // по тактам
	Lyrics []string  // в порядке следования
}

func load(path string) (*xmlScore, map[string]*partData, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var sc xmlScore
	if err := xml.Unmarshal(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}), &sc); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	stepIdx := map[string]int{"C": 0, "D": 1, "E": 2, "F": 3, "G": 4, "A": 5, "B": 6}
	out := map[string]*partData{}
	for _, p := range sc.Parts {
		pd := &partData{}
		div := 1
		for _, m := range p.Measures {
			t := new(big.Rat)
			last := new(big.Rat) // onset последней ноты (для аккордов)
			var evs []event
			for _, e := range m.Elements {
				if e.Divisions > 0 {
					div = e.Divisions
				}
				d := big.NewRat(int64(e.Duration), int64(div))
				switch e.XMLName.Local {
				case "backup":
					t.Sub(t, d)
				case "forward":
					t.Add(t, d)
				case "note":
					for _, l := range e.Lyrics {
						pd.Lyrics = append(pd.Lyrics, l.Text)
					}
					onset := new(big.Rat).Set(t)
					if e.Chord != nil {
						onset.Set(last)
					} else {
						last.Set(t)
						t.Add(t, d)
					}
					if e.Rest == nil && e.Pitch != nil {
						evs = append(evs, event{onset.RatString(), d.RatString(), e.Pitch.Octave*7 + stepIdx[e.Pitch.Step]})
					}
				}
			}
			pd.Events = append(pd.Events, evs)
		}
		out[p.ID] = pd
	}
	return &sc, out, nil
}

func check(actualPath, referencePath string) ([]finding, error) {
	asc, act, err := load(actualPath)
	if err != nil {
		return nil, err
	}
	_, ref, err := load(referencePath)
	if err != nil {
		return nil, err
	}
	res, err := evaluate.EvaluateFile(actualPath, referencePath)
	if err != nil {
		return nil, err
	}
	var fs []finding
	add := func(name string, ok bool, format string, a ...any) {
		fs = append(fs, finding{name, ok, fmt.Sprintf(format, a...)})
	}

	for _, id := range []string{"P1", "P2", "P3"} {
		pr := res.Parts[id]
		if pr == nil {
			add(id+": партия есть", false, "нет в выводе или эталоне")
			continue
		}
		add(id+": такты совпадают с эталоном", pr.CorrectMeasures == pr.TotalMeasures,
			"%d/%d тактов, %d/%d нот", pr.CorrectMeasures, pr.TotalMeasures, pr.CorrectNotes, pr.TotalNotes)
	}

	// Бас: ритм и высоты по отдельности. Высоты в эталоне — на ступень выше (см. bassStepOffset).
	a, r := act["P4"], ref["P4"]
	if a == nil || r == nil {
		add("P4: партия есть", false, "нет в выводе или эталоне")
	} else {
		rhythmBad, offsetBad := 0, 0
		var badBars []int
		for i := range r.Events {
			if i >= len(a.Events) {
				rhythmBad++
				badBars = append(badBars, i+1)
				continue
			}
			ae, re := a.Events[i], r.Events[i]
			if len(ae) != len(re) {
				rhythmBad++
				badBars = append(badBars, i+1)
				continue
			}
			bad := false
			for k := range re {
				if ae[k].Onset != re[k].Onset || ae[k].Dur != re[k].Dur {
					bad = true
				}
				if ae[k].Step-re[k].Step != bassStepOffset {
					offsetBad++
				}
			}
			if bad {
				rhythmBad++
				badBars = append(badBars, i+1)
			}
		}
		add("P4: ритм совпадает с эталоном (кроме известных расхождений эталона с печатью)",
			fmt.Sprint(badBars) == fmt.Sprint(knownBassRhythmDeviations), "расхождения в тактах %v, ожидалось %v", badBars, knownBassRhythmDeviations)
		add("P4: высоты ровно на 1 ступень ниже эталона (известное расхождение эталона)", offsetBad == 0,
			"нот с иным смещением: %d", offsetBad)
	}

	// Лига баса: начинается на целой ноте такта 13 и заканчивается в такте 14 (раньше начало терялось:
	// аккорд без штиля в двухголосном стане получал лигу «вниз» только во втором голосе).
	if len(asc.Parts) == 4 {
		count := func(bar int, typ string) int {
			n := 0
			if bar >= len(asc.Parts[3].Measures) {
				return 0
			}
			for _, e := range asc.Parts[3].Measures[bar-1].Elements {
				if e.Notations != nil {
					for _, s := range e.Notations.Slurs {
						if s.Type == typ {
							n++
						}
					}
				}
			}
			return n
		}
		add("бас: лига с такта 13 на такт 14", count(13, "start") == 1 && count(14, "stop") == 1,
			"такт 13: начал %d, такт 14: концов %d", count(13, "start"), count(14, "stop"))
	}

	// Затакт: первый такт неполный, нумеруется как 1 (как в печати) и implicit; дальше 2, 3, … без пропусков.
	if len(asc.Parts) > 0 && len(asc.Parts[0].Measures) > 0 {
		m := asc.Parts[0].Measures[0]
		add("затакт: number=1 implicit=yes", m.Number == "1" && m.Implicit == "yes", "number=%q implicit=%q", m.Number, m.Implicit)
		seq := true
		for i, pm := range asc.Parts[0].Measures {
			if pm.Number != strconv.Itoa(i+1) {
				seq = false
			}
		}
		add("номера тактов 1..N подряд", seq, "партия 1 из %d тактов", len(asc.Parts[0].Measures))
		numbering := ""
		for _, e := range m.Elements {
			if e.Numbering != "" {
				numbering = e.Numbering
			}
		}
		add("нумерация тактов: measure-numbering=system", numbering == "system", "значение %q", numbering)
	}

	// Темп с листа: «Adagio ♩ = 63» — слово, метроном (четверть = 63) и sound tempo=63, не словарные 71.
	if raw, err := os.ReadFile(actualPath); err == nil {
		text := string(raw)
		// Динамики и вилок на этих двух страницах в эталоне нет: любые такие знаки — ложные срабатывания
		// (раньше значок «>» меньше интервала стана читался как sf в 16-м такте).
		add("нет ложной динамики и вилок", strings.Count(text, "<dynamics")+strings.Count(text, "<wedge") == 0,
			"динамик: %d, вилок: %d", strings.Count(text, "<dynamics"), strings.Count(text, "<wedge"))
		metro := regexp.MustCompile(`<metronome><beat-unit>quarter</beat-unit><per-minute>63</per-minute></metronome>`).MatchString(text)
		add("темп: метроном четверть = 63", metro, "тег <metronome> с quarter/63 в выводе: %v", metro)
		add("темп: sound tempo=63 (не словарное значение)", strings.Contains(text, `<sound tempo="63"/>`) && !strings.Contains(text, `<sound tempo="71"/>`), "sound tempo=63: %v, sound tempo=71: %v", strings.Contains(text, `<sound tempo="63"/>`), strings.Contains(text, `<sound tempo="71"/>`))
		// Шапка: в печати Sibelius заголовок 18.9 пт, авторы 9.45 пт; раньше было 23 и 17.
		sizes := map[string]int{}
		for _, m := range regexp.MustCompile(`<credit-type>(\w+)</credit-type><credit-words[^>]*font-size="(\d+)"`).FindAllStringSubmatch(text, -1) {
			n, _ := strconv.Atoi(m[2])
			sizes[m[1]] = n
		}
		// «ё» в тексте: «у-тё-се», «рас-тёт», «всё» — тесты ставили «е» (рамка слога обрезана по верху).
		yo := strings.Count(text, "<text>тё</text>") + strings.Count(text, "<text>тёт") + strings.Count(text, "<text>всё")
		add("текст: «ё» сохранена («утёсе», «растёт», «всё»)", yo >= 14 && strings.Count(text, "<text>тет,</text>")+strings.Count(text, "<text>тет.</text>") <= knownYoMisses, "слогов с ё: %d (ждали не меньше 14)", yo)
		add("шапка: заголовок 18–20 пт", sizes["title"] >= 18 && sizes["title"] <= 20, "заголовок %d пт", sizes["title"])
		add("шапка: композитор и автор слов 9–11 пт", sizes["composer"] >= 9 && sizes["composer"] <= 11 && sizes["lyricist"] >= 9 && sizes["lyricist"] <= 11, "композитор %d пт, автор слов %d пт", sizes["composer"], sizes["lyricist"])
	}

	// Сопрано: призрачная нота метронома (♩=63 над станом) давала E6; верх партии — A5.
	if sp := act["P1"]; sp != nil {
		hi := 0
		for _, bar := range sp.Events {
			for _, e := range bar {
				if e.Step > hi {
					hi = e.Step
				}
			}
		}
		const a5 = 5*7 + 5
		add("сопрано: нет нот выше A5 (нота метронома не в стане)", hi <= a5, "верхняя нота: диатоническая высота %d, предел %d", hi, a5)
	}

	// Текст: заглавная — только в начале произведения и после конца предложения.
	if sp := act["P1"]; sp != nil {
		var bad []string
		for i, t := range sp.Lyrics {
			rs := []rune(t)
			if len(rs) == 0 || !unicode.IsUpper(rs[0]) {
				continue
			}
			if i == 0 {
				continue
			}
			prev := strings.TrimSpace(sp.Lyrics[i-1])
			if prev != "" && strings.ContainsAny(prev[len(prev)-1:], ".!?") {
				continue
			}
			bad = append(bad, fmt.Sprintf("%d:%q", i, t))
		}
		add("текст: заглавные только в начале и после . ! ?", len(bad) == 0, "лишние: %v", bad)
	}
	return fs, nil
}

func main() {
	actual := flag.String("actual", "", "MusicXML вывода движка")
	reference := flag.String("reference", "../reference/sosna-reference.musicxml", "MusicXML эталона")
	flag.Parse()
	if *actual == "" {
		flag.Usage()
		os.Exit(2)
	}
	fs, err := check(*actual, *reference)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	failed := 0
	for _, f := range fs {
		mark := "ок  "
		if !f.OK {
			mark = "FAIL"
			failed++
		}
		fmt.Printf("%s %s — %s\n", mark, f.Name, f.Detail)
	}
	if failed > 0 {
		os.Exit(1)
	}
}
