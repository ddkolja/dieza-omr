package ml

import (
	"math"
	"sort"
)

// mergeDuplicateStems — symbols.py 419-447: один штиль, увиденный дважды, — один аккорд.
func mergeDuplicateStems(res *Result) *Result {
	for sid, lst := range res.Chords {
		sort.SliceStable(lst, func(i, j int) bool {
			xi, xj := 0.0, 0.0
			if lst[i].StemX != nil {
				xi = *lst[i].StemX
			} else {
				xi = lst[i].X
			}
			if lst[j].StemX != nil {
				xj = *lst[j].StemX
			} else {
				xj = lst[j].X
			}
			return xi < xj
		})
		var keep []*Chord
		for _, c := range lst {
			p := (*Chord)(nil)
			if len(keep) > 0 {
				p = keep[len(keep)-1]
			}
			if p != nil && c.StemX != nil && p.StemX != nil && absf(*c.StemX-*p.StemX) < 0.4*IL &&
				c.Up != nil && p.Up != nil && *c.Up == *p.Up &&
				!anyPitchNear(c.Heads, p.Heads) && minCyGap(c.Heads, p.Heads) < 4.5*IL {
				p.Heads = append(p.Heads, c.Heads...)
				p.X = meanObjCx(p.Heads)
				p.Beams = maxI(p.Beams, c.Beams)
				p.Flags = maxI(p.Flags, c.Flags)
				if p.BeamIDs == nil {
					p.BeamIDs = map[int]bool{}
				}
				for k := range c.BeamIDs {
					p.BeamIDs[k] = true
				}
				allVoid := true
				for _, h := range p.Heads {
					if h.Hk == "black" {
						allVoid = false
						break
					}
				}
				p.Void = allVoid && !(p.Beams > 0 || p.Flags > 0)
				continue
			}
			if p != nil && c.StemX != nil && p.StemX != nil && absf(*c.StemX-*p.StemX) < 0.4*IL &&
				absf(c.X-p.X) < 0.5*IL && c.Up != nil && p.Up != nil && *c.Up != *p.Up &&
				((c.Beams > 0 || c.Flags > 0) != (p.Beams > 0 || p.Flags > 0)) &&
				!anyPitchNear(c.Heads, p.Heads) {
				main, other := c, p
				if !(c.Beams > 0 || c.Flags > 0) {
					main, other = p, c
				}
				main.Heads = append(main.Heads, other.Heads...)
				main.X = meanObjCx(main.Heads)
				main.Void = false
				keep[len(keep)-1] = main
				continue
			}
			keep = append(keep, c)
		}
		res.Chords[sid] = keep
	}
	return res
}

// splitSeconds — symbols.py 448-469: голова, касающаяся двух штилей (секунды), — в голос без секунды.
func splitSeconds(res *Result) *Result {
	byStem := map[int]*Chord{}
	for _, lst := range res.Chords {
		for _, c := range lst {
			if c.Stem != nil {
				byStem[*c.Stem] = c
			}
		}
	}
	for _, c := range byStem {
		if len(c.Heads) < 2 {
			continue
		}
		var pairs [][2]*Obj
		for _, a := range c.Heads {
			for _, b := range c.Heads {
				if a != b && absf(a.Pitch-b.Pitch) == 1 {
					pairs = append(pairs, [2]*Obj{a, b})
				}
			}
		}
		if len(pairs) == 0 {
			continue
		}
		var bestGap float64
		var bestH *Obj
		var bestChord *Chord
		seen := map[int]bool{}
		for _, pr := range pairs {
			h := pr[0]
			if seen[h.ID] {
				continue
			}
			seen[h.ID] = true
			for _, d := range byStem {
				if d == c || (d.Up != nil && c.Up != nil && *d.Up == *c.Up) ||
					absf(*d.StemX-h.Cx) > (h.X1-h.X0)/2+0.5*IL {
					continue
				}
				gap := math.Inf(1)
				for _, q := range d.Heads {
					g := absf(q.Cy - h.Cy)
					if g < gap {
						gap = g
					}
				}
				if gap > 1.2*IL || anyPitchNearObj(h, d.Heads) {
					continue
				}
				if bestChord == nil || gap < bestGap {
					bestGap = gap
					bestH = h
					bestChord = d
				}
			}
		}
		if bestH != nil {
			c.Heads = removeObj(c.Heads, bestH)
			bestChord.Heads = append(bestChord.Heads, bestH)
		}
	}
	return res
}

func anyPitchNear(as, bs []*Obj) bool {
	for _, a := range as {
		for _, b := range bs {
			if absf(a.Pitch-b.Pitch) < 1 {
				return true
			}
		}
	}
	return false
}

func anyPitchNearObj(h *Obj, bs []*Obj) bool {
	for _, b := range bs {
		if absf(h.Pitch-b.Pitch) <= 1 {
			return true
		}
	}
	return false
}

func minCyGap(as, bs []*Obj) float64 {
	g := math.Inf(1)
	for _, a := range as {
		for _, b := range bs {
			d := absf(a.Cy - b.Cy)
			if d < g {
				g = d
			}
		}
	}
	return g
}

func removeObj(lst []*Obj, o *Obj) []*Obj {
	for i, x := range lst {
		if x == o {
			return append(lst[:i], lst[i+1:]...)
		}
	}
	return lst
}
