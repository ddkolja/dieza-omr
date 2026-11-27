package ml

import "testing"

// TestKeyFitsPicksHigherFitAcrossBothWidths — keysig.py _fits (строка 61-62):
// `if f > out.get(n, (0,0))[0]` сравнивает ДВА РАВНЫХ по единицам float fit (оба в [0,1]).
// Go хранит fit как milli-int (int(f*1000+0.5)) в map[int][2]int, и до фикса сравнивал
// "сырой" f (0..1) прямо с уже сохранённым milli-int (0..1000) — после первого прохода
// (w=0.7*IL) второй проход (w=1.0*IL) почти никогда не мог побить первый результат,
// даже если его fit был выше.
//
// Строим ink ровно по ширине окна w=1.0*IL (значит, у него fit=1.0, идеальное покрытие),
// при этом более узкое окно w=0.7*IL (обрабатывается первым) покрывает ink лишь частично
// и даёт меньший fit. Раскладка n=1, обе ширины дают floor=true (ink полностью совпадает
// со строками окна).
func TestKeyFitsPicksHigherFitAcrossBothWidths(t *testing.T) {
	width := int(1.0*IL) + 1 // <= 1.3*IL, чтобы n=1 не был пропущен
	h := int(8 * IL)
	ink := NewGridB(width, h)
	line0 := 3.0 * IL
	sign := 1 // SHARP: a,b = y-1.3*IL, y+1.3*IL
	y := line0 + float64(keySharps[0])*IL/2
	a, b := y-1.3*IL, y+1.3*IL
	for yy := maxI(0, int(a)); yy < minI(h, int(b)); yy++ {
		for xx := 0; xx < width; xx++ {
			ink.Pix[yy*width+xx] = true
		}
	}
	fits := keyFits(ink, line0, sign, false)
	fw, ok := fits[1]
	if !ok {
		t.Fatalf("keyFits: n=1 отсутствует в результате")
	}
	// width окна w=1.0*IL: int((n-1)*pitch+w)+1 = int(0+1.0*IL)+1 = width (тот же, что и ink).
	wantWidth := int(1.0*IL) + 1
	if fw[1] != wantWidth {
		t.Fatalf("keyFits n=1: width = %d, want %d — должно победить окно w=1.0*IL (fit=1.0), "+
			"а не узкое w=0.7*IL, обработанное первым (баг: f(0..1) сравнивался с prev[0](0..1000))",
			fw[1], wantWidth)
	}
	if fw[0] != 1000 {
		t.Fatalf("keyFits n=1: fit_milli = %d, want 1000 (идеальное покрытие окном w=1.0*IL)", fw[0])
	}
}
