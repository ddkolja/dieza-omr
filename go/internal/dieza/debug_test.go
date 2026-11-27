package dieza

import (
	"fmt"
	"os"
	"testing"
)

// TestDumpSums — отладочный дамп сумм голосов (сравнение с Python-эталоном).
func TestDumpSums(t *testing.T) {
	if os.Getenv("DUMP_SUMS") == "" {
		t.Skip("set DUMP_SUMS=path.omr")
	}
	sheets, err := ReadProject(os.Getenv("DUMP_SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	measures, _ := buildScore(sheets, []string{"TREBLE", "BASS"}, false)
	for i, m := range measures {
		keys := make([][2]int, 0, len(m.Voices))
		for k := range m.Voices {
			keys = append(keys, k)
		}
		sortKeys(keys)
		for _, key := range keys {
			s := RF(0)
			var durs []string
			for _, e := range m.Voices[key] {
				s = rfAdd(s, e.Dur)
				durs = append(durs, e.Dur.RatString())
			}
			fmt.Printf("%d (%d, %d) %s %v\n", i, key[0], key[1], s.RatString(), durs)
		}
	}
}

func sortKeys(keys [][2]int) {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0; j-- {
			if keys[j][0] < keys[j-1][0] || (keys[j][0] == keys[j-1][0] && keys[j][1] < keys[j-1][1]) {
				keys[j], keys[j-1] = keys[j-1], keys[j]
			} else {
				break
			}
		}
	}
}
