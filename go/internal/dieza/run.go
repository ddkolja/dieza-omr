package dieza

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Точный перенос run.py: run(omr, out, title).

// RunReport — отчёт конвейера (report dict в Python).
type RunReport struct {
	Sheets           int              `json:"sheets"`
	Systems          int              `json:"systems"`
	Warnings         []string         `json:"warnings"`
	Measures         int              `json:"measures"`
	Meters           map[string]int   `json:"meters"`
	DurationMismatch int              `json:"duration_mismatch"`
	Mismatches       []map[string]any `json:"mismatches"`
	Extra            map[string]any   `json:"-"`

	// Pages — статистика по листам (.omr) для run_page в БД. Не влияет на MusicXML.
	Pages []PageStat `json:"pages,omitempty"`
}

// PageStat — такты/ноты/системы одного листа.
type PageStat struct {
	Page     int      `json:"page"`
	Systems  int      `json:"systems"`
	Measures int      `json:"measures"`
	Notes    int      `json:"notes"`
	Meters   []string `json:"meters"`
}

// Run — run(run.py:10): полный конвейер от .omr до MusicXML.
func Run(omrPath, outPath, title string) (*RunReport, error) {
	sheets, err := ReadProject(omrPath)
	if err != nil {
		return nil, err
	}
	return RunSheets(sheets, outPath, title)
}

// RunSheets — полный конвейер от []*Sheet до MusicXML.
// Используется ml_adapter.go: ResultFromImage → Sheet → RunSheets.
func RunSheets(sheets []*Sheet, outPath, title string) (*RunReport, error) {
	measures, rep := BuildScore(sheets, nil, false)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	var bad []map[string]any
	for i, m := range measures {
		for key, evs := range m.Voices {
			s := RF(0)
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
			}
			if m.Meter == nil || s.Cmp(m.Meter) != 0 {
				bad = append(bad, map[string]any{
					"measure": i + 1, "staff": key[0] + 1, "voice": key[1],
					"length": s.RatString(), "meter": ratStr(m.Meter),
				})
			}
		}
	}
	if err := ExportMusicXML(measures, outPath, title, false, nil, nil, nil, "original"); err != nil {
		return nil, err
	}
	meterCount := map[string]int{}
	for _, m := range measures {
		meterCount[ratStr(m.Meter)]++
	}
	r := &RunReport{
		Sheets:           len(sheets),
		Systems:          rep["systems"].(int),
		Warnings:         rep["warnings"].([]string),
		Measures:         len(measures),
		Meters:           meterCount,
		DurationMismatch: len(bad),
		Mismatches:       bad,
		Extra:            rep,
	}
	if len(r.Mismatches) > 60 {
		r.Mismatches = r.Mismatches[:60]
	}
	// система номер: сколько систем на каждом листе (для Pages).
	sheetsSystems, ok := rep["sheet_systems"].([]int)
	if !ok {
		sheetsSystems = make([]int, len(sheets))
		for _, sh := range sheets {
			sheetsSystems[sh.Number-1] = len(sh.Systems)
		}
	}
	// статистика по листам: такты и ноты после сплита (m.Sheet = номер листа с 1)
	perSheet := map[int]*PageStat{}
	for _, m := range measures {
		p := perSheet[m.Sheet]
		if p == nil {
			p = &PageStat{Page: m.Sheet}
			perSheet[m.Sheet] = p
		}
		p.Measures++
		p.Meters = append(p.Meters, ratStr(m.Meter))
		for _, evs := range m.Voices {
			for _, e := range evs {
				p.Notes += len(e.Notes)
			}
		}
	}
	for i := 1; i <= r.Sheets; i++ {
		p := perSheet[i]
		if p == nil {
			p = &PageStat{Page: i}
			perSheet[i] = p
		}
		if i-1 < len(sheetsSystems) {
			p.Systems = sheetsSystems[i-1]
		}
		r.Pages = append(r.Pages, *p)
	}
	return r, nil
}

// DebugChords — отладка: число аккордов/пауз по станам.
func DebugChords(path string) error {
	sheets, err := ReadProject(path)
	if err != nil {
		return err
	}
	for si, sh := range sheets {
		chords := BuildChords(sh)
		fmt.Fprintf(os.Stderr, "sheet %d: rel kinds:", si)
		kinds := map[string]int{}
		for _, r := range sh.Rel {
			kinds[r.Kind]++
		}
		for _, k := range []string{"head-stem", "flag-stem", "augmentation", "alter-head", "chord-syllable", "chord-stem", "fermata-chord", "mirror"} {
			fmt.Fprintf(os.Stderr, " %s=%d", k, kinds[k])
		}
		fmt.Fprintln(os.Stderr)
		for st, lst := range chords {
			heads := 0
			for _, c := range lst {
				heads += len(c.Heads)
			}
			fmt.Fprintf(os.Stderr, "  staff %d: chords=%d heads=%d\n", st, len(lst), heads)
		}
	}
	return nil
}

