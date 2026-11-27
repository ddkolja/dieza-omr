// Command omr-cover — покрытие чернилами по вертикальным срезам в заданном y-диапазоне.
package main

import (
	"fmt"
	"image/jpeg"
	"log"
	"os"
	"sort"
	"strconv"
)

func main() {
	path := os.Args[1]
	top, _ := strconv.Atoi(os.Args[2])
	bot, _ := strconv.Atoi(os.Args[3])
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	bounds := img.Bounds()
	w := bounds.Dx()
	px := make([]uint8, w*(bot-top))
	for y := top; y < bot; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			l := (299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257
			if l < 160 {
				px[(y-top)*w+x] = 1
			}
		}
	}
	hh := bot - top
	type cov struct {
		v float64
		x int
	}
	var best []cov
	for x := 0; x < w; x++ {
		cnt := 0
		for y := 0; y < hh; y++ {
			if px[y*w+x] == 1 || (x > 0 && px[y*w+x-1] == 1) || (x+1 < w && px[y*w+x+1] == 1) {
				cnt++
			}
		}
		best = append(best, cov{float64(cnt) / float64(hh), x})
	}
	sort.Slice(best, func(i, j int) bool { return best[i].v > best[j].v })
	for i := 0; i < 25 && i < len(best); i++ {
		fmt.Printf("x=%d coverage=%.3f\n", best[i].x, best[i].v)
	}
}
