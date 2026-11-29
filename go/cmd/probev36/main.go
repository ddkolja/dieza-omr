// probev36 — точная копия воркер-пути (worker.go:179-305) без БД,
// для локального сравнения моделей v3/v6 на одном и том же входе.
// Использование: probev36 out.musicxml page1.png page2.png ...
package main

import (
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"

	"dieza-omr/internal/dieza"
	"dieza-omr/internal/ml"
)

func loadGray(path string) ([]uint8, int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()
	var img image.Image
	if strings.EqualFold(filepath.Ext(path), ".png") {
		img, err = png.Decode(f)
	} else {
		img, err = jpeg.Decode(f)
	}
	if err != nil {
		return nil, 0, 0, err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	gray := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			gray[y*w+x] = uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
		}
	}
	return gray, w, h, nil
}

func main() {
	if len(os.Args) < 3 {
		log.Fatal("usage: probev36 out.musicxml page1.png [page2.png ...]")
	}
	out := os.Args[1]
	langState := &ml.LangState{}
	var allResults []*ml.Result
	for i, page := range os.Args[2:] {
		gray, wImg, hImg, err := loadGray(page)
		if err != nil {
			log.Fatalf("load %s: %v", page, err)
		}
		log.Printf("%s: %dx%d raw", page, wImg, hImg)
		outG, nw, nh, _, il := ml.NormalizePage(gray, wImg, hImg)
		log.Printf("%s: interline %.2f -> %0.f, %dx%d -> %dx%d", page, il, ml.TargetIL, wImg, hImg, nw, nh)
		gray, wImg, hImg = outG, nw, nh
		gray, barlineRep := ml.RepairBarlines(gray, wImg, hImg)
		cls, _, err := ml.PredictONNX(gray, hImg, wImg)
		if err != nil {
			log.Fatalf("predict %s: %v", page, err)
		}
		clsGrid := ml.NewGrid8(wImg, hImg)
		clsGrid.Pix = cls
		res := ml.Extract(clsGrid, nil, gray)
		grayGrid := ml.NewGrid8(wImg, hImg)
		grayGrid.Pix = gray
		dieza.AnalysePage(grayGrid, clsGrid, res, langState, i == 0)
		dieza.InjectGapBarlines(res, barlineRep, 1.0)
		if len(res.Systems) == 0 {
			log.Printf("%s: систем не найдено", page)
		}
		allResults = append(allResults, res)
	}
	rep, err := dieza.RunPages(allResults, out, "probe")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(rep.Summary())
}
