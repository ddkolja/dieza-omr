package dieza

import (
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
)

// var turf for Fraction operations
func rfAdd(a, b F) F     { return new(big.Rat).Add(a, b) }
func rfSub(a, b F) F     { return new(big.Rat).Sub(a, b) }
func rfMul(a, b F) F     { return new(big.Rat).Mul(a, b) }
func rfDiv(a, b F) F     { return new(big.Rat).Quo(a, b) }
func rfInt(r F) int      { return int(ratFloat(r)) }
func rfIsInt(r F) bool   { return r.IsInt() }
func rfIntVal(r F) int64 { return r.Num().Int64() }

// exactFloorDiv — floor(a/b) для a>=0, b>0 (эквивалент Python `int(a/b)` на Fraction,
// т.е. точное усечение рационального без перехода через float64). a/b могут иметь
// числитель/знаменатель за пределами 53-битной мантиссы, где float64-округление сдвигает
// результат на единицу — см. split_measures: idx = int(start/M).
func exactFloorDiv(a, b F) int {
	q := new(big.Rat).Quo(a, b)
	n := new(big.Int).Quo(q.Num(), q.Denom())
	return int(n.Int64())
}

// InferMeters — infer_meters(score.py:268). Размер каждого такта.
func InferMeters(measures []*Measure, hint string) []F {
	n := len(measures)
	if n == 0 {
		return nil
	}
	if hint != "" && len(measures) > 0 {
		sig := parseMeterHint(hint)
		if sig != nil {
			m0 := measures[0]
			if measures[0].pickupState() && len(measures) > 1 {
				m0 = measures[1]
			}
			m0.TimeSig = sig
		}
	}
	fixed := make([]F, n)
	for i, m := range measures {
		if m.TimeSig != nil {
			fixed[i] = RF(int64(m.TimeSig[0]), int64(m.TimeSig[1]))
		}
	}
	sums := make([][]F, n)
	for i, m := range measures {
		for _, evs := range m.Voices {
			has := false
			s := RF(0)
			for _, e := range evs {
				if len(e.Notes) > 0 {
					has = true
				}
				s = rfAdd(s, e.Dur)
			}
			if has {
				sums[i] = append(sums[i], s)
			}
		}
	}
	cands := map[string]F{}
	for _, m := range METERS {
		cands[m.RatString()] = m
	}
	for _, f := range fixed {
		if f != nil {
			cands[f.RatString()] = f
		}
	}
	plausible := map[string]bool{}
	for _, nd := range [][2]int{{2, 2}, {3, 2}, {4, 2}, {2, 4}, {3, 4}, {4, 4}, {5, 4}, {6, 4}, {3, 8}, {5, 8}, {6, 8}, {7, 8}, {9, 8}, {12, 8}} {
		f := RF(int64(nd[0]), int64(nd[1]))
		plausible[f.RatString()] = true // ключ по сокращённой дроби: в Python сравнение по значению
	}
	for _, v := range sums {
		if len(v) >= 2 {
			counts := map[string]int{}
			for _, s := range v {
				counts[s.RatString()]++
			}
			top, topC := "", 0
			for k, c := range counts {
				if c > topC {
					top, topC = k, c
				}
			}
			if float64(topC) >= 0.6*float64(len(v)) && plausible[top] {
				f, _ := new(big.Rat).SetString(top)
				cands[top] = f
			}
		}
	}
	candList := make([]F, 0, len(cands))
	for _, f := range cands {
		candList = append(candList, f)
	}
	sort.Slice(candList, func(i, j int) bool { return candList[i].Cmp(candList[j]) < 0 })
	explicit := false
	for _, f := range fixed {
		if f != nil {
			explicit = true
			break
		}
	}

	content := func(v []F, M F) float64 {
		c := 0.0
		for _, L := range v {
			k := rfDiv(L, M)
			if k.IsInt() && k.Cmp(RF(1)) >= 0 && k.Cmp(RF(4)) <= 0 {
				if k.Cmp(RF(1)) != 0 {
					// 0.4*(k-1) where k integer >1
					c += 0.4 * (ratFloat(k) - 1)
				}
			} else {
				c += 1.0
			}
		}
		return 1.5 * c / float64(len(v))
	}

	cost := func(i int, M F) float64 {
		bias := 0.0
		if fixed[i] != nil && M.Cmp(fixed[i]) != 0 {
			bias = 1.2
		}
		v := sums[i]
		if len(v) == 0 {
			if fixed[i] != nil {
				return bias + 0
			}
			return bias + 0.3
		}
		return bias + content(v, M)
	}

	change := 3.0
	if explicit {
		change = 1.0
	}
	type state struct {
		cost float64
		prev F
	}
	best := make([]map[string]state, n)
	best[0] = map[string]state{}
	for _, M := range candList {
		best[0][M.RatString()] = state{cost(0, M), nil}
	}
	for i := 1; i < n; i++ {
		var prevM F
		var prevS state
		first := true
		for _, M := range candList {
			s := best[i-1][M.RatString()]
			if first || s.cost < prevS.cost {
				prevM, prevS, first = M, s, false
			}
		}
		best[i] = map[string]state{}
		for _, M := range candList {
			stay := best[i-1][M.RatString()]
			var st state
			if prevS.cost+change < stay.cost {
				st = state{prevS.cost + change + cost(i, M), prevM}
			} else {
				st = state{stay.cost + cost(i, M), M}
			}
			best[i][M.RatString()] = st
		}
	}
	var M F
	minCost := 0.0
	first := true
	for _, m := range candList {
		s := best[n-1][m.RatString()]
		if first || s.cost < minCost {
			M, minCost, first = m, s.cost, false
		}
	}
	out := make([]F, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = M
		M = best[i][M.RatString()].prev
	}
	return out
}

