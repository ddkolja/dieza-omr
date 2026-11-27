package dieza

import (
	"sort"

	"dieza-omr/internal/ml"
)

// Перенос из dieza_ml/pipeline.py: staff_clefs, part_maps, part_labels, chordal_staves, two_voice_ratio.
// Словарь res страницы из Python здесь — явная структура PageInfo.

// StaffLabel — подпись голоса слева от стана: идентификатор инструмента и напечатанный текст.
type StaffLabel struct {
	Instrument string
	Text       string
}

// staffLabelsOf — ml.Result.StaffLabels (marks.find_staff_labels, задача 6/9) -> map
// PageInfo.StaffLabels ожидает (StaffLabel{Instrument,Text} на каждый id стана).
func staffLabelsOf(r *ml.Result) map[int]StaffLabel {
	if len(r.StaffLabels) == 0 {
		return nil
	}
	out := make(map[int]StaffLabel, len(r.StaffLabels))
	for id, info := range r.StaffLabels {
		out[id] = StaffLabel{Instrument: info.InstrumentID, Text: info.Text}
	}
	return out
}

// LyricRef — текстовая строка под/над станом: Order0 = номер системы, Key0 = индекс стана
// в системе, Key1 = "below" или "above".
type LyricRef struct {
	Order0 int
	Key0   int
	Key1   string
}

// PageInfo — результат анализа одной страницы, нужный сборке партий.
type PageInfo struct {
	Res         *ml.Result
	StaffLabels map[int]StaffLabel // по ID стана
	Lyrics      []LyricRef
	// HarmonyStaff[id] — над станом с этим ID стоят аккордовые обозначения (<harmony ...>).
	HarmonyStaff map[int]bool
}

// lyricRefsOf — ml.Result.Lyrics (lyrics.AttachLyrics) -> []LyricRef, которые ждут
// StaffClefs (TREBLE8 для тенора) и другой код, читающий p.Lyrics.
func lyricRefsOf(r *ml.Result) []LyricRef {
	if len(r.Lyrics) == 0 {
		return nil
	}
	out := make([]LyricRef, len(r.Lyrics))
	for i, o := range r.Lyrics {
		out[i] = LyricRef{Order0: o.LyricOrderSys, Key0: o.LyricKeyStaff, Key1: o.LyricWhere}
	}
	return out
}

type sysKey struct{ Page, System int }

func (p *PageInfo) label(id int) string {
	if l, ok := p.StaffLabels[id]; ok {
		return l.Instrument
	}
	return ""
}

// StaffClefs — pipeline.staff_clefs: ключ каждого стана системы.
func StaffClefs(p *PageInfo, system []*ml.MLStaff) []string {
	clefs := make([]string, len(system))
	for k, s := range system {
		var best *ml.Obj
		for _, c := range p.Res.Clefs[s.ID] {
			if c.Cx < float64(s.Left)+6*ml.IL && c.H >= 2*ml.IL {
				if best == nil || c.W*c.H > best.W*best.H {
					best = c
				}
			}
		}
		switch {
		case best != nil:
			clefs[k] = best.Kindc
		case k == 0:
			clefs[k] = "TREBLE"
		default:
			clefs[k] = "BASS"
		}
	}
	if len(system) >= 3 {
		b := -1
		for i, c := range clefs {
			if c == "BASS" {
				b = i
				break
			}
		}
		if b >= 2 {
			sung := map[int]bool{}
			for _, o := range p.Lyrics {
				if o.Order0 != system[0].System {
					continue
				}
				if o.Key1 == "below" {
					sung[o.Key0] = true
				}
				if o.Key1 == "above" {
					sung[o.Key0-1] = true
				}
			}
			if clefs[b-1] == "TREBLE" && (sung[b-1] || (len(system) == 4 && b == 3)) {
				clefs[b-1] = "TREBLE8"
			}
		}
	}
	return clefs
}

