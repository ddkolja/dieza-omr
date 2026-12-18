package dieza

import (
	"sort"

	"dieza-omr/internal/ml"
)

// ------------------------------------------------------------------ ml → dieza адаптеры

// mlStaffToStaff — тот же сэмплинг линий, что и в ml_adapter.go:resultToSheet, но для
// одного стана без построения целого Sheet (используется при сборке такта напрямую из
// ml.Result).
func mlStaffToStaff(mls *ml.MLStaff) *Staff {
	s := &Staff{ID: mls.ID, Left: mls.Left, Right: mls.Right, System: mls.System, IndexInSystem: mls.IndexInSystem}
	const nPoints = 10
	for line := 0; line < 5; line++ {
		for px := 0; px < nPoints; px++ {
			x := float64(mls.Left) + float64(mls.Right-mls.Left)*float64(px)/(nPoints-1)
			if x < float64(mls.Left) {
				x = float64(mls.Left)
			}
			if x > float64(mls.Right) {
				x = float64(mls.Right)
			}
			s.Lines[line] = append(s.Lines[line], StaffPoint{X: x, Y: mls.LineY(line, x)})
		}
	}
	return s
}

// mlHeadShape — ml.Obj.Hk ('black'|'half'|'whole') → форма головки движка.
var mlHeadShape = map[string]string{"black": "BLACK", "half": "HALF", "whole": "WHOLE"}

// mlObjToSym — конвертирует ml.Obj (головка/пауза/слог) в dieza.Sym для voiceSplit/events.
func mlObjToSym(o *ml.Obj, kind string) *Sym {
	s := &Sym{ID: o.ID, Kind: kind, Shape: o.Shape, X: o.X0, Y: o.Y0, W: o.W, H: o.H,
		CX: o.Cx, CY: o.Cy, Staff: o.Staff, Attrs: map[string]any{}}
	if kind == "head" {
		shape := mlHeadShape[o.Hk]
		if shape == "" {
			shape = "BLACK"
		}
		s.Shape = shape
		// symbols.py: heads.append(Obj(..., pitch=step, ...)) — pitch всегда задан (int),
		// а head_pitch/score.py читают его через `if h.pitch is None`, не через truthy-проверку.
		// `step=0` (нота точно на средней линии стана, напр. си4 в скрипичном ключе) — валидное
		// и ЧАСТОЕ значение; `o.Pitch != 0` здесь трактовал его как "не задано" и откатывался на
		// st.Step(h.CX, h.CY) — пересчёт по загрублённой 10-точечной аппроксимации стана
		// (mlStaffToStaff), а не по точной top_fn/bot_fn, которой уже посчитан o.Pitch в symbols_extract.go.
		p := o.Pitch
		s.Pitch = &p
	}
	if o.Dots > 0 {
		s.Attrs["dots"] = o.Dots
	}
	if o.Fermata != nil {
		s.Attrs["fermata"] = o.Fermata
	}
	if kind == "lyric-item" {
		// lyrics.py: obj.attrs['text']/['syllabic'], obj.where/obj.verse — events.go
		// (symWhere/symVerse) и score.py:205-211 читают ровно эти четыре ключа.
		s.Attrs["text"] = o.LyricText
		s.Attrs["syllabic"] = o.LyricSyllabic
		s.Attrs["where"] = o.LyricWhere
		s.Attrs["verse"] = o.LyricVerse
	}
	return s
}

// mlChordToChord — конвертирует ml.Chord в dieza.Chord, включая лиги/завязки, найденные
// curves.go (задача 5/9: SlurStart/SlurStop/TieHeads/TieStopHeads) — events() (events.go)
// уже умеет читать их с dieza.Chord (общий код со старым движком).
func mlChordToChord(c *ml.Chord) *Chord {
	heads := make([]*Sym, len(c.Heads))
	for i, h := range c.Heads {
		heads[i] = mlObjToSym(h, "head")
	}
	var syll []*Sym
	for _, sy := range c.Syll {
		syll = append(syll, mlObjToSym(sy, "lyric-item"))
	}
	beamIDs := map[any]bool{}
	for k, v := range c.BeamIDs {
		beamIDs[k] = v
	}
	alters := c.Alters
	if alters == nil {
		alters = map[int]string{}
	}
	return &Chord{
		X: c.X, StemX: c.StemX, Tip: c.Tip, Up: c.Up, Heads: heads,
		Flags: c.Flags, Beams: c.Beams, Stem: c.Stem, Dots: c.Dots,
		Void: c.Void, Whole: c.Whole, Syll: syll, Fermata: c.Fermata, Accent: c.Accent,
		Alters: alters, DotHeads: c.DotHeads, BeamIDs: beamIDs,
		SlurStart: c.SlurStart, SlurStop: c.SlurStop,
		TieHeads: c.TieHeads, TieStopHeads: c.TieStopHeads,
	}
}

