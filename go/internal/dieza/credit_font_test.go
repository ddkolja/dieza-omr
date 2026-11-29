package dieza

import "testing"

// Размеры рамок строк «Сосны» (в интерлайнах): заголовок 3.3 (без выносных), авторы 2.4.
// Ожидание — кегль печати: 18.9 и 9.45 пт (округление до целого).
func TestCreditFontPt(t *testing.T) {
	t.Setenv("OMR_CREDIT_FONT_SCALE", "")
	if got := creditFontPt("Сосна", 3.3, true); got < 18 || got > 20 {
		t.Errorf("заголовок: %d пт, ждали 18–20", got)
	}
	if got := creditFontPt("Музыка С. Танеев", 2.4, false); got < 9 || got > 11 {
		t.Errorf("композитор: %d пт, ждали 9–11", got)
	}
}

func TestCreditFontScale(t *testing.T) {
	t.Setenv("OMR_CREDIT_FONT_SCALE", "0.5")
	if got := creditFontPt("Текст М. Лермонтов", 2.4, false); got != 5 && got != 6 {
		t.Errorf("при масштабе 0.5 ждали 5–6 пт (нижний предел 6), получили %d", got)
	}
	t.Setenv("OMR_CREDIT_FONT_SCALE", "мусор")
	if got := creditFontPt("Сосна", 3.3, true); got < 18 {
		t.Errorf("некорректный масштаб должен игнорироваться, получили %d", got)
	}
}

// «Ныне отпущаеши»: жирный заголовок с выносными (рамка 4.1 интерлайна, заглавная Н = 64 px при 300 dpi, интерлайн
// 20.74 px) и жирная строка композитора (≈2.3 интерлайна). Раньше выходило 16 и 9 пт — владелец: «мелко».
func TestCreditFontPtBoldWithDescenders(t *testing.T) {
	t.Setenv("OMR_CREDIT_FONT_SCALE", "")
	if got := creditFontPt("Ныне отпущаеши", 4.1, true); got < 18 || got > 20 {
		t.Errorf("заголовок: %d пт, ждали 18–20 (было 16)", got)
	}
	if got := creditFontPt("муз. П. Чеснокова - Ор. 44, № 4", 2.3, true); got < 10 || got > 11 {
		t.Errorf("композитор: %d пт, ждали 10–11 (было 9)", got)
	}
}
