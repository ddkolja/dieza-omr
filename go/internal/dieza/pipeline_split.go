package dieza

import (
	"math"
)

// SplitByX — pipeline.split_by_x: разрезает слитые такты по x, согласованным голосами,
// чья длина — точное кратное доминирующей длине такта.
func SplitByX(measures []*Measure) []*Measure {
	var lens []F
	for _, m := range measures {
		l := m.Length()
		if l.Cmp(RF(1, 2)) >= 0 {
			lens = append(lens, l)
		}
	}
	Mg := mostCommonF(lens)

	var widths []float64
	for _, m := range measures {
		if m.Right > m.Left {
			widths = append(widths, m.Right-m.Left)
		}
	}
	hasMed := len(widths) >= 6
	var wMed float64
	if hasMed {
		wMed = medianFloat(widths)
	}

	var out []*Measure
	var cur F
	for _, m := range measures {
		if m.TimeSig != nil {
			sig := RF(int64(m.TimeSig[0]), int64(m.TimeSig[1]))
			k := rfDiv(m.Length(), sig)
			if k.IsInt() && k.Cmp(RF(1)) >= 0 {
				cur = sig
			}
		}
		M := cur
		if M == nil {
			M = Mg
		}
		narrow := hasMed && (m.Right-m.Left) < 1.35*wMed
		hasNotes := false
		for _, evs := range m.Voices {
			for _, e := range evs {
				if len(e.Notes) > 0 {
					hasNotes = true
				}
			}
		}
		if M == nil || narrow || m.Length().Cmp(rfMul(RF(3, 2), M)) < 0 || !hasNotes {
			out = append(out, m)
			continue
		}
		var cuts [][]float64
		for _, evs := range m.Voices {
			tot := RF(0)
			for _, e := range evs {
				tot = rfAdd(tot, e.Dur)
			}
			if tot.Sign() == 0 {
				continue
			}
			kk := rfDiv(tot, M)
			if !kk.IsInt() || kk.Cmp(RF(2)) < 0 {
				continue
			}
			t := RF(0)
			var xs []float64
			for i := 0; i+1 < len(evs); i++ {
				a, b := evs[i], evs[i+1]
				t = rfAdd(t, a.Dur)
				if rfDiv(t, M).IsInt() {
					xs = append(xs, (a.X+b.X)/2)
				}
			}
			cuts = append(cuts, xs)
		}
		if len(cuts) == 0 {
			var ratios []float64
			for _, evs := range m.Voices {
				if len(evs) == 0 {
					continue
				}
				s := RF(0)
				for _, e := range evs {
					s = rfAdd(s, e.Dur)
				}
				ratios = append(ratios, ratFloat(rfDiv(s, M)))
			}
			kk := 1
			if len(ratios) > 0 {
				kk = int(math.RoundToEven(medianFloat(ratios)))
			}
			if kk < 2 {
				out = append(out, m)
				continue
			}
			for _, evs := range m.Voices {
				if len(evs) < kk {
					continue
				}
				tot := RF(0)
				for _, e := range evs {
					tot = rfAdd(tot, e.Dur)
				}
				scale := RF(1)
				if tot.Sign() != 0 {
					scale = rfDiv(rfMul(RF(int64(kk)), M), tot)
				}
				var bnd []F
				for i := 1; i < kk; i++ {
					bnd = append(bnd, rfMul(RF(int64(i)), M))
				}
				type timeX struct {
					t F
					x float64
				}
				var times []timeX
				t := RF(0)
				for i := 0; i+1 < len(evs); i++ {
					a, b := evs[i], evs[i+1]
					t = rfAdd(t, rfMul(a.Dur, scale))
					times = append(times, timeX{t, (a.X + b.X) / 2})
				}
				if len(times) < kk-1 {
					continue
				}
				var xs []float64
				for _, bb := range bnd {
					bestI := 0
					bestD := math.Abs(ratFloat(rfSub(times[0].t, bb)))
					for i := 1; i < len(times); i++ {
						d := math.Abs(ratFloat(rfSub(times[i].t, bb)))
						if d < bestD {
							bestD, bestI = d, i
						}
					}
					xs = append(xs, times[bestI].x)
				}
				cuts = append(cuts, xs)
			}
			if len(cuts) == 0 {
				out = append(out, m)
				continue
			}
		}
		k := 0
		for _, c := range cuts {
			if len(c) > k {
				k = len(c)
			}
		}
		var cutX []float64
		for i := 0; i < k; i++ {
			var vals []float64
			for _, c := range cuts {
				if len(c) == k {
					vals = append(vals, c[i])
				}
			}
			cutX = append(cutX, medianFloat(vals))
		}
		edges := append([]float64{m.Left}, cutX...)
		edges = append(edges, m.Right)
		for ei := 0; ei+1 < len(edges); ei++ {
			a, b := edges[ei], edges[ei+1]
			n := &Measure{Sheet: m.Sheet, System: m.System, Left: a, Right: b,
				Voices: map[[2]int][]*Event{}, Fifths: m.Fifths, Clefs: m.Clefs, PianoParts: m.PianoParts}
			if a == m.Left {
				n.TimeSig, n.TimeSymbol, n.BarLeft, n.EndingStart = m.TimeSig, m.TimeSymbol, m.BarLeft, m.EndingStart
			}
			if b == m.Right {
				n.BarRight, n.EndingStop = m.BarRight, m.EndingStop
			}
			n.Dirs = map[int][]Dir{}
			for kk_, v := range m.Dirs {
				for _, d := range v {
					if a <= d.X && d.X < b {
						n.Dirs[kk_] = append(n.Dirs[kk_], d)
					}
				}
			}
			for key, evs := range m.Voices {
				var kept []*Event
				for _, e := range evs {
					if a <= e.X && e.X < b {
						kept = append(kept, e)
					}
				}
				n.Voices[key] = kept
			}
			hasNotes2 := false
			for _, evs := range n.Voices {
				for _, e := range evs {
					if len(e.Notes) > 0 {
						hasNotes2 = true
					}
				}
			}
			if hasNotes2 {
				out = append(out, n)
			}
		}
	}
	return out
}