func parseMeterHint(hint string) *[2]int {
	hint = strings.TrimSpace(hint)
	switch hint {
	case "C":
		return &[2]int{4, 4}
	case "¢":
		return &[2]int{2, 2}
	}
	re := regexp.MustCompile(`^(\d+(?:\+\d+)*)/(\d+)$`)
	m := re.FindStringSubmatch(hint)
	if m == nil {
		return nil
	}
	sum := 0
	for _, p := range strings.Split(m[1], "+") {
		n := 0
		fmt.Sscanf(p, "%d", &n)
		sum += n
	}
	d := 0
	fmt.Sscanf(m[2], "%d", &d)
	if d == 0 {
		return nil
	}
	return &[2]int{sum, d}
}

// SplitMeasures — split_measures(score.py:336). Разбивка тактов, содержащих k>1
// целый размер, на k отдельных.
func SplitMeasures(measures []*Measure, meters []F) []*Measure {
	var res []*Measure
	var widths []float64
	for _, m := range measures {
		if m.Right > m.Left {
			widths = append(widths, m.Right-m.Left)
		}
	}
	sort.Float64s(widths)
	var wMed float64
	hasMed := false
	if len(widths) >= 6 {
		wMed = widths[len(widths)/2]
		hasMed = true
	}
	for i, m := range measures {
		M := meters[i]
		L := m.Length()
		k := rfDiv(L, M)
		narrow := hasMed && (m.Right-m.Left) < 1.35*wMed
		hasNotes := false
		for _, evs := range m.Voices {
			for _, e := range evs {
				if len(e.Notes) > 0 {
					hasNotes = true
				}
			}
		}
		if narrow || !(k.IsInt() && k.Cmp(RF(1)) > 0) || !hasNotes {
			m.Meter = M
			res = append(res, m)
			continue
		}
		kn := int(k.Num().Int64())
		var parts []*Measure
		for j := 0; j < kn; j++ {
			p := &Measure{
				Sheet: m.Sheet, System: m.System, Left: m.Left, Right: m.Right,
				Voices: map[[2]int][]*Event{},
			}
			p.Fifths = m.Fifths
			p.Meter = M
			p.Clefs = m.Clefs
			if j == 0 {
				p.TimeSig = m.TimeSig
				p.TimeSymbol = m.TimeSymbol
				p.BarLeft = m.BarLeft
				p.EndingStart = m.EndingStart
			}
			p.PianoParts = m.PianoParts
			if j == kn-1 {
				p.BarRight = m.BarRight
				p.EndingStop = m.EndingStop
			}
			p.Dirs = map[int][]Dir{}
			for kk, v := range m.Dirs {
				for _, d := range v {
					if d.X >= m.Left && d.X < m.Right {
						p.Dirs[kk] = append(p.Dirs[kk], d)
					}
				}
			}
			parts = append(parts, p)
		}
		for key, evs := range m.Voices {
			if parts[0].Voices == nil {
				parts[0].Voices = map[[2]int][]*Event{}
			}
			t := RF(0)
			for _, e := range evs {
				remaining := new(big.Rat).Set(e.Dur)
				start := new(big.Rat).Set(t)
				startT := new(big.Rat).Set(t)
				for remaining.Sign() > 0 {
					// idx = int(start / M) (score.py:365) — Python усекает Fraction точно;
					// переход через float64 (ratFloat) мог увести idx на единицу, когда
					// start/M — целое число, но число/знаменатель дроби не укладываются
					// в 53-битную мантиссу float64.
					idx := exactFloorDiv(start, M)
					if idx > kn-1 {
						idx = kn - 1
					}
					roomF := rfSub(rfMul(RF(int64(idx+1)), M), start)
					if roomF.Sign() < 0 {
						roomF = RF(0)
					}
					take := new(big.Rat).Set(remaining)
					if idx < kn-1 && remaining.Cmp(roomF) > 0 {
						take = roomF
					}
					var notes []Note
					for _, n := range e.Notes {
						nn := n
						nn.TieStart = (take.Cmp(remaining) < 0) || n.TieStart
						notes = append(notes, nn)
					}
					piece := &Event{
						X: e.X, Dur: take, Base: take, Notes: notes,
						Fermata: nil, Src: e.Src, Dots: 0,
					}
					piece.Accent = e.Accent && start.Cmp(startT) == 0
					if take.Cmp(remaining) == 0 && hasFermata(e) {
						piece.Fermata = e.Fermata
					}
					if take.Cmp(e.Dur) == 0 {
						piece.Dots = e.Dots
					}
					if start.Cmp(startT) == 0 {
						piece.Lyric = e.Lyric
						piece.Syllabic = e.Syllabic
						piece.Lyrics = e.Lyrics
						piece.LyricWhere = e.LyricWhere
						piece.SlurStart = e.SlurStart
						piece.SlurStop = e.SlurStop
						piece.BeamIDs = e.BeamIDs
						piece.Beams = e.Beams
						piece.ChordKey = e.ChordKey
					}
					if take.Cmp(e.Dur) != 0 {
						piece.Base = nil
					}
					if parts[idx].Voices == nil {
						parts[idx].Voices = map[[2]int][]*Event{}
					}
					parts[idx].Voices[key] = append(parts[idx].Voices[key], piece)
					start = rfAdd(start, take)
					remaining = rfSub(remaining, take)
				}
				t = rfAdd(t, e.Dur)
			}
		}
		res = append(res, parts...)
	}
	return res
}
