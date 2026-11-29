package ml

import (
	"image"
	"image/png"
	"os"
	"testing"
)

// drawStroke — линия толщиной 2 px между (x0,y0) и (x1,y1) на бинарной маске.
func drawStroke(g *GridB, x0, y0, x1, y1 int) {
	n := maxI(absI(x1-x0), absI(y1-y0))
	for i := 0; i <= n; i++ {
		x := x0 + (x1-x0)*i/maxI(1, n)
		y := y0 + (y1-y0)*i/maxI(1, n)
		for dy := 0; dy < 2; dy++ {
			if y+dy >= 0 && y+dy < g.H && x >= 0 && x < g.W {
				g.Pix[(y+dy)*g.W+x] = true
			}
		}
	}
}

func accentComponent(t *testing.T, draw func(g *GridB)) bool {
	t.Helper()
	g := NewGridB(60, 40)
	draw(g)
	cs, lab := Components(g)
	if len(cs) != 1 {
		t.Fatalf("ожидали одну компоненту, получили %d", len(cs))
	}
	return isAccentShape(g, lab, cs[0])
}

func TestIsAccentShape(t *testing.T) {
	// «>»: два штриха сходятся к правому острию (1.6 интервала шириной, 0.8 высотой, как на листе)
	if !accentComponent(t, func(g *GridB) {
		drawStroke(g, 10, 10, 41, 18)
		drawStroke(g, 10, 26, 41, 18)
	}) {
		t.Fatal("«>» не распознан как акцент")
	}
	// «<»: раскрыт вправо (обычный клин crescendo в миниатюре) — не акцент
	if accentComponent(t, func(g *GridB) {
		drawStroke(g, 10, 18, 41, 10)
		drawStroke(g, 10, 18, 41, 26)
	}) {
		t.Fatal("«<» принят за акцент")
	}
	// горизонтальная черта (остаток линии, тире) — не акцент
	if accentComponent(t, func(g *GridB) { drawStroke(g, 10, 18, 41, 18) }) {
		t.Fatal("черта принята за акцент")
	}
	// сплошное пятно
	if accentComponent(t, func(g *GridB) {
		for y := 12; y < 26; y++ {
			for x := 10; x < 40; x++ {
				g.Pix[y*g.W+x] = true
			}
		}
	}) {
		t.Fatal("пятно принято за акцент")
	}
}

func TestOverlapsTextRejectsLyricLetters(t *testing.T) {
	res := &Result{TextBoxes: [][4]float64{{100, 160, 50, 80}}}
	if !overlapsText(res, 120, 148, 60, 79) {
		t.Fatal("знак внутри рамки слова должен считаться буквой")
	}
	if overlapsText(res, 300, 330, 60, 79) {
		t.Fatal("знак вдали от текста не должен отбрасываться")
	}
}

func loadTestGray(t *testing.T, name string) (*Grid8, int, int) {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	const m = 5
	g := NewGrid8(b.Dx()+2*m, b.Dy()+2*m)
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, _, _, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			g.Pix[(y+m)*g.W+x+m] = uint8(r >> 8)
		}
	}
	return g, b.Dx(), b.Dy()
}

var _ image.Image // image нужен только png.Decode

// «mf» между текстом и нотами tesseract читает как «ту»: слог занимал место динамики, у сопрано пропадало «Ны».
// Слог «Ны» рядом динамикой не считается.
func TestLooksLikeDynamicWord(t *testing.T) {
	t.Setenv("OMR_LEX_DIR", "../../../models")
	if len(dynamicsTemplates()) == 0 {
		t.Skip("нет models/dynamics-templates.npz")
	}
	g, w, h := loadTestGray(t, "word-mf.png")
	if !looksLikeDynamicWord(g, textWord{X0: 5, X1: float64(5 + w), Y0: 5, Y1: float64(5 + h)}) {
		t.Error("«mf» не распознан как динамика")
	}
	g, w, h = loadTestGray(t, "word-ny.png")
	if looksLikeDynamicWord(g, textWord{X0: 5, X1: float64(5 + w), Y0: 5, Y1: float64(5 + h)}) {
		t.Error("слог «Ны» принят за динамику")
	}
}