// PartMapping — результат PartMaps: (страница, система) → индекс партии каждого стана.
type PartMapping struct {
	Maps       map[sysKey][]int
	PianoParts *[2]int // results[0]['_piano_parts']
}

func combinations(n, k int, fn func(comb []int)) {
	comb := make([]int, k)
	var rec func(start, i int)
	rec = func(start, i int) {
		if i == k {
			fn(comb)
			return
		}
		for v := start; v < n; v++ {
			comb[i] = v
			rec(v+1, i+1)
		}
	}
	rec(0, 0)
}

func eqInts(a []int, b ...int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func tail2Eq(comb []int, a, b int) bool {
	n := len(comb)
	return n >= 2 && comb[n-2] == a && comb[n-1] == b
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PartMaps — pipeline.part_maps.
func PartMaps(pages []*PageInfo) *PartMapping {
	type sysInfo struct {
		key sysKey
		cl  []string
	}
	var info []sysInfo
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			cl := StaffClefs(p, system)
			for i, c := range cl {
				if c == "TREBLE8" {
					cl[i] = "TREBLE"
				} else if c == "BASS8" {
					cl[i] = "BASS"
				}
			}
			info = append(info, sysInfo{sysKey{pno + 1, system[0].System}, cl})
		}
	}
	res := &PartMapping{Maps: map[sysKey][]int{}}
	if len(info) == 0 {
		return res
	}
	P := 0
	for _, s := range info {
		if len(s.cl) > P {
			P = len(s.cl)
		}
	}
	var ref []string
	for _, s := range info {
		if len(s.cl) == P {
			ref = s.cl
			break
		}
	}
	labOf := map[sysKey][]string{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			ls := make([]string, len(system))
			for i, s := range system {
				ls[i] = p.label(s.ID)
			}
			labOf[sysKey{pno + 1, system[0].System}] = ls
		}
	}
	var refLab []string
	for _, s := range info {
		ls := labOf[s.key]
		var named []string
		for _, l := range ls {
			if l != "" {
				named = append(named, l)
			}
		}
		uniq := map[string]bool{}
		for _, l := range named {
			uniq[l] = true
		}
		if len(s.cl) == P && len(named) >= P-1 && len(uniq) == len(named) {
			refLab = ls
			break
		}
	}
	pianoish := map[sysKey]bool{}
	sungOf := map[sysKey]bool{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			var nChords, nHeads int
			for _, s := range system {
				for _, c := range p.Res.Chords[s.ID] {
					if len(c.Heads) > 0 {
						nChords++
						nHeads += len(c.Heads)
					}
				}
			}
			dense := nChords > 0 && float64(nHeads)/float64(nChords) >= 1.8
			named := false
			for _, s := range system {
				switch p.label(s.ID) {
				case "piano", "organ", "harp":
					named = true
				}
			}
			mute := true
			for _, o := range p.Lyrics {
				if o.Order0 == system[0].System {
					mute = false
					break
				}
			}
			chordsym := p.HarmonyStaff[system[0].ID]
			k := sysKey{pno + 1, system[0].System}
			pianoish[k] = dense || named || chordsym || (mute && len(system) == 2)
			sungOf[k] = !mute
		}
	}
	pianoOnly := map[sysKey]bool{}
	var sungSys []sysInfo
	for _, s := range info {
		if len(s.cl) == 2 && pianoish[s.key] && !sungOf[s.key] {
			pianoOnly[s.key] = true
		}
		if sungOf[s.key] {
			sungSys = append(sungSys, s)
		}
	}
	Ps := 0
	for _, s := range sungSys {
		if len(s.cl) > Ps {
			Ps = len(s.cl)
		}
	}
	wordsLow, wordsTop, bass, tall := 0, 0, 0, 0
	for _, s := range sungSys {
		if len(s.cl) >= 3 {
			tall++
			if s.cl[len(s.cl)-1] == "BASS" {
				bass++
			}
			for _, o := range pages[s.key.Page-1].Lyrics {
				if o.Order0 == s.key.System {
					if o.Key0 >= len(s.cl)-2 {
						wordsLow++
					} else {
						wordsTop++
					}
				}
			}
		}
	}
	pianoBelow := bass*2 > tall && wordsLow*2 < wordsTop
	separate := len(pianoOnly) > 0 && len(sungSys) > 0 && P <= Ps+1 && !pianoBelow
	if separate {
		for _, s := range sungSys {
			if len(s.cl) == Ps {
				ref = append(append([]string{}, s.cl...), "TREBLE", "BASS")
				break
			}
		}
		P = Ps + 2
		res.PianoParts = &[2]int{P - 2, P - 1}
	} else {
		for _, s := range info {
			if pianoish[s.key] && len(s.cl) == 2 && !sungOf[s.key] {
				for _, l := range labOf[s.key] {
					if l == "piano" || l == "organ" {
						res.PianoParts = &[2]int{P - 2, P - 1}
						break
					}
				}
				if res.PianoParts != nil {
					break
				}
			}
		}
	}
	rng := func(n int) []int {
		o := make([]int, n)
		for i := range o {
			o[i] = i
		}
		return o
	}
	for _, s := range info {
		key, cl := s.key, s.cl
		n := len(cl)
		if separate {
			if pianoOnly[key] {
				res.Maps[key] = []int{P - 2, P - 1}
				continue
			}
			if n == Ps {
				res.Maps[key] = rng(n)
				continue
			}
		}
		if n == P {
			res.Maps[key] = rng(n)
			continue
		}
		labs := labOf[key]
		if refLab != nil && len(labs) > 0 {
			inRef := func(l string) int {
				for i, r := range refLab {
					if r == l {
						return i
					}
				}
				return -1
			}
			ok := true
			uniq := map[string]bool{}
			var idx []int
			for _, l := range labs {
				i := inRef(l)
				if i < 0 {
					ok = false
					break
				}
				idx = append(idx, i)
				uniq[l] = true
			}
			if ok && len(uniq) == n && sort.IntsAreSorted(idx) {
				res.Maps[key] = idx
				continue
			}
		}
		span := P
		if separate && n <= Ps {
			span = Ps
		}
		var best []int
		bestSc, bestSum := -1<<30, -1<<30
		combinations(span, n, func(comb []int) {
			sc := 0
			for i, p := range comb {
				if p < len(ref) && ref[p] == cl[i] {
					sc += 2
				}
			}
			sc += b2i(comb[0] == 0) + b2i(comb[n-1] == P-1)
			sc += 3 * b2i(n >= 3 && tail2Eq(comb, P-2, P-1))
			sc += 5 * b2i(n == 2 && P >= 3 && (pianoish[key] || (pianoBelow && cl[0] == "TREBLE" && cl[1] == "BASS")) && eqInts(comb, P-2, P-1))
			sc += 5 * b2i(n == 2 && P >= 4 && sungOf[key] && !pianoish[key] && eqInts(comb, 0, 1))
			sum := 0
			for _, v := range comb {
				sum += v
			}
			if best == nil || sc > bestSc || (sc == bestSc && sum > bestSum) {
				best = append([]int{}, comb...)
				bestSc, bestSum = sc, sum
			}
		})
		res.Maps[key] = best
	}
	return res
}

