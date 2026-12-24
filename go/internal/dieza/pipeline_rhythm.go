package dieza

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"

	"dieza-omr/internal/ml"
)

type repairOpt struct {
	d    F
	cost float64
}

// repairOpts — варианты длительности события с ценой правки (меньше — правдоподобнее).
func repairOpts(evs []*Event, i int) []repairOpt {
	e := evs[i]
	var opts []repairOpt
	has := func(d F) bool {
		for _, o := range opts {
			if o.d.Cmp(d) == 0 {
				return true
			}
		}
		return false
	}
	add := func(d F, c float64) {
		if !has(d) {
			opts = append(opts, repairOpt{d, c})
		}
	}
	add(e.Dur, 0)
	if e.Dur.Cmp(RF(1, 8)) == 0 && len(e.Notes) > 0 {
		prevDotted := i > 0 && evs[i-1].Dur.Cmp(RF(3, 16)) == 0
		c := 1.3
		if prevDotted {
			c = 0.6
		}
		add(RF(1, 16), c)
	}
	if len(e.Notes) == 0 {
		add(RF(0), 1.5)
	}
	if e.Dots > 0 {
		add(rfDiv(rfMul(e.Dur, RF(2)), RF(3)), 1)
	}
	if e.Dur.Cmp(RF(1, 4)) < 0 {
		add(RF(1, 4), 1)
		add(RF(3, 8), 2)
	}
	if e.Dur.Cmp(RF(1, 4)) == 0 {
		add(RF(1, 2), 1.2)
		add(RF(1, 8), 1.5)
		add(RF(3, 8), 1.6)
	}
	if e.Dur.Cmp(RF(1, 2)) == 0 {
		add(RF(1, 4), 1.2)
		add(RF(3, 4), 1.4)
	}
	if e.Dur.Cmp(RF(3, 8)) == 0 {
		add(RF(1, 4), 1)
		add(RF(1, 2), 1.5)
	}
	sort.SliceStable(opts, func(a, b int) bool { return opts[a].cost < opts[b].cost })
	return opts
}

type repairState struct {
	t    F
	cost float64
	path []F
}

// RepairRhythm — pipeline.repair_rhythm: минимальной правкой (снять точку, снять флаг,
// четверть↔половина...) выравнивает сумму длительностей голоса с размером такта.
func RepairRhythm(measures []*Measure) int {
	fixed := 0
	for _, m := range measures {
		M := m.Meter
		if M == nil {
			continue
		}
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			tot := RF(0)
			for _, e := range evs {
				tot = rfAdd(tot, e.Dur)
			}
			if tot.Cmp(M) == 0 {
				continue
			}
			best := []repairState{{RF(0), 0, nil}}
			for i := range evs {
				opts := repairOpts(evs, i)
				var nb []repairState
				find := func(t F) int {
					for j, s := range nb {
						if s.t.Cmp(t) == 0 {
							return j
						}
					}
					return -1
				}
				for _, st := range best {
					for _, o := range opts {
						nt := rfAdd(st.t, o.d)
						if nt.Cmp(M) > 0 {
							continue
						}
						cost := st.cost + o.cost
						if idx := find(nt); idx >= 0 {
							if cost < nb[idx].cost {
								path := append(append([]F{}, st.path...), o.d)
								nb[idx] = repairState{nt, cost, path}
							}
						} else {
							path := append(append([]F{}, st.path...), o.d)
							nb = append(nb, repairState{nt, cost, path})
						}
					}
				}
				best = nb
				if len(best) > 400 {
					sort.SliceStable(best, func(a, b int) bool { return best[a].cost < best[b].cost })
					best = best[:400]
				}
			}
			var final *repairState
			for i := range best {
				if best[i].t.Cmp(M) == 0 {
					final = &best[i]
					break
				}
			}
			if final != nil && final.cost <= 3 {
				var newEvs []*Event
				for i, d := range final.path {
					if d.Sign() == 0 {
						continue
					}
					e := evs[i]
					if d.Cmp(e.Dur) != 0 {
						e.Dur = d
						e.Dots = 0
						fixed++
					}
					newEvs = append(newEvs, e)
				}
				m.Voices[key] = newEvs
			}
		}
	}
	return fixed
}

// ------------------------------------------------------------------ align_rhythm

var alignValues = func() map[string]bool {
	out := map[string]bool{}
	for _, v := range []F{RF(1, 16), RF(1, 8), RF(3, 16), RF(1, 4), RF(3, 8), RF(1, 2), RF(3, 4), RF(1), RF(3, 2)} {
		out[v.RatString()] = true
	}
	return out
}()

func isDottedValue(d F) bool {
	for _, v := range []F{RF(3, 16), RF(3, 8), RF(3, 4), RF(3, 2)} {
		if d.Cmp(v) == 0 {
			return true
		}
	}
	return false
}

func eventSig(evs []*Event) string {
	var b strings.Builder
	for _, e := range evs {
		fmt.Fprintf(&b, "%d|%s|%v;", roundToInt(e.X), e.Dur.RatString(), len(e.Notes) > 0)
	}
	return b.String()
}

type onset struct {
	x float64
	t F
}

func onsets(evs []*Event) []onset {
	t := RF(0)
	out := make([]onset, 0, len(evs))
	for _, e := range evs {
		out = append(out, onset{e.X, t})
		t = rfAdd(t, e.Dur)
	}
	return out
}

