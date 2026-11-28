package ml

import (
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferYo(t *testing.T) {
	cases := []struct{ best, yo, want string }{
		{"те", "тё", "тё"},       // потеряли точки
		{"те", "тё -", "тё -"},   // лишний дефис не мешает: сравниваются буквы
		{"те", "", "те"},         // чтения с «ё» не было
		{"те", "то", "те"},       // другая буква — не «ё», не подменяем
		{"тё", "те", "тё"},       // уже с «ё»
		{"сель", "сёль", "сёль"}, // регистр и длина слова
	}
	for _, c := range cases {
		if got := preferYo(c.best, c.yo); got != c.want {
			t.Errorf("preferYo(%q,%q) = %q, ждали %q", c.best, c.yo, got, c.want)
		}
	}
}

// Слог «тё» из «Сосны» (стр. 2, «на у-тё-се»): psm 8 читает его как «те»/«т», psm 7 и 10 — «тё».
// Конвейер обязан сохранить «ё».
func TestOcrOneKeepsYo(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract не установлен")
	}
	tessdata, _ := filepath.Abs("../../../models/tessdata")
	if _, err := os.Stat(filepath.Join(tessdata, "rus.traineddata")); err != nil {
		t.Skip("нет models/tessdata/rus.traineddata")
	}
	t.Setenv("OMR_TESSDATA_DIR", tessdata)
	f, err := os.Open("testdata/syllable-te-yo.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pix := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, _, _, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			pix[y*w+x] = uint8(r >> 8)
		}
	}
	text, _ := ocrOne(pix, w, h, "rus")
	if !strings.ContainsRune(strings.ToLower(text), 'ё') {
		t.Fatalf("ocrOne(тё) = %q, нет «ё»", text)
	}
}
