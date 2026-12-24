// Command omr-bars — компоненты ClassBarline: до и после вертикального дилатирования.
package main

import (
	"context"
	"fmt"
	"image/jpeg"
	"log"
	"os"
	"sort"

	"dieza-omr/internal/ml"
)

func main() {
	flagPath := os.Args[1]
	f, err := os.Open(flagPath)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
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

	dump := func(name string, mask ml.GridB) {
		cs, _ := ml.Components(&mask)
		type comp struct {
			x0, y0, x1, y1, cnt int
		}
		var list []comp
		for _, c := range cs {
			if c.Cnt >= 15 {
				list = append(list, comp{c.X0, c.Y0, c.X1, c.Y1, c.Cnt})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].y0 < list[j].y0 })
		fmt.Printf("=== %s: %d comps\n", name, len(list))
		for _, c := range list {
			fmt.Printf("  x=%d..%d (cx=%d) y=%d..%d h=%d w=%d cnt=%d\n",
				c.x0, c.x1, (c.x0+c.x1)/2, c.y0, c.y1, c.y1-c.y0+1, c.x1-c.x0+1, c.cnt)
		}
	}

	mask := ml.NewGridB(w, h)
	for i, v := range cls {
		mask.Pix[i] = v == ml.ClassBarline
	}
	dump("raw ClassBarline", *mask)

	// вертикальное закрытие: пиксель активен, если в окне y±15 по тому же x (±1) есть класс
	dilated := ml.NewGridB(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if mask.Pix[y*w+x] {
				dilated.Pix[y*w+x] = true
				continue
			}
			for dy := -15; dy <= 15; dy++ {
				yy := y + dy
				if yy < 0 || yy >= h {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					xx := x + dx
					if xx < 0 || xx >= w {
						continue
					}
					if mask.Pix[yy*w+xx] {
						dilated.Pix[y*w+x] = true
						break
					}
				}
				if dilated.Pix[y*w+x] {
					break
				}
			}
		}
	}
	dump("dilated ±15", *dilated)
}