func (m *PartMapping) kmap(pno int, system []*ml.MLStaff) []int {
	if km := m.Maps[sysKey{pno, system[0].System}]; len(km) > 0 {
		return km
	}
	o := make([]int, len(system))
	for i := range o {
		o[i] = i
	}
	return o
}

// PartLabel — часть: идентификатор инструмента и напечатанный текст.
type PartLabel struct {
	Instrument string
	Text       string
}

var voiceSet = map[string]bool{"soprano": true, "mezzo": true, "alto": true, "tenor": true, "baritone": true,
	"bass": true, "basso_profundo": true, "solo_voice": true, "piano": true, "organ": true, "harmonium": true, "harpsichord": true}

var voiceOrder = map[string]int{"soprano": 1, "mezzo": 2, "alto": 3, "tenor": 4, "baritone": 5, "bass": 6, "basso_profundo": 7}

// PartLabels — pipeline.part_labels: индекс партии → подпись, голосованием по всем системам.
func PartLabels(pages []*PageInfo, maps *PartMapping) map[int]PartLabel {
	type counter struct {
		order []string
		n     map[string]int
	}
	votes := map[int]*counter{}
	text := map[[2]any]string{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			km := maps.kmap(pno+1, system)
			for i, s := range system {
				l, ok := p.StaffLabels[s.ID]
				if !ok {
					continue
				}
				k := km[i]
				c := votes[k]
				if c == nil {
					c = &counter{n: map[string]int{}}
					votes[k] = c
				}
				if _, seen := c.n[l.Instrument]; !seen {
					c.order = append(c.order, l.Instrument)
				}
				c.n[l.Instrument]++
				tk := [2]any{k, l.Instrument}
				if _, has := text[tk]; !has {
					text[tk] = l.Text
				}
			}
		}
	}
	out := map[int]PartLabel{}
	for k, c := range votes {
		best := c.order[0]
		for _, in := range c.order {
			if c.n[in] > c.n[best] {
				best = in
			}
		}
		out[k] = PartLabel{best, text[[2]any{k, best}]}
	}
	sung := false
	for _, p := range pages {
		if len(p.Lyrics) > 0 {
			sung = true
		}
	}
	if sung {
		for k, v := range out {
			if !voiceSet[v.Instrument] {
				delete(out, k)
			}
		}
	}
	keys := make([]int, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	last := 0
	for _, k := range keys {
		o, ok := voiceOrder[out[k].Instrument]
		if !ok {
			continue
		}
		if o <= last {
			delete(out, k)
			continue
		}
		last = o
	}
	return out
}

