// Command omr-prof — отладка row-профиля маски ClassStaff+ClassLedger.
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

	"dieza-omr/internal/ml"
)

func main() {
	flag.Parse()
	path := flag.Args()[0]
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var img image.Image
	img, err = jpeg.Decode(f)
	if err != nil {
		f.Seek(0, 0)
		img, err = png.Decode(f)
	}
	if err != nil {
		f.Seek(0, 0)
		img, _, err = image.Decode(f)
	}
	if err != nil {
		log.Fatal(err)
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
	cls, _, err := ml.PredictONNX(context.Background(), gray, h, w)
	if err != nil {
		log.Fatalf("predict: %v", err)
	}
	mask := ml.NewGridB(w, h)
	for i, v := range cls {
		if v == ml.ClassStaff || v == ml.ClassLedger {
			mask.Pix[i] = true
		}
	}
	prof := make([]float64, h)
	for y := 0; y < h; y++ {
		cnt := 0
		for x := 0; x < w; x++ {
			if mask.Pix[y*w+x] {
				cnt++
			}
		}
		prof[y] = float64(cnt) / float64(w)
	}
	// пики >= 0.02
	var peaks []int
	for y := 1; y < h-1; y++ {
		if prof[y] >= 0.02 && prof[y] >= prof[y-1] && prof[y] >= prof[y+1] {
			if len(peaks) > 0 && y-peaks[len(peaks)-1] < 6 {
				if prof[y] > prof[peaks[len(peaks)-1]] {
					peaks[len(peaks)-1] = y
				}
			} else {
				peaks = append(peaks, y)
			}
		}
	}
	fmt.Printf("peaks (%d):\n", len(peaks))
	for i, p := range peaks {
		fmt.Printf("  %d: y=%d prof=%.3f\n", i, p, prof[p])
	}
}
