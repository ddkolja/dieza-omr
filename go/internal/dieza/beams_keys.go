package dieza

// Точный перенос detect_key (assemble.py:68) и beam_count (assemble.py:128).

// DetectKey — количество диезов/бемолов в заголовке стана между x_from и x_to.
// Возвращает (fifths, конец заголовка x).
func DetectKey(sheet *Sheet, staff *Staff, xFrom, xTo float64) (fifths int, end int) {
	A := sheet.Binary
	il := staff.Interline((xFrom + xTo) / 2)
	y0 := int(staff.LineY(0, xFrom) - 2.5*il)
	y1 := int(staff.LineY(4, xFrom) + 2.5*il)
	x0, x1 := int(xFrom), int(xTo)
	if float64(x1-x0) < il {
		return 0, x0
	}
	R := A.SubGrid(maxInt(0, y0), y1, x0, x1)
	// erase staff lines: rows where a long horizontal run exists
	for k := 0; k < 5; k++ {
		for xx := 0; xx < R.W; xx++ {
			y := roundInt(staff.LineY(k, float64(x0+xx))) - maxInt(0, y0)
			for yy := y - 3; yy < y+4; yy++ {
				if yy >= 0 && yy < R.H && R.At(yy, xx) {
					up := false
					if yy > 3 {
						up = R.AnyCol(maxInt(0, yy-4), yy-2, xx)
					}
					dn := R.AnyCol(yy+3, yy+5, xx)
					if !(up && dn) {
						R.Pix[yy][xx] = false
					}
				}
			}
		}
	}
	cols := R.ColsAny()
	// split into x-segments
	var segs [][2]int
	xx := 0
	for xx < len(cols) {
		if cols[xx] {
			s := xx
			for xx < len(cols) && cols[xx] {
				xx++
			}
			segs = append(segs, [2]int{s, xx})
		}
		xx++
	}
	sharps, flats := 0, 0
	end = x0
	for _, seg := range segs {
		s, e := seg[0], seg[1]
		w := e - s
		sub := R.SubGrid(0, R.H, s, e)
		rows := []int{}
		for y, anyInk := range sub.RowsAny() {
			if anyInk {
				rows = append(rows, y)
			}
		}
		if len(rows) == 0 {
			continue
		}
		h := rows[len(rows)-1] - rows[0] + 1
		if !(1.8*il <= float64(h) && float64(h) <= 4.2*il && 0.35*il <= float64(w) && float64(w) <= 1.3*il) {
			break
		}
		// sharp: two long vertical strokes; flat: one long stroke on the left
		nstrokes := 0
		for i := 0; i < sub.W; i++ {
			strong := float64(sub.CountCol(0, sub.H, i)) > 0.6*float64(h)
			if strong && (i == 0 || float64(sub.CountCol(0, sub.H, i-1)) <= 0.6*float64(h)) {
				nstrokes++
			}
		}
		if nstrokes >= 2 {
			sharps++
		} else if nstrokes == 1 {
			flats++
		}
		end = x0 + e
	}
	if sharps > 0 && flats == 0 {
		return minInt(sharps, 7), end
	}
	if flats > 0 && sharps == 0 {
		return -minInt(flats, 7), end
	}
	return 0, end
}

// BeamCount — beam_count(assemble.py:128). Число вязок между двумя штилями (s1 левее s2).
// s = (x, tip_y). Проверяет чернила вдоль кончиков штилей.
func BeamCount(sheet *Sheet, s1, s2 [2]float64, up bool) int {
	A := sheet.Binary
	a1, b1 := s1[0], s1[1]
	a2, b2 := s2[0], s2[1]
	x0, x1 := int(a1)+3, int(a2)-3
	if x1-x0 < 6 {
		return 0
	}
	il := sheet.Interline
	n := 0
	for k := 0; k < 3; k++ {
		off := float64(k) * 0.75 * il
		ok, tot := 0, 0
		for x := x0; x < x1; x++ {
			t := (float64(x) - a1) / (a2 - a1)
			y := b1 + t*(b2-b1)
			if up {
				y += off
			} else {
				y -= off
			}
			yi := roundInt(y)
			var cnt int
			if up {
				cnt = A.CountCol(maxInt(0, yi-1), yi+8, x)
			} else {
				cnt = A.CountCol(maxInt(0, yi-4), yi+5, x)
			}
			tot++
			if cnt >= 4 {
				ok++
			}
		}
		if tot > 0 && float64(ok)/float64(tot) > 0.85 {
			n++
		} else {
			break
		}
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
