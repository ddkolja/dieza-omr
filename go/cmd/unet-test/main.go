// Command unet-test — сверка логитов Go с PyTorch на фиксированном входе.
package main

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"os"

	"dieza-omr/internal/ml"
)

func main() {
	wt, err := ml.LoadWeights(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	in, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	n := len(in) / 4
	x := make([]float32, n)
	for i := 0; i < n; i++ {
		x[i] = math.Float32frombits(binary.LittleEndian.Uint32(in[i*4:i*4+4])) / 255.0
	}

	mode := "full"
	if len(os.Args) > 4 {
		mode = os.Args[4]
	}
	var out []float32
	switch mode {
	case "inc":
		// только inc блок
		out = ml.Inc(wt, x, 64, 64)
	default:
		out = ml.Forward(wt, x, 64, 64, 24)
	}
	f, err := os.Create(os.Args[3])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	for _, v := range out {
		if err := binary.Write(f, binary.LittleEndian, v); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("done", len(out), mode)
}
