package ml

import (
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func lyricObj(text, lang string, verse int, x float64) *Obj {
	o := NewObj("lyric-item", 0, 0, 0, 0)
	o.LyricText = text
	o.LyricLang = lang
	o.LyricWhere, o.LyricVerse, o.LyricKeyStaff = "below", verse, 0
	o.LyricOrderSys, o.LyricOrderX = 0, x
	return o
}

// Строки на разных языках обрабатываются каждая по своему языку: правило английского «I»
// действует только в английской строке, латинская и русская строки его не получают.
func TestFinalizeSyllabicPerLineLanguage(t *testing.T) {
	t.Setenv("OMR_LEX_DIR", "")
	en := lyricObj("i", "eng", 1, 0)
	la := lyricObj("i", "lat", 2, 0)
	ru := lyricObj("и", "rus", 3, 0)
	// нужен хотя бы один слог в каждой строке, чтобы строки были независимыми
	res := &Result{Lyrics: []*Obj{en, la, ru}}
	FinalizeSyllabic([]*Result{res})
	if en.LyricText != "I" {
		t.Errorf("английская строка: %q, хотел \"I\"", en.LyricText)
	}
	if la.LyricText != "i" {
		t.Errorf("латинская строка изменена: %q", la.LyricText)
	}
	if ru.LyricText != "и" {
		t.Errorf("русская строка изменена: %q", ru.LyricText)
	}
}

func TestDominantLang(t *testing.T) {
	if got := dominantLang(map[string]int{"rus": 30, "lat": 12}, "x"); got != "rus" {
		t.Errorf("got %q", got)
	}
	if got := dominantLang(nil, "fallback"); got != "fallback" {
		t.Errorf("got %q", got)
	}
	// ничья решается детерминированно (по имени), а не порядком обхода map
	for i := 0; i < 20; i++ {
		if got := dominantLang(map[string]int{"rus": 5, "lat": 5}, ""); got != "lat" {
			t.Fatalf("недетерминированная ничья: %q", got)
		}
	}
}

// Короткая строка (меньше трёх слогов) не проверяется — наследует письменность и язык прогона,
// Tesseract не вызывается (gray = nil безопасен).
func TestDecideLineLangShortLineInheritsRun(t *testing.T) {
	lang := &LangState{ScriptLang: map[string]string{"cyr": "chu"}}
	v := decideLineLang(nil, &textLine{}, make([]lineBox, 2), lang, "cyr")
	if v.Script != "cyr" || v.Lang != "chu" {
		t.Fatalf("got %+v", v)
	}
	lang = &LangState{}
	v = decideLineLang(nil, &textLine{}, nil, lang, "lat")
	if v.Script != "lat" || v.Lang != "lat" {
		t.Fatalf("без памяти ожидался язык по умолчанию письменности: %+v", v)
	}
}

func TestBestLangOfPicksDictionaryLanguage(t *testing.T) {
	if len(Top("deu", 10000)) == 0 || len(Top("eng", 10000)) == 0 {
		t.Skip("нет словарей deu/eng (OMR_LEX_DIR)")
	}
	lg, frac, second := bestLangOf([]string{"und", "nicht", "der", "ist", "das"}, "lat")
	if lg != "deu" || frac <= second {
		t.Fatalf("got %q frac=%.2f second=%.2f", lg, frac, second)
	}
}

type fixtureSyl struct {
	x0, x1, y0, y1 float64
	dash           bool // дефис между этим слогом и следующим
}

func fixtureLine(syl []fixtureSyl) *textLine {
	L := &textLine{Ya: syl[0].y0, Yb: syl[0].y1}
	for i, s := range syl {
		if s.y0 < L.Ya {
			L.Ya = s.y0
		}
		if s.y1 > L.Yb {
			L.Yb = s.y1
		}
		L.Words = append(L.Words, textWord{X0: s.x0, X1: s.x1, Y0: s.y0, Y1: s.y1})
		if s.dash && i+1 < len(syl) {
			mid := (s.x1 + syl[i+1].x0) / 2
			L.Dashes = append(L.Dashes, textWord{X0: mid - 4, X1: mid + 4, Y0: s.y1 - 8, Y1: s.y1 - 6})
		}
	}
	L.Top, L.Bot, L.Cy = L.Ya, L.Yb, (L.Ya+L.Yb)/2
	return L
}

func loadFixtureGray(t *testing.T, name string) *Grid8 {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	g := NewGrid8(b.Dx(), b.Dy())
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			r, gg, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			g.Pix[y*g.W+x] = uint8((299*r + 587*gg + 114*bl) / 1000 >> 8)
		}
	}
	return g
}

// Две строки над нотами на разных письменностях: русская и латинская. Прогон начался с
// кириллицы; латинская строка должна уйти на латинскую модель, а русская остаться на русской.
// Нужны tesseract и каталоги моделей (models/tessdata, models/lex в корне репозитория).
func TestDecideLineLangMixedScripts(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("нет tesseract")
	}
	root, _ := filepath.Abs(filepath.Join("..", "..", "..", "models"))
	if _, err := os.Stat(filepath.Join(root, "tessdata", "rus.traineddata")); err != nil {
		t.Skip("нет models/tessdata")
	}
	t.Setenv("OMR_LEX_DIR", root)
	t.Setenv("OMR_TESSDATA_DIR", filepath.Join(root, "tessdata"))

	gray := loadFixtureGray(t, "lyrics_bilingual.png")
	ru := fixtureLine([]fixtureSyl{{30, 74, 57, 77, true}, {100, 131, 63, 77, true}, {157, 188, 63, 81, false},
		{234, 265, 63, 77, true}, {291, 326, 63, 77, true}, {352, 398, 57, 83, false}, {444, 487, 63, 77, false},
		{533, 565, 57, 77, true}, {591, 625, 63, 77, false}})
	la := fixtureLine([]fixtureSyl{{30, 75, 147, 167, true}, {101, 149, 149, 167, false}, {195, 232, 147, 167, true},
		{258, 290, 146, 167, true}, {316, 358, 153, 167, false}, {404, 439, 147, 167, true}, {465, 492, 153, 167, false},
		{538, 569, 147, 167, true}, {594, 624, 146, 167, true}, {650, 688, 146, 167, false}})

	lang := &LangState{Script: "cyr", Detected: "rus", ScriptLang: map[string]string{"cyr": "rus"}}
	vr := decideLineLang(gray, ru, lineBoxesOf(gray, ru), lang, "cyr")
	if vr.Script != "cyr" || vr.Lang != "rus" {
		t.Errorf("русская строка: %+v", vr)
	}
	vl := decideLineLang(gray, la, lineBoxesOf(gray, la), lang, "cyr")
	if vl.Script != "lat" {
		t.Errorf("латинская строка осталась на %q (%s)", vl.Script, vl.Note)
	}
	if LyricLangs[vl.Lang][1] != "lat" {
		t.Errorf("язык латинской строки %q не латинской письменности", vl.Lang)
	}
	if lang.ScriptLang["cyr"] != "rus" {
		t.Errorf("память кириллицы испорчена: %v", lang.ScriptLang)
	}
}
