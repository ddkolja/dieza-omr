package ml

import "math"

// FindAccents находит знак акцента «>» над станом и ставит Chord.Accent ближайшему по x аккорду.
//
// Знак — отдельная малая компонента ≈ 1–1.5 интервала шириной и ≈ 0.5–0.8 высотой, раскрытая влево:
// на левом краю её высота максимальна, к правому острию сходится в точку. Этим она отличается от
// вилок (шире 3 интервалов), лиг (пологие дуги), точек и штрихов (почти квадрат).
func FindAccents(gray *Grid8, res *Result) {
	for _, system := range res.Systems {
		for _, st := range system {
			chords := res.Chords[st.ID]
			if len(chords) == 0 {
				continue
			}
			xm := float64(st.Left+st.Right) / 2
			ya := int(st.LineY(0, xm) - 2.7*IL)
			yb := int(st.LineY(0, xm) - 0.25*IL)
			ya, yb = maxI(0, ya), minI(gray.H, yb)
			if yb-ya < ILI {
				continue
			}
			sub := grayBelowThreshold(gray, ya, yb, 128)
			cs, lab := Components(sub)
			for _, c := range cs {
				if !isAccentShape(sub, lab, c) {
					continue
				}
				if overlapsText(res, float64(c.X0), float64(c.X1), float64(c.Y0+ya), float64(c.Y1+ya)) {
					continue // буква или запятая слога, а не знак
				}
				cx := float64(c.X0+c.X1) / 2
				var best *Chord
				bestD := 1.0 * IL
				for _, ch := range chords {
					if len(ch.Heads) == 0 {
						continue
					}
					d := math.Abs(ch.X - cx)
					// при равенстве x (два голоса на одном стане) акцент — верхнему голосу
					if d < bestD-1 || (d <= bestD+1 && best != nil && topCY(ch) < topCY(best)) {
						best, bestD = ch, d
					}
				}
				if best != nil {
					best.Accent = true
				}
			}
		}
	}
}

func topCY(c *Chord) float64 {
	top := math.MaxFloat64
	for _, h := range c.Heads {
		if h.Cy < top {
			top = h.Cy
		}
	}
	return top
}

// isAccentShape — форма «>» (см. FindAccents).
func isAccentShape(sub *GridB, lab []int32, c Component) bool {
	w, h := float64(c.X1-c.X0), float64(c.Y1-c.Y0)
	if w < 0.7*IL || w > 2.0*IL || h < 0.4*IL || h > 1.0*IL || w/h < 1.3 || w/h > 3.0 {
		return false
	}
	m := subLabelMask(lab, sub.W, c)
	if meanB(m) > 0.6 { // сплошное пятно, а не два штриха
		return false
	}
	ww, hh := c.X1-c.X0, c.Y1-c.Y0
	third := maxI(1, ww/3)
	colH := func(x0, x1 int) int {
		top, bot := hh, -1
		for y := 0; y < hh; y++ {
			for x := x0; x < x1 && x < ww; x++ {
				if m.Pix[y*ww+x] {
					if y < top {
						top = y
					}
					if y > bot {
						bot = y
					}
				}
			}
		}
		if bot < 0 {
			return 0
		}
		return bot - top + 1
	}
	left, right := colH(0, third), colH(ww-third, ww)
	return left >= 3 && float64(left) >= 1.6*float64(right)
}

// overlapsText — рамка пересекает прочитанное слово текста (слог под нотами, слово темпа).
func overlapsText(res *Result, x0, x1, y0, y1 float64) bool {
	const pad = 3
	for _, b := range res.TextBoxes {
		if x0 < b[1]+pad && x1 > b[0]-pad && y0 < b[3]+pad && y1 > b[2]-pad {
			return true
		}
	}
	return false
}
