package ml

// Перенос keysig.py: чтение ключевых знаков как единой фигуры.

import (
	"sort"
)

var keySharps = []int{0, 3, -1, 2, 5, 1, 4}
var keyFlats = []int{4, 1, 5, 2, 6, 3, 7}

const minFit = 0.3
const pageWeight = 0.5
const minGlyph = 0.3

// span — первая чернильная колонка до первого зазора шире глифа.
func keySpan(profile []int) (int, int, bool) {
	var xs []int
	for i, v := range profile {
		if v > 0 {
			xs = append(xs, i)
		}
	}
	if len(xs) == 0 {
		return 0, 0, false
	}
	last := xs[0]
	for _, x := range xs[1:] {
		if x-last > int(1.6*IL) {
			break
		}
		last = x
	}
	return xs[0], last + 1, true
}

// keyFits — _fits: {count: (fit, width)}.
func keyFits(ink *GridB, line0 float64, sign int, bass bool) map[int][2]int {
	steps := keySharps
	if sign < 0 {
		steps = keyFlats
	}
	width := ink.W
	total := 0
	for _, v := range ink.Pix {
		if v {
			total++
		}
	}
	out := map[int][2]int{}
	for n := 1; n <= 7; n++ {
		if n == 1 && float64(width) > 1.3*IL {
			continue
		}
		for _, wf := range []float64{0.7 * IL, 1.0 * IL} {
			w := int(wf)
			pitch := 0.0
			if n > 1 {
				pitch = (float64(width) - wf) / float64(n-1)
			}
			if n > 1 {
				lo := 0.43 * IL
				if n <= 2 {
					lo = 0.6 * IL
				}
				if !(lo <= pitch && pitch <= 1.6*IL) {
					continue
				}
			}
			box := NewGridB(ink.W, ink.H)
			floorOK := true
			for k := 0; k < n; k++ {
				yshift := 0
				if bass {
					yshift = 2
				}
				y := line0 + float64(steps[k]+yshift)*IL/2
				var a, b float64
				if sign > 0 {
					a, b = y-1.3*IL, y+1.3*IL
				} else {
					a, b = y-1.8*IL, y+0.6*IL
				}
				xa := int(float64(k) * pitch)
				one := NewGridB(ink.W, ink.H)
				for yy := maxI(0, int(a)); yy < maxI(0, int(b)); yy++ {
					for xx := xa; xx <= xa+w; xx++ {
						if yy < ink.H && xx < ink.W {
							one.Pix[yy*ink.W+xx] = true
						}
					}
				}
				overlap := 0
				oneSum := 0
				for i := range ink.Pix {
					if one.Pix[i] {
						oneSum++
						if ink.Pix[i] {
							overlap++
						}
					}
				}
				if float64(overlap) < minGlyph*float64(oneSum)*0.5 {
					floorOK = false
				}
				for i := range box.Pix {
					if one.Pix[i] {
						box.Pix[i] = true
					}
				}
			}
			if floorOK {
				boxSum := 0
				overlap := 0
				for i := range ink.Pix {
					if box.Pix[i] {
						boxSum++
						if ink.Pix[i] {
							overlap++
						}
					}
				}
				f := 2.0 * float64(overlap) / maxf(1, float64(total+boxSum))
				// Python: `if f > out.get(n, (0,0))[0]` сравнивает f с ранее сохранённым f —
				// оба в "сырых" единицах [0,1]. Go хранит fit как int(f*1000+0.5) в out[n][0]
				// (map[int][2]int), поэтому сравнение должно идти в тех же милли-единицах,
				// а не f (0..1) напрямую с prev[0] (0..1000) — иначе второй w почти никогда
				// не побеждал первый.
				curMilli := int(f*1000 + 0.5)
				prevMilli := 0
				if prev, ok := out[n]; ok {
					prevMilli = prev[0]
				}
				// Python: `out.get(n, (0,0))[0]` — отсутствующая запись трактуется как fit=0,
				// поэтому запись с f<=0 никогда не добавляется (как и здесь).
				if curMilli > prevMilli {
					out[n] = [2]int{curMilli, int(float64(n-1)*pitch+wf) + 1} // fit*1000, width
				}
			}
		}
	}
	// пересчёт fit обратно во float (хранили целые тысячные — упростим, вернём [2]int{fit_milli, width})
	return out
}

