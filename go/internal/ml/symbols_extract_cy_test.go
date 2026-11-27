package ml

import "testing"

// TestAccidentalCySharpUsesRelativeWideIndices — symbols.py extract (строки ~511-516):
// у диеза/бекара `wide` — индексы строк ОТНОСИТЕЛЬНО y0 компоненты (reg — локальный вырез),
// cy = y0 + (wide[0]+wide[-1])/2. До фикса Go складывал абсолютные y в wide и затем снова
// прибавлял y0, получая cy далеко за пределами компоненты (почти 2*y0+...).
func TestAccidentalCySharpUsesRelativeWideIndices(t *testing.T) {
	// Компонента диеза: y0=400..y1=440 (абсолютные строки), "широкие" строки на y=410 и y=428
	// (относительные 10 и 28 от y0=400), остальные строки узкие (ниже порога 0.7*maxw).
	c := Component{Y0: 400, X0: 100, Y1: 440, X1: 110, Label: 1}
	w := 200
	alab := make([]int32, w*500)
	am := NewGridB(w, 500)
	for y := c.Y0; y < c.Y1; y++ {
		wcnt := 1 // узкая строка по умолчанию (один столбец чернил)
		if y == 410 || y == 428 {
			wcnt = 8 // широкая строка (вертикальные штрихи диеза шире горизонтальных рисок)
		}
		for i := 0; i < wcnt; i++ {
			x := c.X0 + i
			alab[y*w+x] = int32(c.Label)
			am.Pix[y*w+x] = true
		}
	}
	cy := accidentalCy("SHARP", 400, 440, c, alab, am, w)
	want := 400.0 + float64(10+28)/2 // y0 + (wide[0]+wide[-1])/2, индексы ОТНОСИТЕЛЬНЫ y0
	if cy != want {
		t.Fatalf("accidentalCy() = %v, want %v (cy не должен быть сдвинут на лишний y0)", cy, want)
	}
	// Регрессия: до фикса получалось cy = y0 + (абсолютные 410+428)/2 = 400 + 819 = 1219,
	// что лежит далеко за пределами страницы и ломает nearest_staff/near_head.
	if cy > float64(c.Y1) {
		t.Fatalf("accidentalCy() = %v выходит за пределы компоненты [%v, %v]", cy, c.Y0, c.Y1)
	}
}
