package dieza

import (
	"fmt"
	"sort"
	"strings"
)

// FB — bool pointer helper.
func FB(b bool) *bool       { return &b }
func FP(f float64) *float64 { return &f }
func IP(i int) *int         { return &i }

// Chord — словарь из build_chords: аккорд головок со штилем/флагами/точками.
// Nil-поля повторяют Python-None.
type Chord struct {
	X            float64
	StemX        *float64
	Tip          *float64
	Up           *bool // nil = неизвестное направление
	Heads        []*Sym
	Flags        int
	Beams        int
	Stem         *int
	Dots         int
	Void         bool
	Whole        bool
	Syll         []*Sym
	Fermata      any // nil | true | "below" (marks.find_fermatas: выгнута вверх/вниз)
	Accent       bool
	Alters       map[int]string
	DotHeads     map[int]bool // 'dot_heads': точки принадлежат отдельным головкам (chords.py)
	TieHeads     map[int]bool
	TieStopHeads map[int]bool
	SlurStart    []string
	SlurStop     []string
	BeamIDs      map[any]bool
}

// chordDuration реализован в types.go (ChordDuration).

// BuildChords — build_chords(assemble.py:156): символы страницы → аккорды по станам.
// Возвращает map[staff][]*Chord.
func BuildChords(sheet *Sheet) map[int][]*Chord {
	S := sheet.Syms
	stemHeads := map[int][]struct {
		id   int
		side string
	}{}
	flagOfStem := map[int][]string{}
	dotsOf := map[int]int{}
	alterOf := map[int]string{}
	syllOfChord := map[int][]*Sym{}
	chordStem := map[int]int{}
	fermata := map[int]bool{}

	for _, r := range sheet.Rel {
		switch r.Kind {
		case "head-stem":
			if S[r.Src] != nil && S[r.Tgt] != nil {
				side, _ := r.Attrs["head-side"].(string)
				stemHeads[r.Tgt] = append(stemHeads[r.Tgt], struct {
					id   int
					side string
				}{r.Src, side})
			}
		case "flag-stem":
			if S[r.Src] != nil {
				flagOfStem[r.Tgt] = append(flagOfStem[r.Tgt], S[r.Src].Shape)
			}
		case "augmentation":
			dotsOf[r.Tgt]++
		case "alter-head":
			if S[r.Src] != nil {
				alterOf[r.Tgt] = S[r.Src].Shape
			}
		case "chord-syllable":
			if S[r.Tgt] != nil {
				syllOfChord[r.Src] = append(syllOfChord[r.Src], S[r.Tgt])
			}
		case "chord-stem":
			chordStem[r.Src] = r.Tgt
		case "fermata-chord":
			fermata[r.Tgt] = true
		}
	}
	stemChord := map[int]int{}
	for k, v := range chordStem {
		stemChord[v] = k
	}
	out := map[int][]*Chord{}
	usedHeads := map[int]bool{}

	// сначала по стеблям: каждый стебель = аккорд (минимум 1 голова)
	var stems []*Sym
	for _, s := range S {
		if s.Kind == "stem" {
			stems = append(stems, s)
		}
	}
	sort.Slice(stems, func(i, j int) bool { return stems[i].ID < stems[j].ID })
	for _, stem := range stems {
		var heads []*Sym
		var side string
		for _, h := range stemHeads[stem.ID] {
			if S[h.id] != nil {
				if len(heads) == 0 {
					side = h.side
				}
				heads = append(heads, S[h.id])
			}
		}
		if len(heads) == 0 {
			continue
		}
		up := side != "LEFT"
		stemY := stem.Y
		stemH := stem.H
		p1y, p2y := stemY, stemY+stemH
		if med, ok := stem.Attrs["median"].([2][2]float64); ok {
			p1y = med[0][1]
			p2y = med[1][1]
		}
		var tip float64
		if up {
			tip = p1y
			if p2y < tip {
				tip = p2y
			}
		} else {
			tip = p1y
			if p2y > tip {
				tip = p2y
			}
		}
		staff := heads[0].Staff
		flags := 0
		for _, f := range flagOfStem[stem.ID] {
			for d, k := 1, 1; d <= 4; d, k = d+1, d+1 {
				if strings.HasPrefix(f, fmt.Sprintf("FLAG_%d", d)) {
					if k > flags {
						flags = k
					}
				}
			}
		}
		cid := -1
		if c, ok := stemChord[stem.ID]; ok {
			cid = c
		}
		dots := 0
		void := false
		for _, h := range heads {
			if dotsOf[h.ID] > dots {
				dots = dotsOf[h.ID]
			}
			if contains(h.Shape, "VOID") || contains(h.Shape, "WHOLE") {
				void = true
			}
		}
		stemx := stem.CX
		tipv := tip
		c := &Chord{
			X: meanCX(heads), StemX: &stemx, Tip: &tipv, Up: &up,
			Heads: heads, Flags: flags, Beams: 0, Stem: IP(stem.ID),
			Dots: dots, Void: void,
			Syll: syllOfChord[cid], Fermata: fermata[cid],
			Alters: map[int]string{},
		}
		out[staff] = append(out[staff], c)
		for _, h := range heads {
			usedHeads[h.ID] = true
		}
	}
	// stemless whole headed notes
	var allSyms []*Sym
	for _, s := range S {
		allSyms = append(allSyms, s)
	}
	sort.Slice(allSyms, func(i, j int) bool { return allSyms[i].ID < allSyms[j].ID })
	for _, h := range allSyms {
		if h.Kind != "head" || usedHeads[h.ID] {
			continue
		}
		if contains(h.Shape, "WHOLE") || contains(h.Shape, "BREVE") || contains(h.Shape, "VOID") {
			c := &Chord{X: h.CX, Heads: []*Sym{h}, Dots: dotsOf[h.ID], Void: true, Whole: true,
				Syll: nil, Fermata: false, Alters: map[int]string{}}
			out[h.Staff] = append(out[h.Staff], c)
		}
	}
	il := sheet.Interline
	// merge stemless whole heads at same x into one chord
	for st, lst := range out {
		var wh, rest []*Chord
		for _, c := range lst {
			if c.Whole {
				wh = append(wh, c)
			} else {
				rest = append(rest, c)
			}
		}
		sort.Slice(wh, func(i, j int) bool { return wh[i].X < wh[j].X })
		var merged []*Chord
		for _, c := range wh {
			if len(merged) > 0 && absf(merged[len(merged)-1].X-c.X) < il {
				merged[len(merged)-1].Heads = append(merged[len(merged)-1].Heads, c.Heads...)
			} else {
				merged = append(merged, c)
			}
		}
		out[st] = append(rest, merged...)
	}
	// beams между последовательными штилями одного направления
	for _, lst := range out {
		var stemsC []*Chord
		for _, c := range lst {
			if c.StemX != nil {
				stemsC = append(stemsC, c)
			}
		}
		sort.Slice(stemsC, func(i, j int) bool { return *stemsC[i].StemX < *stemsC[j].StemX })
		for _, dir := range []bool{true, false} {
			var ss []*Chord
			for _, c := range stemsC {
				if c.Up != nil && *c.Up == dir {
					ss = append(ss, c)
				}
			}
			for i := 0; i+1 < len(ss); i++ {
				a, b := ss[i], ss[i+1]
				if *b.StemX-*a.StemX > 6*il {
					continue
				}
				n := BeamCount(sheet, [2]float64{*a.StemX, *a.Tip}, [2]float64{*b.StemX, *b.Tip}, dir)
				if n > 0 {
					if n > a.Beams {
						a.Beams = n
					}
					if n > b.Beams {
						b.Beams = n
					}
				}
			}
		}
	}
	// alters per head
	for _, lst := range out {
		for _, c := range lst {
			c.Alters = map[int]string{}
			for _, h := range c.Heads {
				if a, ok := alterOf[h.ID]; ok {
					c.Alters[h.ID] = a
				}
			}
		}
	}
	return out
}

func meanCX(heads []*Sym) float64 {
	s := 0.0
	for _, h := range heads {
		s += h.CX
	}
	if len(heads) == 0 {
		return 0
	}
	return s / float64(len(heads))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func absf(a float64) float64 {
	if a < 0 {
		return -a
	}
	return a
}