// DebugStage — отладка конвейера buildScore по шагам.
func DebugStage(path string) error {
	sheets, err := ReadProject(path)
	if err != nil {
		return err
	}
	sh := sheets[0]
	chords := BuildChords(sh)
	fmt.Fprintln(os.Stderr, "chord staffs:", len(chords))
	si := 0
	staffIDs := sh.Systems[si]
	stacks := sh.Stacks[si]
	fmt.Fprintln(os.Stderr, "staffIDs:", staffIDs, "stacks:", stacks)
	for k, sid := range staffIDs {
		st := sh.StaffOf(sid)
		left, right := float64(stacks[0][0]), float64(stacks[0][1])
		var cs []*Chord
		for _, c := range chords[sid] {
			if left <= c.X && c.X < right {
				cs = append(cs, c)
			}
		}
		var rs []*Sym
		for _, r := range sh.Of("rest") {
			if r.Staff == sid && left <= r.CX && r.CX < right {
				rs = append(rs, r)
			}
		}
		fmt.Fprintf(os.Stderr, "k=%d sid=%d: chords_total=%d in_span=%d rests=%d\n", k, sid, len(chords[sid]), len(cs), len(rs))
		split := voiceSplit(cs, rs, sh.Interline, false, false)
		for v := 1; v <= 2; v++ {
			evs := events(split[v], st, &StaffContext{Clef: "TREBLE"}, map[[2]any]int{}, nil, 0)
			fmt.Fprintf(os.Stderr, "  voice %d: split_items=%d events=%d\n", v, len(split[v]), len(evs))
			for _, e := range evs {
				fmt.Fprintf(os.Stderr, "    ev x=%.0f dur=%s notes=%d\n", e.X, e.Dur.RatString(), len(e.Notes))
			}
		}
	}
	return nil
}

// DebugSums — отладка: суммы голосов по тактам (сравнение с Python).
func DebugSums(path string) error {
	sheets, err := ReadProject(path)
	if err != nil {
		return err
	}
	measures, _ := buildScore(sheets, []string{"TREBLE", "BASS"}, false)
	for i, m := range measures {
		for key, evs := range m.Voices {
			s := RF(0)
			var durs []string
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
				durs = append(durs, e.Dur.RatString())
			}
			fmt.Printf("%d (%d, %d) %s %v\n", i, key[0], key[1], s.RatString(), durs)
		}
	}
	return nil
}

func ratStr(r F) string {
	if r == nil {
		return "None"
	}
	return r.RatString()
}

// BuildScore — публичная обёртка build_score (score.py:216).
func BuildScore(sheets []*Sheet, clefsDefault []string, ownHeads bool) ([]*Measure, map[string]any) {
	if clefsDefault == nil {
		clefsDefault = []string{"TREBLE", "BASS"}
	}
	return buildScore(sheets, clefsDefault, ownHeads)
}

// DebugMerge — отладка: где срабатывает divisi-слияние (сравнение с Python).
func DebugMerge(path string) error {
	sheets, err := ReadProject(path)
	if err != nil {
		return err
	}
	measures, _ := buildScore(sheets, []string{"TREBLE", "BASS"}, false)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	n := 0
	for _, m := range measures {
		for k := range m.Voices {
			if k[0]+1 > n {
				n = k[0] + 1
			}
		}
	}
	names := partLayout(measures, n, "original", nil, nil)
	for _, part := range names {
		for i, m := range measures {
			if len(part.Srcs) != 2 || part.Srcs[0][0] != part.Srcs[1][0] {
				continue
			}
			e1 := m.Voices[part.Srcs[0]]
			e2 := m.Voices[part.Srcs[1]]
			same := len(e1) == len(e2)
			reason := ""
			var keys []string
			if !same {
				reason = fmt.Sprintf("len %d vs %d", len(e1), len(e2))
			}
			if same {
				for j := range e1 {
					a, b := e1[j], e2[j]
					if (len(a.Notes) == 0 && len(b.Notes) == 0) || (len(a.Notes) > 0 && len(b.Notes) > 0 && chordKeyEq(a.ChordKey, b.ChordKey)) {
						if len(a.Notes) > 0 {
							keys = append(keys, fmt.Sprintf("(%s, %s)", chordKeyStr(a.ChordKey), chordKeyStr(b.ChordKey)))
						}
					} else {
						same = false
						if len(a.Notes) == 0 || len(b.Notes) == 0 {
							reason = fmt.Sprintf("j=%d notes %d vs %d", j, len(a.Notes), len(b.Notes))
						} else {
							reason = fmt.Sprintf("j=%d key %s vs %s", j, chordKeyStr(a.ChordKey), chordKeyStr(b.ChordKey))
						}
						break
					}
				}
			}
			if same && len(e1) > 0 {
				fmt.Printf("measure %d staff %d: MERGE, keys=[%s]\n", i, part.Srcs[0][0], strings.Join(keys, ", "))
			} else {
				fmt.Printf("measure %d staff %d: NOMERGE (%s) n1=%d n2=%d\n", i, part.Srcs[0][0], reason, len(e1), len(e2))
			}
		}
	}
	return nil
}

// chordKeyEq — семантика Python getattr(a,'chord_key',1) == getattr(b,'chord_key',2):
// разные дефолты, т.е. отсутствие ключа никогда не равно.
func chordKeyEq(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func chordKeyStr(k any) string {
	if k == nil {
		return "None"
	}
	return fmt.Sprint(k)
}

// Summary — краткая строка отчёта для логов.
func (r *RunReport) Summary() string {
	var keys []string
	for k := range r.Meters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, r.Meters[k]))
	}
	return strings.Join(parts, " ")
}
