// Command omr-old-run — старый конвейер (unet-v3 → dieza) на одной странице,
// для сравнения качества при разном dpi входа.
// omr-old-run page.png dpi out.musicxml
package main

import (
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"

	"dieza-omr/internal/dieza"
	"dieza-omr/internal/ml"
)

func main() {
	if len(os.Args) < 4 {
		log.Fatal("usage: omr-old-run page.png dpi out.musicxml")
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	gray, w, h := omrGray(img)
	cls, _, err := ml.PredictONNX(gray, h, w)
	if err != nil {
		log.Fatalf("predict: %v", err)
	}
	grid := ml.NewGrid8(w, h)
	grid.Pix = cls
	sheets := dieza.ResultFromImage(grid, gray, w, h)
	if len(sheets) == 0 {
		log.Fatal("систем не найдено")
	}
	log.Printf("листов: %d", len(sheets))
	rep, err := dieza.RunSheets(sheets, os.Args[3], "Score")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(rep.Summary())
}

func omrGray(img image.Image) ([]uint8, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	g := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, gg, bb, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			g[y*w+x] = uint8((299*int(r) + 587*int(gg) + 114*int(bb)) / 1000 >> 8)
		}
	}
	return g, w, h
}
