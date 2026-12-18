package dieza

import (
	"sort"

	"dieza-omr/internal/ml"
)

// ------------------------------------------------------------------ split_stacked_systems

// loneLines — service._lone_lines: дальнейшие голоса хора напечатаны отдельными строками,
// одна под другой: скрипичные станы, тактовые черты которых не совпадают, — не система
// (станы настоящей системы делят общие тактовые черты).
func loneLines(r *ml.Result, system []*ml.MLStaff) bool {
	if len(system) < 4 {
		return false
	}
	clefs := StaffClefs(&PageInfo{Res: r}, system)
	for _, c := range clefs {
		if c != "TREBLE" {
			return false
		}
	}
	var bars [][]float64
	for _, st := range system {
		var b []float64
		for _, x := range r.Bars[st.ID] {
			if float64(st.Left)+2*ml.IL < x && x < float64(st.Right)-2*ml.IL {
				b = append(b, x)
			}
		}
		if len(b) == 0 {
			return false
		}
		sort.Float64s(b)
		bars = append(bars, b)
	}
	var shared []float64
	for i := 0; i+1 < len(bars); i++ {
		a, b := bars[i], bars[i+1]
		cnt := 0
		for _, x := range a {
			for _, y := range b {
				if absf(x-y) < 1.2*ml.IL {
					cnt++
					break
				}
			}
		}
		shared = append(shared, float64(cnt)/float64(len(a)))
	}
	sort.Float64s(shared)
	return shared[len(shared)/2] < 0.5
}

// SplitStackedSystems — service.split_stacked_systems: у рукописи часто нет скобки или
// тактовой черты, объединяющей станы системы, так что все станы страницы попадают в одну
// «систему». Распевный текст выдаёт системы: он идёт под теми же станами каждой системы
// (под верхним станом хора, напечатанного на трёх станах). Пробелы под станами, с текстом
// или без, повторяются с периодом системы; страница режется на системы этой длины.
func SplitStackedSystems(cls *ml.Grid8, r *ml.Result) bool {
	var out [][]*ml.MLStaff
	changed := false
	lone := map[int]bool{}
	for _, system := range r.Systems {
		n := len(system)
		if loneLines(r, system) {
			for _, st := range system {
				lone[st.ID] = true
				out = append(out, []*ml.MLStaff{st})
			}
			changed = true
			continue
		}
		// печатные партитуры объединяют свои системы (хор с фортепиано — до 7 станов):
		// только «система» выше любой настоящей — стек систем рукописи.
		if n < 8 {
			out = append(out, system)
			continue
		}
		var text []float64
		for i := 0; i+1 < len(system); i++ {
			a, b := system[i], system[i+1]
			xm := float64(a.Left+a.Right) / 2
			y0 := int(a.LineY(4, xm)) + 3
			y1 := int(b.LineY(0, xm)) - 3
			rowStart := maxInt(0, y0)
			rowEnd := minInt(maxInt(y0+1, y1), cls.H)
			colStart := clampI(a.Left, 0, cls.W)
			colEnd := clampI(a.Right, 0, cls.W)
			if rowEnd <= rowStart || colEnd <= colStart {
				text = append(text, 0)
				continue
			}
			nn, c := 0, 0
			for y := rowStart; y < rowEnd; y++ {
				for x := colStart; x < colEnd; x++ {
					nn++
					if cls.At(y, x) == ml.ClassText {
						c++
					}
				}
			}
			text = append(text, float64(c)/float64(nn))
		}
		hi := 0.0
		for _, t := range text {
			if t > hi {
				hi = t
			}
		}
		var pat []bool
		if hi > 0.004 {
			pat = make([]bool, len(text))
			for i, t := range text {
				pat[i] = t > 0.35*hi
			}
		}
		best := -1
		if pat != nil {
			anyT, allT := false, true
			for _, p := range pat {
				if p {
					anyT = true
				} else {
					allT = false
				}
			}
			if anyT && !allT {
				for k := 2; k <= n/2; k++ {
					if n%k != 0 {
						continue
					}
					ok, anyInner := true, false
					for i := range pat {
						if i%k == k-1 {
							continue
						}
						if pat[i] != pat[i%k] {
							ok = false
							break
						}
						if pat[i] {
							anyInner = true
						}
					}
					if ok && anyInner {
						best = k
						break
					}
				}
			}
		}
		if best < 0 {
			out = append(out, system)
			continue
		}
		for g := 0; g < n; g += best {
			end := minInt(g+best, n)
			out = append(out, system[g:end])
		}
		changed = true
	}
	if changed {
		old := r.Sysbars
		oldOf := map[int]int{}
		for si, sy := range r.Systems {
			for _, st := range sy {
				oldOf[st.ID] = si
			}
		}
		sb := map[int][]ml.SysBar{}
		for si, sy := range out {
			for k, st := range sy {
				st.System, st.IndexInSystem = si, k
			}
			if lone[sy[0].ID] {
				var l []ml.SysBar
				for _, x := range r.Bars[sy[0].ID] {
					l = append(l, ml.SysBar{X: x, N: 1})
				}
				sb[si] = l
			} else {
				var l []ml.SysBar
				for _, ob := range old[oldOf[sy[0].ID]] {
					n := minInt(ob.N, len(sy))
					l = append(l, ml.SysBar{X: ob.X, N: n})
				}
				sb[si] = l
			}
		}
		r.Systems = out
		r.Sysbars = sb
	}
	return changed
}

