package dieza

import (
	"fmt"
	"regexp"
	"strings"
)

var VOICE_NAMES = []string{"Сопрано", "Альт", "Тенор", "Бас"}

type Part struct {
	ID   string
	Name string
	Clef string
	Srcs [][2]int
}

func staffClef(measures []*Measure, k, n int) string {
	for _, m := range measures {
		if c, ok := m.Clefs[k]; ok && c != "" {
			return c
		}
	}
	if float64(k) < float64(n)/2 {
		return "TREBLE"
	}
	return "BASS"
}

func sig(evs []*Event) string {
	var b strings.Builder
	for _, e := range evs {
		for _, n := range e.Notes {
			fmt.Fprintf(&b, "%s%d%d,", n.Step, n.Octave, n.Alter)
		}
		b.WriteString(";")
		b.WriteString(e.Dur.RatString())
		b.WriteString("|")
	}
	return b.String()
}

func partLayout(measures []*Measure, n int, layout string, singleStaves, twoVoiceStaves map[int]bool) []Part {
	split := func(k int) bool {
		if singleStaves[k] {
			return false
		}
		if twoVoiceStaves[k] {
			return true
		}
		for _, m := range measures {
			if sig(m.Voices[[2]int{k, 1}]) != sig(m.Voices[[2]int{k, 2}]) {
				return true
			}
		}
		return false
	}
	srcs := func(k int) [][2]int {
		if split(k) {
			return [][2]int{{k, 1}, {k, 2}}
		}
		return [][2]int{{k, 1}}
	}

	if layout == "each" {
		var out []Part
		for k := 0; k < n; k++ {
			if n == 2 {
				nm := []string{VOICE_NAMES[2*k], VOICE_NAMES[2*k+1]}
				cl := []string{"TREBLE", "TREBLE"}
				if staffClef(measures, k, n) == "BASS" {
					cl = []string{"TREBLE8", "BASS"}
				}
				if split(k) {
					for i := 0; i < 2; i++ {
						out = append(out, Part{fmt.Sprintf("P%d", len(out)+1+i), nm[i], cl[i], [][2]int{{k, i + 1}}})
					}
				} else {
					out = append(out, Part{fmt.Sprintf("P%d", len(out)+1), strings.Join(nm, ", "), staffClef(measures, k, n), [][2]int{{k, 1}}})
				}
			} else {
				base := fmt.Sprintf("Партия %d", k+1)
				if n == 4 {
					base = VOICE_NAMES[k]
				}
				clef := staffClef(measures, k, n)
				if split(k) {
					for i, r := range []string{"I", "II"} {
						out = append(out, Part{fmt.Sprintf("P%d", len(out)+1+i), base + " " + r, clef, [][2]int{{k, i + 1}}})
					}
				} else {
					out = append(out, Part{fmt.Sprintf("P%d", len(out)+1), base, clef, [][2]int{{k, 1}}})
				}
			}
			_ = srcs
		}
		return out
	}
	if layout == "two" && n == 4 {
		return []Part{
			{"P1", "Сопрано, Альт", "TREBLE", append(srcs(0), srcs(1)...)},
			{"P2", "Тенор, Бас", "BASS", append(srcs(2), srcs(3)...)},
		}
	}

	var names []string
	pno := pianoStaves(measures, n)
	if pno != nil {
		switch n - 2 {
		case 1:
			names = []string{"Голос"}
		case 2:
			names = []string{"Сопрано, Альт", "Тенор, Бас"}
		case 3:
			names = []string{"Сопрано, Альт", "Тенор", "Бас"}
		case 4:
			names = append([]string{}, VOICE_NAMES...)
		case 5:
			names = append([]string{"Соло"}, VOICE_NAMES...)
		default:
			for k := 0; k < n-2; k++ {
				names = append(names, fmt.Sprintf("Партия %d", k+1))
			}
		}
		names = append(names, "Фортепиано", "Фортепиано")
	} else {
		switch n {
		case 1:
			names = []string{"Голос"}
		case 2:
			names = []string{"Сопрано, Альт", "Тенор, Бас"}
		case 3:
			names = []string{"Сопрано, Альт", "Тенор", "Бас"}
		case 4:
			names = append([]string{}, VOICE_NAMES...)
		default:
			for k := 0; k < n; k++ {
				names = append(names, fmt.Sprintf("Партия %d", k+1))
			}
		}
	}
	out := make([]Part, 0, n)
	for k := 0; k < n; k++ {
		var ss [][2]int
		if singleStaves[k] {
			ss = [][2]int{{k, 1}}
		} else {
			ss = [][2]int{{k, 1}, {k, 2}}
		}
		out = append(out, Part{fmt.Sprintf("P%d", k+1), names[k], staffClef(measures, k, n), ss})
	}
	return out
}