// ------------------------------------------------------------------ mark_pickup / full_measure_rests

// MarkPickup — pipeline.mark_pickup: вступительный такт короче размера, где не менее 2/3
// поющих голосов согласны о его длине, — затакт.
func MarkPickup(measures []*Measure) {
	if len(measures) < 2 {
		return
	}
	m := measures[0]
	if m.Meter == nil || measures[1].Meter == nil {
		return
	}
	var sums []F
	for _, evs := range m.Voices {
		has := false
		for _, e := range evs {
			if len(e.Notes) > 0 {
				has = true
			}
		}
		if !has {
			continue
		}
		s := RF(0)
		for _, e := range evs {
			s = rfAdd(s, e.Dur)
		}
		sums = append(sums, s)
	}
	if len(sums) == 0 {
		return
	}
	// Консенсус, а не единогласие: один голос-выброс (лишняя нота, ложная голова вне стана,
	// ошибка ритма) не должен лишать такт статуса затакта. Нужно, чтобы длину s разделяли
	// не менее 2/3 поющих голосов (и хотя бы два, если голосов больше одного).
	mode, modeN := sums[0], 0
	for _, c := range sums {
		n := 0
		for _, o := range sums {
			if o.Cmp(c) == 0 {
				n++
			}
		}
		if n > modeN || (n == modeN && c.Cmp(mode) < 0) {
			mode, modeN = c, n
		}
	}
	if len(sums) > 1 && modeN < 2 {
		return
	}
	if 3*modeN >= 2*len(sums) && mode.Sign() > 0 && mode.Cmp(m.Meter) < 0 && measures[1].Meter.Cmp(m.Meter) == 0 {
		m.Pickup = true
		m.Meter = mode
	}
}

// FullMeasureRests — pipeline.full_measure_rests: одиночная пауза в такте означает паузу
// на весь такт (whole-rest семантика).
func FullMeasureRests(measures []*Measure) {
	for _, m := range measures {
		for _, evs := range m.Voices {
			if len(evs) == 1 && len(evs[0].Notes) == 0 {
				evs[0].Dur = m.Meter
				evs[0].Base = m.Meter
			}
		}
	}
}

// ------------------------------------------------------------------ repair_rhythm