// readStaffKey — read_staff: (sign, fits, x0, x1) или nil.
func readStaffKey(cls *Grid8, st *MLStaff) (int, map[int][2]int, int, int, bool) {
	left := st.Left
	line0 := st.lineY(0, float64(st.Left))
	top := maxI(0, int(line0-3*IL))
	bot := minI(cls.H, int(st.lineY(4, float64(st.Left))+3*IL))
	off := maxI(0, left-int(IL))
	headX1 := left + int(16*IL)
	if headX1 > cls.W {
		headX1 = cls.W
	}
	// cols: isin(clef).sum(0) >= 0.5*IL
	var cols []int
	for x := off; x < headX1; x++ {
		cnt := 0
		for y := top; y < bot; y++ {
			v := cls.At(y, x)
			if v == ClassClefG || v == ClassClefF {
				cnt++
			}
		}
		if float64(cnt) >= 0.5*IL {
			cols = append(cols, x-off)
		}
	}
	if len(cols) == 0 {
		return 0, nil, 0, 0, false
	}
	var cut []int
	for i := 1; i < len(cols); i++ {
		if cols[i]-cols[i-1] > int(0.6*IL) {
			cut = append(cut, i-1)
		}
	}
	start := 0
	if len(cut) > 0 {
		start = cols[cut[0]]
	} else {
		start = cols[len(cols)-1]
	}
	start++
	// bass: clef_f vs clef_g слева от start
	fCnt, gCnt := 0, 0
	for y := top; y < bot; y++ {
		for x := off; x < off+start; x++ {
			if x >= cls.W {
				break
			}
			v := cls.At(y, x)
			if v == ClassClefF {
				fCnt++
			} else if v == ClassClefG {
				gCnt++
			}
		}
	}
	bass := fCnt > gCnt
	stop := start + int(10*IL)
	// timesig columns
	for x := off + start; x < off+stop && x < cls.W; x++ {
		cnt := 0
		for y := top; y < bot; y++ {
			if cls.At(y, x) == ClassTimesig {
				cnt++
			}
		}
		if float64(cnt) >= 0.5*IL {
			stop = (x - off)
			break
		}
	}
	// zone ink profile
	keyIDs := map[uint8]bool{ClassSharp: true, ClassFlat: true, ClassKeySharp: true, ClassKeyFlat: true}
	var profile []int
	for x := off + start; x < off+stop && x < cls.W; x++ {
		cnt := 0
		for y := top; y < bot; y++ {
			if keyIDs[cls.At(y, x)] {
				cnt++
			}
		}
		profile = append(profile, cnt)
	}
	x0r, x1r, ok := keySpan(profile)
	if !ok {
		return 0, nil, 0, 0, false
	}
	// ink grid = zone[:, x0:x1] isin KEY_IDS
	zoneX0 := off + start + x0r
	zoneX1 := off + start + x1r
	ink := NewGridB(zoneX1-zoneX0, bot-top)
	sharpCnt := 0
	inkTotal := 0
	for y := top; y < bot; y++ {
		for x := zoneX0; x < zoneX1; x++ {
			if x >= cls.W {
				break
			}
			v := cls.At(y, x)
			if keyIDs[v] {
				ink.Pix[(y-top)*ink.W+(x-zoneX0)] = true
				inkTotal++
			}
			if v == ClassSharp || v == ClassKeySharp {
				sharpCnt++
			}
		}
	}
	sign := 1
	if sharpCnt*2 < inkTotal {
		sign = -1
	}
	fits := keyFits(ink, line0-float64(top), sign, bass)
	if len(fits) == 0 {
		return 0, nil, 0, 0, false
	}
	return sign, fits, zoneX0, zoneX1, true
}

// staffRead — результат read_staff для одного стана.
type staffRead struct {
	sign int
	fits map[int][2]int
	x0   int
	x1   int
}

