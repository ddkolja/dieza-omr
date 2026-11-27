// Command omr-tilebench — замер времени ONNX-инференса одного тайла 768x768
// последовательно и параллельно, чтобы проверить, есть ли выигрыш от
// конкурентного запуска нескольких тайлов на одной сессии.
package main

import (
	"flag"
	"fmt"
	"log"
	"sync"
	"time"

	"dieza-omr/internal/ml"
)

func main() {
	modelPath := flag.String("model", "", "путь к .onnx (по умолчанию OMR_MODEL_PATH)")
	n := flag.Int("n", 2, "число конкурентных тайлов")
	flag.Parse()

	mp := *modelPath
	session, err := ml.NewONNXSession(mp)
	if err != nil {
		log.Fatalf("session: %v", err)
	}
	defer session.Close()

	const tile = 768
	gray := make([]uint8, tile*tile)
	for i := range gray {
		gray[i] = uint8(i % 256)
	}

	// Прогрев (первый вызов часто дороже из-за ленивой инициализации).
	if _, err := session.PredictUint8(gray, tile, tile, 24); err != nil {
		log.Fatalf("warmup: %v", err)
	}

	// Последовательно: n тайлов один за другим.
	t0 := time.Now()
	for i := 0; i < *n; i++ {
		if _, err := session.PredictUint8(gray, tile, tile, 24); err != nil {
			log.Fatalf("predict seq: %v", err)
		}
	}
	seq := time.Since(t0)

	// Конкурентно: n тайлов одновременно на той же сессии.
	t0 = time.Now()
	var wg sync.WaitGroup
	errs := make([]error, *n)
	for i := 0; i < *n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = session.PredictUint8(gray, tile, tile, 24)
		}(i)
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			log.Fatalf("predict concurrent: %v", e)
		}
	}
	conc := time.Since(t0)

	fmt.Printf("n=%d sequential=%s concurrent=%s speedup=%.2fx\n", *n, seq, conc, float64(seq)/float64(conc))
}
