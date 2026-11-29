package ml

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

var dbgPage int

// dumpCurveOverlay (DIEZA_DEBUG=6) пишет в $TMPDIR/omr-dbg/curves_N.png страницу с принятыми цепочками лиг красным.
func dumpCurveOverlay(gray *Grid8, chains [][2][]float64) {
	if os.Getenv("DIEZA_DEBUG") != "6" {
		return
	}
	dbgPage++
	img := image.NewRGBA(image.Rect(0, 0, gray.W, gray.H))
	for y := 0; y < gray.H; y++ {
		for x := 0; x < gray.W; x++ {
			v := gray.Pix[y*gray.W+x]
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	for _, c := range chains {
		for i := range c[0] {
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					img.Set(int(c[0][i])+dx, int(c[1][i])+dy, color.RGBA{255, 0, 0, 255})
				}
			}
		}
	}
	dir := filepath.Join(os.TempDir(), "omr-dbg")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.Create(filepath.Join(dir, "curves_"+string(rune('0'+dbgPage))+".png"))
	if err != nil {
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}
