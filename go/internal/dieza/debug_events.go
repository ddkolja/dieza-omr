package dieza

import (
	"fmt"
)

// DebugEvents — отладка: события после сплита (сравнение с Python).
func DebugEvents(path string) error {
	sheets, err := ReadProject(path)
	if err != nil {
		return err
	}
	measures, _ := buildScore(sheets, []string{"TREBLE", "BASS"}, false)
	measures = SplitMeasures(measures, InferMeters(measures, ""))
	for i, m := range measures {
		staves := map[int]bool{}
		for k := range m.Voices {
			staves[k[0]] = true
		}
		for st := range staves {
			for v := 1; v <= 2; v++ {
				evs := m.Voices[[2]int{st, v}]
				fmt.Printf("%d,%d,%d: [", i, st, v)
				for j, e := range evs {
					if j > 0 {
						fmt.Print(" ")
					}
					fmt.Printf("(%d %s %s)", len(e.Notes), chordKeyStr(e.ChordKey), e.Dur.RatString())
				}
				fmt.Println("]")
			}
		}
	}
	return nil
}
