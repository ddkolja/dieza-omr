package ml

import (
	"fmt"
	"os"
	"testing"
)

func TestMorphRegion(t *testing.T) {
	am := readRawBool("/tmp/am.raw", 2480, 3505)
	c := Closing(Closing(am, 5, 0), 3, 1)
	// посчитать чернила в области ключа (y 600-680, x 400-570)
	cnt := 0
	for y := 600; y < 680; y++ {
		for x := 400; x < 570; x++ {
			if c.At(y, x) {
				cnt++
			}
		}
	}
	fmt.Println("AMc region ink (go):", cnt)
	// компоненты в области
	cs, _ := Components(c)
	for _, cc := range cs {
		if cc.X0 < 570 && cc.X1 > 400 && cc.Y0 < 680 && cc.Y1 > 600 {
			fmt.Println("comp", cc.X0, cc.X1, cc.Y0, cc.Y1, cc.Cnt)
		}
	}
}

func readRawBool(path string, w, h int) *GridB {
	data, _ := os.ReadFile(path)
	g := NewGridB(w, h)
	for i, v := range data {
		g.Pix[i] = v != 0
	}
	return g
}
