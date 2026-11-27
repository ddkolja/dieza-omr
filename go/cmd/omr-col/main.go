// Command omr-col — дамп значений серого в столбце x с группировкой по y.
package main

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"strconv"
)

func main() {
	path := os.Args[1]
	x, _ := strconv.Atoi(os.Args[2])
	y0, _ := strconv.Atoi(os.Args[3])
	y1, _ := strconv.Atoi(os.Args[4])
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	bounds := img.Bounds()
	for y := y0; y < y1; y++ {
		var vals []int
		for dx := -3; dx <= 3; dx++ {
			if x+dx < 0 || x+dx >= bounds.Dx() {
				continue
			}
			r, g, b, _ := img.At(bounds.Min.X+x+dx, bounds.Min.Y+y).RGBA()
			v := (299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257
			vals = append(vals, v)
		}
		mn := vals[0]
		for _, v := range vals {
			if v < mn {
				mn = v
			}
		}
		mark := " "
		if mn < 160 {
			mark = "#"
		}
		fmt.Printf("y=%d min=%d %s\n", y, mn, mark)
	}
}
