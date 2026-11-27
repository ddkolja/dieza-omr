package dieza

import (
	"strings"
	"testing"
)

// TestDefaultsAndCreditsFontSizeBankersRounding — score.py:420 `round(size_sp*7.0)` —
// Python round() округляет половину к чётному (round-half-to-even), не "вверх".
// size_sp=3.5 -> size_sp*7.0=24.5 -> round-half-to-even даёт 24 (24 чётное), а
// "+0.5"-округление (старая реализация) давало 25.
func TestDefaultsAndCreditsFontSizeBankersRounding(t *testing.T) {
	h := &Header{Lines: []HeaderLine{{Text: "x", Align: "center", SizeSp: 3.5, TopSp: 0}}}
	out := defaultsAndCredits(h, "Score")
	if !strings.Contains(out, `font-size="24"`) {
		t.Fatalf("defaultsAndCredits(size_sp=3.5) = %s, хотел font-size=\"24\" (банковское округление 24.5->24)", out)
	}
}

// TestDefaultsAndCreditsFontSizeFloorBelow8 — минимум кегля 8pt сохраняется.
func TestDefaultsAndCreditsFontSizeFloorBelow8(t *testing.T) {
	h := &Header{Lines: []HeaderLine{{Text: "x", Align: "center", SizeSp: 0.5, TopSp: 0}}}
	out := defaultsAndCredits(h, "Score")
	if !strings.Contains(out, `font-size="8"`) {
		t.Fatalf("defaultsAndCredits(size_sp=0.5) = %s, хотел font-size=\"8\" (пол floor)", out)
	}
}
