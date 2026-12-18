// Command omr-debug — отладка ML-пайплайна на изображении:
// показывает, что U-Net и Extract находят (стана, системы, аккорды, питчи).
package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"dieza-omr/internal/dieza"
	"dieza-omr/internal/ml"
)

func main() {
	model := flag.String("model", os.Getenv("OMR_MODEL_PATH"), "путь к ONNX-модели")
	flag.Parse()
	args := flag.Args()
	if len(args) < 1 {
		log.Fatal("usage: omr-debug image.jpg [image2.jpg ...]")
	}
	if *model != "" {
		if err := os.Setenv("OMR_MODEL_PATH", *model); err != nil {
			log.Fatalf("set OMR_MODEL_PATH: %v", err)
		}
	}

	var totalSheets []*dieza.Sheet
	for _, path := range args {
		gray, w, h, err := loadGray(path)
		if err != nil {
			log.Fatalf("load %s: %v", path, err)
		}
		fmt.Printf("=== %s: %dx%d\n", path, w, h)

		cls, _, err := ml.PredictONNX(context.Background(), gray, h, w)
		if err != nil {
			log.Fatalf("predict: %v", err)
		}

		// Класс-гистограмма
		hist := make([]int, 32)
		for _, c := range cls {
			if int(c) < len(hist) {
				hist[c]++
			}
		}
		total := 0
		for _, v := range hist {
			total += v
		}
		if total > 0 {
			fmt.Print("class-hist: ")
			for c, v := range hist {
				if v > 0 {
					fmt.Printf("[%d]=%d(%.1f%%) ", c, v, 100*float64(v)/float64(total))
				}
			}
			fmt.Println()
		}

		clsGrid := ml.NewGrid8(w, h)
		clsGrid.Pix = cls
		res := ml.Extract(clsGrid, nil, gray)
		fmt.Printf("staves=%d systems=%d\n", len(res.Staves), len(res.Systems))
		for _, st := range res.Staves {
			fmt.Printf("  MLStaff id=%d sys=%d idx=%d left=%d right=%d topY=%.0f botY=%.0f\n",
				st.ID, st.System, st.IndexInSystem, st.Left, st.Right,
				st.LineY(0, 100), st.LineY(4, 100))
		}
		for stID, bars := range res.Bars {
			if len(bars) > 0 {
				fmt.Printf("  staff %d: bars=%v\n", stID, bars)
			}
		}
		for si, sys := range res.Systems {
			var ids []int
			for _, st := range sys {
				ids = append(ids, st.ID)
			}
			fmt.Printf("  system %d: staves %v\n", si, ids)
		}
		for stID, chords := range res.Chords {
			np := 0
			for _, ch := range chords {
				for _, hd := range ch.Heads {
					if hd.Pitch != 0 {
						np++
					}
				}
			}
			fmt.Printf("  staff %d: chords=%d heads_with_pitch=%d\n", stID, len(chords), np)
		}
		for stID, rests := range res.Rests {
			if len(rests) > 0 {
				fmt.Printf("  staff %d: rests=%d\n", stID, len(rests))
			}
		}
		for stID, keys := range res.Keys {
			for _, k := range keys {
				fmt.Printf("  staff %d: key sign=%d x=%.0f\n", stID, k.Sign, k.Cx)
			}
		}
		for stID, clefs := range res.Clefs {
			for _, c := range clefs {
				fmt.Printf("  staff %d: clef=%s x=%.0f\n", stID, c.Kindc, c.Cx)
			}
		}
		for stID, ts := range res.Timesig {
			for _, t := range ts {
				fmt.Printf("  staff %d: timesig x=%.0f\n", stID, t.Cx)
			}
		}
		sheets := dieza.ResultFromImage(clsGrid, gray, w, h)
		for i, s := range sheets {
			s.Number = i + 1
			totalSheets = append(totalSheets, s)
		}
	}

	if len(totalSheets) == 0 {
		fmt.Println("no sheets")
		return
	}
	outPath := filepath.Join(os.TempDir(), "omr-debug-out.musicxml")
	rep, err := dieza.RunSheets(totalSheets, outPath, "debug")
	if err != nil {
		log.Fatalf("run: %v", err)
	}
	fmt.Printf("measures=%d mismatches=%d\n", rep.Measures, rep.DurationMismatch)
}

func loadGray(path string) ([]uint8, int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()

	var img image.Image
	if os.Getenv("FORCE_PNG") == "" {
		img, err = jpeg.Decode(f)
		if err != nil {
			f.Seek(0, 0)
			img, err = png.Decode(f)
		}
		if err != nil {
			f.Seek(0, 0)
			img, _, err = image.Decode(f)
		}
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
			l := uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
			gray[y*w+x] = l
		}
	}
	return gray, w, h, nil
}