// ChordalStaves — pipeline.chordal_staves: партии, где штили в основном несут три ноты и больше.
func ChordalStaves(pages []*PageInfo, maps *PartMapping) []int {
	tot, big := map[int]int{}, map[int]int{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			km := maps.kmap(pno+1, system)
			for i, s := range system {
				k := km[i]
				for _, c := range p.Res.Chords[s.ID] {
					if c.Up == nil {
						continue
					}
					tot[k]++
					if len(c.Heads) >= 3 {
						big[k]++
					}
				}
			}
		}
	}
	var out []int
	for k, t := range tot {
		if t >= 8 && float64(big[k])/float64(t) >= 0.3 {
			out = append(out, k)
		}
	}
	sort.Ints(out)
	return out
}

// TwoVoiceRatio — pipeline.two_voice_ratio: доля штилевых аккордов с партнёром противоположного штиля.
func TwoVoiceRatio(pages []*PageInfo, maps *PartMapping) map[int]float64 {
	tot, pair, multi := map[int]int{}, map[int]int{}, map[int]int{}
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			km := maps.kmap(pno+1, system)
			for i, s := range system {
				k := km[i]
				var cs []*ml.Chord
				for _, c := range p.Res.Chords[s.ID] {
					if c.Up != nil {
						cs = append(cs, c)
					}
				}
				for _, c := range cs {
					tot[k]++
					if len(c.Heads) >= 2 {
						multi[k]++
					}
					for _, o := range cs {
						if *o.Up != *c.Up && abs64(o.X-c.X) < 1.3*ml.IL {
							pair[k]++
							break
						}
					}
				}
			}
		}
	}
	out := map[int]float64{}
	for k, t := range tot {
		a := float64(pair[k]) / float64(t)
		b := float64(multi[k]) / float64(t) / 3
		if b > a {
			a = b
		}
		out[k] = a
	}
	return out
}

func abs64(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