var SOUND = map[string][2]string{
	"Сопрано":       {"voice.soprano", "С."},
	"Альт":          {"voice.alto", "А."},
	"Тенор":         {"voice.tenor", "Т."},
	"Бас":           {"voice.bass", "Б."},
	"Сопрано, Альт": {"voice.soprano", "С. А."},
	"Тенор, Бас":    {"voice.bass", "Т. Б."},
	"Голос":         {"voice.vocals", "Гол."},
	"Соло":          {"voice.vocals", "Соло"},
	"Фортепиано":    {"keyboard.piano", "Ф-но"},
}

func scorePart(i int, pid, name string) string {
	base := name
	if _, ok := SOUND[name]; !ok {
		base = strings.TrimSuffix(strings.Split(name, " ")[0], ",")
	}
	sound, abbr := "voice.vocals", name
	if v, ok := SOUND[name]; ok {
		sound, abbr = v[0], v[1]
	} else if v, ok := SOUND[base]; ok {
		sound, abbr = v[0], v[1]
	} else {
		short := name
		if len([]rune(short)) > 4 {
			short = string([]rune(short)[:4])
		}
		abbr = short + "."
	}
	prog := 53
	if strings.HasPrefix(sound, "keyboard") {
		prog = 1
	}
	return fmt.Sprintf(`<score-part id="%s"><part-name>%s</part-name><part-abbreviation>%s</part-abbreviation><score-instrument id="%s-I1"><instrument-name>%s</instrument-name><instrument-sound>%s</instrument-sound></score-instrument><midi-instrument id="%s-I1"><midi-channel>%d</midi-channel><midi-program>%d</midi-program><volume>80</volume></midi-instrument></score-part>`,
		pid, escape(name), escape(abbr), pid, escape(name), sound, pid, i%15+1, prog)
}

// ------------------------------------------------------------------ piano detection

var pedalWordRE = regexp.MustCompile(`(?i)^(?:([*✱⊛#x×]+)\s*)?(?:P|R)?(?:ed|cd|od|d)[.,]?$`)

func isPedal(text string) bool { return pedalWordRE.MatchString(strings.TrimSpace(text)) }

func pianoStaves(measures []*Measure, n int) *[2]int {
	if n < 3 {
		return nil
	}
	for _, m := range measures {
		if m.PianoParts != nil && m.PianoParts[1] == n-1 {
			return m.PianoParts
		}
	}
	rh, lh := n-2, n-1
	clefOf := func(k int) string {
		for _, m := range measures {
			if c, ok := m.Clefs[k]; ok && c != "" {
				return c
			}
		}
		return ""
	}
	if c := clefOf(rh); c != "TREBLE" && c != "" {
		return nil
	}
	if clefOf(lh) != "BASS" {
		return nil
	}
	type stat struct {
		events     int
		lyr, heads float64
	}
	stats := make(map[int]stat)
	for k := 0; k < n; k++ {
		var ev []*Event
		for _, m := range measures {
			for _, v := range []int{1, 2} {
				for _, e := range m.Voices[[2]int{k, v}] {
					if len(e.Notes) > 0 {
						ev = append(ev, e)
					}
				}
			}
		}
		lyrCount, heads := 0, 0
		for _, e := range ev {
			has := false
			if e.Lyric != "" && !isPedal(e.Lyric) {
				has = true
			}
			if len(e.Lyrics) > 0 {
				all := true
				for _, v := range e.Lyrics {
					if !isPedal(v.Text) {
						all = false
						break
					}
				}
				if !all {
					has = true
				}
			}
			if has {
				lyrCount++
			}
			heads += len(e.Notes)
		}
		den := float64(len(ev))
		if den == 0 {
			den = 1
		}
		stats[k] = stat{len(ev), float64(lyrCount) / den, float64(heads) / den}
	}

	sung := false
	for k := 0; k < n-2; k++ {
		if stats[k].lyr > 0.15 {
			sung = true
			break
		}
	}
	quiet := stats[rh].lyr < 0.2 && stats[lh].lyr < 0.2
	voiceHeads := 1.0
	for k := 0; k < n-2; k++ {
		if stats[k].events > 0 && stats[k].heads > voiceHeads {
			voiceHeads = stats[k].heads
		}
	}
	denseMin := voiceHeads + 0.15
	if denseMin < 1.25 {
		denseMin = 1.25
	}
	dense := stats[rh].heads >= denseMin || stats[lh].heads >= denseMin
	if sung && quiet && dense && stats[rh].events > 0 && stats[lh].events > 0 {
		return &[2]int{rh, lh}
	}
	return nil
}
