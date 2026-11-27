// Command dieza-extract — дамп extract для сверки с Python (symbols.py).
//   dieza-extract cls.raw dims.raw gn.raw out.json
package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"sort"

	"dieza-omr/internal/ml"
)

func main() {
	if len(os.Args) < 5 {
		log.Fatal("usage: dieza-extract cls.raw dims.raw gn.raw out.json")
	}
	clsData := readFile(os.Args[1])
	dims := readFile(os.Args[2])
	gn := readFile(os.Args[3])
	h := int(int32(binary.LittleEndian.Uint32(dims[0:4])))
	w := int(int32(binary.LittleEndian.Uint32(dims[4:8])))

	// head-вероятности (опционально, 6-й аргумент)
	var head []float32
	if len(os.Args) > 5 {
		headData := readFile(os.Args[5])
		head = make([]float32, len(headData)/4)
		for i := range head {
			head[i] = math.Float32frombits(binary.LittleEndian.Uint32(headData[i*4 : i*4+4]))
		}
	}

	cls := &ml.Grid8{W: w, H: h, Pix: clsData}
	probs := &ml.ProbMap{Head: head}
	res := ml.Extract(cls, probs, gn)

	type chordSig struct {
		X      float64
		StemX  *float64
		Up     *bool
		Flags  int
		Beams  int
		Heads  [][2]any
	}
	summary := map[string]any{}
	staves := [][]int{}
	for _, s := range res.Staves {
		staves = append(staves, []int{s.ID, s.Left, s.Right, s.System, s.IndexInSystem})
	}
	systems := [][]int{}
	for _, ss := range res.Systems {
		var ids []int
		for _, s := range ss {
			ids = append(ids, s.ID)
		}
		systems = append(systems, ids)
	}
	nChords := map[int]int{}
	chords := map[int][]chordSig{}
	for sid, lst := range res.Chords {
		nChords[sid] = len(lst)
		for _, c := range lst {
			var hs [][2]any
			for _, h := range c.Heads {
				hs = append(hs, [2]any{int(math.Round(h.Pitch)), h.Hk})
			}
			sort.Slice(hs, func(i, j int) bool {
				pi := hs[i][0].(int)
				pj := hs[j][0].(int)
				if pi != pj {
					return pi < pj
				}
				return hs[i][1].(string) < hs[j][1].(string)
			})
			chords[sid] = append(chords[sid], chordSig{round1(c.X), round1ptr(c.StemX), c.Up, c.Flags, c.Beams, hs})
		}
	}
	heads := 0
	for _, lst := range res.Chords {
		for _, c := range lst {
			heads += len(c.Heads)
		}
	}
	rests := map[int][][3]any{}
	for sid, lst := range res.Rests {
		for _, o := range lst {
			rests[sid] = append(rests[sid], [3]any{round1(o.Cx), o.Shape, o.Dots})
		}
	}
	bars := map[int][]float64{}
	for sid, lst := range res.Bars {
		for _, x := range lst {
			bars[sid] = append(bars[sid], round1(x))
		}
	}
	keys := map[int][][2]any{}
	for sid, lst := range res.Keys {
		for _, o := range lst {
			keys[sid] = append(keys[sid], [2]any{o.Sign, round1(o.Cx)})
		}
	}
	clefs := map[int][]string{}
	for sid, lst := range res.Clefs {
		for _, o := range lst {
			clefs[sid] = append(clefs[sid], o.Kindc)
		}
	}
	timesig := map[int]int{}
	for sid, lst := range res.Timesig {
		timesig[sid] = len(lst)
	}
	type meterOut struct {
		X      float64 `json:"x"`
		Beats  int     `json:"beats"`
		Type   int     `json:"beat_type"`
		Symbol string  `json:"symbol"`
	}
	meters := map[int][]meterOut{}
	for sid, lst := range res.Meters {
		for _, m := range lst {
			meters[sid] = append(meters[sid], meterOut{round1(m.X), m.Sig[0], m.Sig[1], m.Sym})
		}
	}
	summary["staves"] = staves
	summary["systems"] = systems
	summary["n_chords"] = nChords
	summary["chords"] = chords
	summary["heads"] = heads
	summary["stems"] = len(res.Stems)
	summary["rests"] = rests
	summary["bars"] = bars
	summary["keys"] = keys
	summary["clefs"] = clefs
	summary["timesig"] = timesig
	summary["meters"] = meters
	summary["time_symbol"] = res.TimeSymbol
	var accs [][3]any
	for _, a := range res.Accs {
		accs = append(accs, [3]any{round1(a.Cx), round1(a.Cy), a.Shape})
	}
	summary["accs"] = accs

	data, _ := json.MarshalIndent(summary, "", " ")
	if err := os.WriteFile(os.Args[4], data, 0644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("staves=%d systems=%v heads=%d stems=%d chords=%v\n",
		len(res.Staves), systems, heads, len(res.Stems), nChords)
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func round1ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := math.Round(*v*10) / 10
	return &r
}

func readFile(p string) []byte {
	d, err := os.ReadFile(p)
	if err != nil {
		log.Fatal(err)
	}
	return d
}
