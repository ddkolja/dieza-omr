package ml

// restoreFlaggedStems возвращает полную длину штилям, часть которых модель разметила как флажок.
// Флажок восьмой прижат к штилю, и модель может закрасить им до половины штиля; остаток короче
// 1,5 интерлайна отбрасывается, а восьмая превращается в четверть без штиля. Короткий обломок
// продлевается по пикселям флажка в своих же столбцах. Штили обычной длины не меняются.
func restoreFlaggedStems(cls *Grid8, comps []Component) []Component {
	minLen := 1.5 * IL
	isStem := func(c Component) bool {
		return float64(c.Y1-c.Y0) >= minLen && float64(c.X1-c.X0) <= 0.5*IL
	}
	out := make([]Component, len(comps))
	copy(out, comps)
	for i, c := range comps {
		if isStem(c) || float64(c.Y1-c.Y0) < 0.3*IL || float64(c.X1-c.X0) > 0.5*IL {
			continue
		}
		// Обломок рядом с целым штилем — часть этого же штиля, второй не нужен.
		duplicate := false
		for _, t := range comps {
			if isStem(t) && c.X0 <= t.X1+2 && t.X0 <= c.X1+2 &&
				float64(c.Y0-t.Y1) < IL && float64(t.Y0-c.Y1) < IL {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		out[i].Y0 = flagEnd(cls, c, c.Y0, -1)
		out[i].Y1 = flagEnd(cls, c, c.Y1-1, 1) + 1
	}
	return out
}

// flagEnd идёт от края обломка y в сторону dir и возвращает последний ряд флажка в столбцах штиля
// (или сам y, если флажка там нет). Просвет до четырёх рядов — пересечение с линией стана.
func flagEnd(cls *Grid8, c Component, y, dir int) int {
	const maxGap = 4
	last := y
	for yy := y + dir; yy >= 0 && yy < cls.H; yy += dir {
		for x := maxI(0, c.X0-1); x < minI(cls.W, c.X1+1); x++ {
			if cls.At(yy, x) == ClassFlag {
				last = yy
				break
			}
		}
		if absI(yy-last) > maxGap {
			break
		}
	}
	return last
}