// ------------------------------------------------------------------ вспомогательные счётчики

// strCounter — Counter из Python: most_common(1) при равенстве выбирает первый по порядку
// добавления (важно для детерминизма voting-логики).
type strCounter struct {
	order []string
	n     map[string]int
}

func newStrCounter() *strCounter { return &strCounter{n: map[string]int{}} }

func (c *strCounter) add(s string) {
	if _, ok := c.n[s]; !ok {
		c.order = append(c.order, s)
	}
	c.n[s]++
}

func (c *strCounter) top() (string, int) {
	if len(c.order) == 0 {
		return "", 0
	}
	best := c.order[0]
	for _, s := range c.order[1:] {
		if c.n[s] > c.n[best] {
			best = s
		}
	}
	return best, c.n[best]
}

func (c *strCounter) total() int {
	t := 0
	for _, v := range c.n {
		t += v
	}
	return t
}

// mostCommonF — most_common(1)[0][0] для списка дробей: первый по порядку появления
// побеждает при равенстве частот.
func mostCommonF(xs []F) F {
	if len(xs) == 0 {
		return nil
	}
	freq := map[string]int{}
	first := map[string]F{}
	var order []string
	for _, x := range xs {
		k := x.RatString()
		if _, ok := freq[k]; !ok {
			order = append(order, k)
			first[k] = x
		}
		freq[k]++
	}
	best := order[0]
	for _, k := range order[1:] {
		if freq[k] > freq[best] {
			best = k
		}
	}
	return first[best]
}

func medianFloat(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64{}, xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func intIn(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ resolve_ambiguous

// resolveAmbiguous — pipeline.resolve_ambiguous: неоднозначную акциденцию (равноудалённую
// от двух головок) отдаёт головке с самым частым в пьесе альтерированным классом высоты.
func resolveAmbiguous(pages []*PageInfo) {
	type histKey struct{ step, shape string }
	hist := map[histKey]int{}
	type staffKey struct{ page, staff int }
	staffClef := map[staffKey]string{}
	for pi, p := range pages {
		for _, system := range p.Res.Systems {
			clefs := StaffClefs(p, system)
			for k, s := range system {
				staffClef[staffKey{pi, s.ID}] = clefs[k]
				for _, c := range p.Res.Chords[s.ID] {
					for _, h := range c.Heads {
						a, ok := c.Alters[h.ID]
						if !ok || a == "" {
							continue
						}
						step, _ := HeadPitch(h.Pitch, clefs[k])
						hist[histKey{step, a}]++
					}
				}
			}
		}
	}
	for pi, p := range pages {
		for _, amb := range p.Res.Amb {
			best := -1
			var bestPair [2]any
			for _, opt := range amb.Pairs {
				h, ok := opt[1].(*ml.Obj)
				if !ok {
					continue
				}
				clef := staffClef[staffKey{pi, h.Staff}]
				if clef == "" {
					clef = "TREBLE"
				}
				step, _ := HeadPitch(h.Pitch, clef)
				sc := hist[histKey{step, amb.Shape}]
				if best == -1 || sc > best {
					best, bestPair = sc, opt
				}
			}
			if best < 0 {
				continue
			}
			c, ok1 := bestPair[0].(*ml.Chord)
			h, ok2 := bestPair[1].(*ml.Obj)
			if !ok1 || !ok2 {
				continue
			}
			if c.Alters == nil {
				c.Alters = map[int]string{}
			}
			c.Alters[h.ID] = amb.Shape
		}
	}
}

// ------------------------------------------------------------------ build_measures
