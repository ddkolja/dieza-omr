package dieza

import (
	"math"

	"dieza-omr/internal/ml"
)

// Перенос из dieza_ml/pipeline.py: header_end, system_key, piece_keys, mark_pickup-подобная логика ключей.

// HeaderEnd — pipeline.header_end: правый край заголовка системы (ключ, тональность, размер).
// Между ним и первым музыкальным объектом ничего нет.
func HeaderEnd(res *ml.Result, system []*ml.MLStaff) float64 {
	hdr := float64(system[0].Left)
	for _, s := range system {
		for _, o := range res.Clefs[s.ID] {
			if o.Cx < float64(s.Left)+6*ml.IL && o.H >= 2*ml.IL {
				hdr = math.Max(hdr, o.X1)
			}
		}
		var objs []*ml.Obj
		objs = append(objs, res.Keys[s.ID]...)
		objs = append(objs, res.Timesig[s.ID]...)
		for _, o := range objs {
			if o.X0 < hdr+2*ml.IL && o.X0 < float64(s.Left)+14*ml.IL {
				hdr = math.Max(hdr, o.X1)
			}
		}
	}
	first, found := 0.0, false
	take := func(x float64) {
		if x > hdr && (!found || x < first) {
			first, found = x, true
		}
	}
	for _, s := range system {
		for _, c := range res.Chords[s.ID] {
			take(c.X)
		}
		for _, r := range res.Rests[s.ID] {
			take(r.Cx)
		}
	}
	if found {
		return first - 0.8*ml.IL
	}
	return float64(system[0].Left) + 6*ml.IL
}

// SystemKey — pipeline.system_key: число знаков при ключе системы (минус — бемоли).
func SystemKey(res *ml.Result, system []*ml.MLStaff, xTo float64) int {
	var counts []int
	for _, s := range system {
		xFrom := float64(s.Left) + 3*ml.IL
		found := false
		for _, c := range res.Clefs[s.ID] {
			if c.Cx < float64(s.Left)+6*ml.IL && c.H >= 2*ml.IL {
				if !found || c.X1 > xFrom {
					xFrom, found = c.X1, true
				}
			}
		}
		n, sum := 0, 0
		for _, k := range res.Keys[s.ID] {
			dy := k.Cy - s.LineY(0, k.Cx)
			if xFrom-0.5*ml.IL <= k.Cx && k.Cx < math.Min(xTo, xFrom+8*ml.IL) && -1*ml.IL <= dy && dy <= 5*ml.IL {
				n++
				sum += k.Sign
			}
		}
		if n == 0 {
			counts = append(counts, 0)
			continue
		}
		sign := 1
		if sum < 0 {
			sign = -1
		}
		counts = append(counts, sign*n)
	}
	if len(counts) == 0 {
		return 0
	}
	// Counter.most_common + max по (число, |значение|): первый по порядку вставки при равенстве
	freq := map[int]int{}
	var order []int
	for _, c := range counts {
		if _, ok := freq[c]; !ok {
			order = append(order, c)
		}
		freq[c]++
	}
	best := order[0]
	for _, v := range order[1:] {
		if freq[v] > freq[best] || (freq[v] == freq[best] && iabs(v) > iabs(best)) {
			best = v
		}
	}
	return best
}

func iabs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// PieceKeys — pipeline.piece_keys: ключ на каждую (страница, система) с непрерывностью:
// смена принимается только если замечена на двух системах подряд. keyHint — подтверждённая тональность.
func PieceKeys(pages []*PageInfo, keyHint *int) map[sysKey]int {
	type kv struct {
		key sysKey
		v   int
	}
	var seq []kv
	for pno, p := range pages {
		for _, system := range p.Res.Systems {
			hx := HeaderEnd(p.Res, system)
			seq = append(seq, kv{sysKey{pno + 1, system[0].System}, SystemKey(p.Res, system, hx)})
		}
	}
	if keyHint != nil && len(seq) > 0 {
		ns := []kv{{seq[0].key, *keyHint}}
		for _, e := range seq[1:] {
			v := e.v
			if v == 0 {
				v = *keyHint
			}
			ns = append(ns, kv{e.key, v})
		}
		seq = ns
	}
	var nonzero []int
	for _, e := range seq {
		if e.v != 0 {
			nonzero = append(nonzero, e.v)
		}
	}
	big := false
	for _, v := range nonzero {
		if iabs(v) >= 2 {
			big = true
		}
	}
	if len(nonzero) > 0 && (float64(len(nonzero)) >= 0.3*float64(len(seq)) || big) {
		first := mostCommon(nonzero)
		prev, havePrev := 0, false
		for i, e := range seq {
			v := e.v
			if v == 0 {
				if havePrev && prev != 0 {
					v = prev
				} else {
					v = first
				}
			}
			seq[i].v = v
			prev, havePrev = v, true
		}
	}
	cur := 0
	if len(seq) > 0 {
		all := make([]int, len(seq))
		for i, e := range seq {
			all[i] = e.v
		}
		cur = mostCommon(all)
	}
	out := map[sysKey]int{}
	for i, e := range seq {
		if e.v != cur && i+1 < len(seq) && e.v == seq[i+1].v {
			cur = e.v
		}
		out[e.key] = cur
	}
	return out
}

// mostCommon — Counter.most_common(1): при равенстве выигрывает первый по порядку появления.
func mostCommon(xs []int) int {
	freq := map[int]int{}
	var order []int
	for _, x := range xs {
		if _, ok := freq[x]; !ok {
			order = append(order, x)
		}
		freq[x]++
	}
	best := order[0]
	for _, v := range order[1:] {
		if freq[v] > freq[best] {
			best = v
		}
	}
	return best
}