// ReadKeySignatures — keysig.py read_key_signatures: map[staffID] -> (sign, n, x0, x1).
func ReadKeySignatures(cls *Grid8, res *Result) map[int][4]int {
	systems := res.Systems
	var reads []map[int]*staffRead
	for _, system := range systems {
		rd := map[int]*staffRead{}
		for _, st := range system {
			sign, fits, x0, x1, ok := readStaffKey(cls, st)
			if ok {
				rd[st.ID] = &staffRead{sign, fits, x0, x1}
			}
		}
		reads = append(reads, rd)
	}
	// votes per system
	type vote struct{ sign, n int }
	var votes []map[vote]float64
	for _, rd := range reads {
		v := map[vote]float64{}
		for _, r := range rd {
			for n, fw := range r.fits {
				// fits: [2]int{fit_milli, width}
				fit := float64(fw[0]) / 1000.0
				v[vote{r.sign, n}] += fit / float64(len(rd))
			}
		}
		votes = append(votes, v)
	}
	// page votes
	page := map[vote]float64{}
	for _, v := range votes {
		for k, f := range v {
			page[k] += f / float64(len(votes))
		}
	}
	out := map[int][4]int{}
	for i, system := range systems {
		v := votes[i]
		if len(v) == 0 {
			continue
		}
		var bestVote vote
		bestScore := -1.0
		for k, f := range v {
			sc := f + pageWeight*page[k]
			if sc > bestScore {
				bestScore = sc
				bestVote = k
			}
		}
		sign, n := bestVote.sign, bestVote.n
		var shown []*MLStaff
		for _, st := range system {
			if r, ok := reads[i][st.ID]; ok && r.sign == sign {
				if _, has := r.fits[n]; has {
					shown = append(shown, st)
				}
			}
		}
		if len(shown) > 0 {
			var rel []int
			for _, st := range shown {
				rel = append(rel, reads[i][st.ID].x0-st.Left)
			}
			sort.Ints(rel)
			med := rel[len(rel)/2]
			var shown2 []*MLStaff
			for _, st := range shown {
				if absI(reads[i][st.ID].x0-st.Left-med) <= int(2*IL) {
					shown2 = append(shown2, st)
				}
			}
			shown = shown2
		}
		if v[bestVote] < minFit || len(shown) < ternaryI(len(system) == 1, 1, 2) {
			continue
		}
		if n == 1 && (len(system) < 2 || !allClearOfHeads(res, shown, reads[i])) {
			continue
		}
		// span per staff
		type spanT struct{ a, b int }
		span := map[int]spanT{}
		for _, st := range shown {
			r := reads[i][st.ID]
			w := r.fits[n][1]
			span[st.ID] = spanT{r.x0, r.x0 + w}
		}
		var widths []int
		for _, s := range span {
			widths = append(widths, s.b-s.a)
		}
		sort.Ints(widths)
		wid := widths[len(widths)/2]
		for _, st := range system {
			if s, ok := span[st.ID]; ok {
				out[st.ID] = [4]int{sign, n, s.a, s.b}
			} else {
				med := 0
				// медиана относительных x0
				var rels []int
				for _, st2 := range system {
					if r, ok := reads[i][st2.ID]; ok {
						rels = append(rels, r.x0-st2.Left)
					}
				}
				sort.Ints(rels)
				if len(rels) > 0 {
					med = rels[len(rels)/2]
				}
				out[st.ID] = [4]int{sign, n, st.Left + med, st.Left + med + wid}
			}
		}
	}
	return out
}

func allClearOfHeads(res *Result, shown []*MLStaff, reads map[int]*staffRead) bool {
	for _, st := range shown {
		x := reads[st.ID].x1
		for _, c := range res.Chords[st.ID] {
			for _, h := range c.Heads {
				if float64(x) <= h.X0 && h.X0 < float64(x)+1.5*IL {
					return false
				}
			}
		}
	}
	return true
}

func ternaryI(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

// applyKeySignatures — секция symbols.py 584-592: подставить ключевые знаки, убрать акциденции/головы.
func applyKeySignatures(cls *Grid8, res *Result, accs []*Obj) (*Result, []*Obj) {
	reads := ReadKeySignatures(cls, res)
	for sid, r := range reads {
		sign, n, kx0, kx1 := r[0], r[1], r[2], r[3]
		st := staffByID(res.Staves, sid)
		if st == nil {
			continue
		}
		ky := st.lineY(2, float64(kx0))
		w := float64(kx1-kx0) / float64(n)
		res.Keys[sid] = nil
		for i := 0; i < n; i++ {
			o := NewObj("key", float64(int(ky-IL)), float64(int(float64(kx0)+float64(i)*w)), float64(int(ky+IL)), float64(int(float64(kx0)+float64(i+1)*w)))
			o.Sign = sign
			res.Keys[sid] = append(res.Keys[sid], o)
		}
		var kept []*Obj
		for _, a := range accs {
			if float64(kx0)-0.3*IL <= a.Cx && a.Cx <= float64(kx1)+0.3*IL &&
				-2*IL <= a.Acy-st.lineY(0, a.Cx) && a.Acy-st.lineY(0, a.Cx) <= 6*IL {
				continue
			}
			kept = append(kept, a)
		}
		accs = kept
		var keptChords []*Chord
		for _, c := range res.Chords[sid] {
			drop := true
			for _, h := range c.Heads {
				if !(float64(kx0) <= h.Cx && h.Cx <= float64(kx1)) {
					drop = false
					break
				}
			}
			if !drop {
				keptChords = append(keptChords, c)
			}
		}
		res.Chords[sid] = keptChords
	}
	return res, accs
}