// AlignRhythm — pipeline.align_rhythm: ноты, напечатанные на одной вертикали, звучат
// вместе. Голоса, чей такт сходится, задают карту x → начало; несогласный голос получает
// длительности по этой карте, если они — обычные ноты.
func AlignRhythm(measures []*Measure) int {
	tol := 0.8 * ml.IL
	changed := 0
	for _, m := range measures {
		M := m.Meter
		if M == nil {
			continue
		}
		var keys [][2]int
		for k := range m.Voices {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i][0] != keys[j][0] {
				return keys[i][0] < keys[j][0]
			}
			return keys[i][1] < keys[j][1]
		})
		type voiceEntry struct {
			key [2]int
			evs []*Event
		}
		var voices []voiceEntry
		seen := map[string]bool{}
		for _, k := range keys {
			evs := m.Voices[k]
			if len(evs) == 0 {
				continue
			}
			s := eventSig(evs)
			if seen[s] {
				continue
			}
			seen[s] = true
			voices = append(voices, voiceEntry{k, evs})
		}
		if len(voices) < 2 {
			continue
		}

		type col struct {
			x     float64
			cnt   map[string]int
			order []string
			vals  map[string]F
			total int
		}
		var cols []*col
		for _, ve := range voices {
			s := RF(0)
			for _, e := range ve.evs {
				s = rfAdd(s, e.Dur)
			}
			if s.Cmp(M) != 0 {
				continue
			}
			for _, on := range onsets(ve.evs) {
				var found *col
				for _, c := range cols {
					if math.Abs(c.x-on.x) < tol {
						found = c
						break
					}
				}
				if found == nil {
					found = &col{x: on.x, cnt: map[string]int{}, vals: map[string]F{}}
					cols = append(cols, found)
				}
				key := on.t.RatString()
				if _, ok := found.cnt[key]; !ok {
					found.order = append(found.order, key)
					found.vals[key] = on.t
				}
				found.cnt[key]++
				found.total++
			}
		}
		if len(cols) == 0 {
			continue
		}
		type cmapEntry struct {
			x        float64
			t        F
			winCount int
			total    int
		}
		var cmap []cmapEntry
		for _, c := range cols {
			best := c.order[0]
			for _, k := range c.order[1:] {
				if c.cnt[k] > c.cnt[best] {
					best = k
				}
			}
			cmap = append(cmap, cmapEntry{c.x, c.vals[best], c.cnt[best], c.total})
		}
		sort.Slice(cmap, func(i, j int) bool {
			if cmap[i].x != cmap[j].x {
				return cmap[i].x < cmap[j].x
			}
			if cmp := cmap[i].t.Cmp(cmap[j].t); cmp != 0 {
				return cmp < 0
			}
			if cmap[i].winCount != cmap[j].winCount {
				return cmap[i].winCount < cmap[j].winCount
			}
			return cmap[i].total < cmap[j].total
		})
		at := func(x float64) *cmapEntry {
			for i := range cmap {
				if math.Abs(cmap[i].x-x) < tol {
					return &cmap[i]
				}
			}
			return nil
		}

		for _, ve := range voices {
			evs := ve.evs
			on := onsets(evs)
			sSum := RF(0)
			for _, e := range evs {
				sSum = rfAdd(sSum, e.Dur)
			}
			okSum := sSum.Cmp(M) == 0
			bad := false
			for _, o := range on {
				c := at(o.x)
				if c != nil && c.total >= 2 && float64(c.winCount) > float64(c.total)/2 && c.t.Cmp(o.t) != 0 {
					bad = true
					break
				}
			}
			if okSum && !bad {
				continue
			}
			target := make([]F, len(on))
			for i, o := range on {
				c := at(o.x)
				if c != nil && (c.total >= 2 || !okSum) {
					target[i] = c.t
				}
			}
			if target[0] == nil {
				target[0] = RF(0)
			}
			allSet := true
			for _, t := range target {
				if t == nil {
					allSet = false
					break
				}
			}
			if !allSet {
				continue
			}
			var durs []F
			durSum := RF(0)
			valid := true
			for i := range target {
				var b F
				if i+1 < len(target) {
					b = target[i+1]
				} else {
					b = M
				}
				d := rfSub(b, target[i])
				if !alignValues[d.RatString()] {
					valid = false
					break
				}
				durs = append(durs, d)
				durSum = rfAdd(durSum, d)
			}
			if !valid || durSum.Cmp(M) != 0 {
				continue
			}
			n := 0
			for i, d := range durs {
				if d.Cmp(evs[i].Dur) != 0 {
					n++
				}
			}
			if n == 0 || n > 3 {
				continue
			}
			before := eventSig(evs)
			var twins [][]*Event
			for _, k2 := range keys {
				if k2 == ve.key {
					continue
				}
				v2 := m.Voices[k2]
				if len(v2) == 0 {
					continue
				}
				if eventSig(v2) == before {
					twins = append(twins, v2)
				}
			}
			apply := func(lst []*Event) {
				for i, d := range durs {
					e := lst[i]
					if d.Cmp(e.Dur) != 0 {
						e.Dur = d
						e.Base = d
						if isDottedValue(d) {
							e.Dots = 1
						} else {
							e.Dots = 0
						}
					}
				}
			}
			apply(evs)
			for _, t := range twins {
				apply(t)
			}
			changed += n
		}
	}
	return changed
}

var _ = big.NewRat // держим math/big импорт явно использованным (repairState.t и т.п. уже *big.Rat через F)