// ------------------------------------------------------------------ join_split_systems

// JoinSplitSystems — service.join_split_systems: система, которую начальная строка не
// объединила (станы хора над фортепиано без общей скобки) — станы стоят близко друг к
// другу, и их тактовые черты совпадают, значит, это одна система.
func JoinSplitSystems(r *ml.Result) bool {
	sy := r.Systems
	if len(sy) < 2 {
		return false
	}
	xm := func(s *ml.MLStaff) float64 { return float64(s.Left+s.Right) / 2 }
	gaps := make([]float64, len(sy)-1)
	for i := 0; i+1 < len(sy); i++ {
		a, b := sy[i], sy[i+1]
		gaps[i] = b[0].LineY(0, xm(b[0])) - a[len(a)-1].LineY(4, xm(a[len(a)-1]))
	}
	big := gaps[0]
	for _, g := range gaps[1:] {
		if g > big {
			big = g
		}
	}
	out := [][]*ml.MLStaff{append([]*ml.MLStaff{}, sy[0]...)}
	changed := false
	for i := 0; i+1 < len(sy); i++ {
		a, b := sy[i], sy[i+1]
		gap := gaps[i]
		var ba, bb []float64
		for _, x := range r.Bars[a[0].ID] {
			if float64(a[0].Left)+2*ml.IL < x && x < float64(a[0].Right)-2*ml.IL {
				ba = append(ba, x)
			}
		}
		for _, x := range r.Bars[b[0].ID] {
			if float64(b[0].Left)+2*ml.IL < x && x < float64(b[0].Right)-2*ml.IL {
				bb = append(bb, x)
			}
		}
		sort.Float64s(ba)
		sort.Float64s(bb)
		same := len(ba) > 0 && len(ba) == len(bb)
		if same {
			for k := range ba {
				if absf(ba[k]-bb[k]) >= 1.2*ml.IL {
					same = false
					break
				}
			}
		}
		same = same && len(a) >= 2 && len(b) >= 2
		if same && gap < 0.7*big && absf(float64(a[0].Left-b[0].Left)) < 2*ml.IL {
			out[len(out)-1] = append(out[len(out)-1], b...)
			changed = true
		} else {
			out = append(out, append([]*ml.MLStaff{}, b...))
		}
	}
	if changed {
		old := r.Sysbars
		oldOf := map[int]int{}
		for _, sy_ := range sy {
			for _, st := range sy_ {
				oldOf[st.ID] = st.System
			}
		}
		sb := map[int][]ml.SysBar{}
		for si, sy_ := range out {
			seen := map[int]bool{}
			for k, st := range sy_ {
				o := oldOf[st.ID]
				if !seen[o] {
					sb[si] = append(sb[si], old[o]...)
					seen[o] = true
				}
				st.System, st.IndexInSystem = si, k
			}
		}
		r.Systems = out
		r.Sysbars = sb
	}
	return changed
}
