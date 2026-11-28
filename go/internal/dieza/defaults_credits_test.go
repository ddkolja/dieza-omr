package dieza

import (
	"strings"
	"testing"
)

// Кегль шапки считается по высоте рамки строки (creditFontPt), а не прежним size_sp*7:
// владелец (28.11) счёл авторов слишком крупными (17 пт против 9.45 в печати).
// Строка «x» без выносных элементов: 3.5 / 0.7 * 4.0 = 20 пт.
func TestDefaultsAndCreditsFontSize(t *testing.T) {
	t.Setenv("OMR_CREDIT_FONT_SCALE", "")
	h := &Header{Lines: []HeaderLine{{Text: "x", Align: "center", SizeSp: 3.5, TopSp: 0}}}
	out := defaultsAndCredits(h, "Score")
	if !strings.Contains(out, `font-size="20"`) {
		t.Fatalf("defaultsAndCredits(size_sp=3.5) = %s, хотел font-size=\"20\"", out)
	}
}

// Минимальный кегль шапки — 6 пт.
func TestDefaultsAndCreditsFontSizeFloor(t *testing.T) {
	t.Setenv("OMR_CREDIT_FONT_SCALE", "")
	h := &Header{Lines: []HeaderLine{{Text: "x", Align: "center", SizeSp: 0.5, TopSp: 0}}}
	out := defaultsAndCredits(h, "Score")
	if !strings.Contains(out, `font-size="6"`) {
		t.Fatalf("defaultsAndCredits(size_sp=0.5) = %s, хотел font-size=\"6\" (пол)", out)
	}
}
