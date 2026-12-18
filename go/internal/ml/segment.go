package ml

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

var (
	onnxSession *ONNXSession
	onnxOnce    sync.Once
	onnxErr     error
)

// getONNXSession returns a singleton ONNX session
func getONNXSession() (*ONNXSession, error) {
	onnxOnce.Do(func() {
		// Путь к модели: OMR_MODEL_PATH → cwd → рядом с бинарником
		modelPath := os.Getenv("OMR_MODEL_PATH")
		if modelPath == "" {
			modelPath = "models/dieza-unet-v3.onnx"
			if _, err := os.Stat(modelPath); err != nil {
				execPath, _ := os.Executable()
				modelPath = filepath.Join(filepath.Dir(execPath), "..", "models", "dieza-unet-v3.onnx")
			}
		}
		onnxSession, onnxErr = NewONNXSession(modelPath)
	})
	return onnxSession, onnxErr
}

// PredictONNX runs U-Net inference using ONNX Runtime
func PredictONNX(gray []uint8, h, w int) ([]uint8, []float32, error) {
	session, err := getONNXSession()
	if err != nil {
		return nil, nil, fmt.Errorf("ONNX session: %w", err)
	}

	// Pad h, w up to multiples of 32
	ph := h % 32
	pw := w % 32
	if ph != 0 {
		ph = 32 - ph
	}
	if pw != 0 {
		pw = 32 - pw
	}
	Hh, Ww := h+ph, w+pw

	acc := make([]float32, NClasses*Hh*Ww)
	cnt := make([]float32, Hh*Ww)

	const tile, overlap, step = 768, 128, 640
	var ys, xs []int
	if Hh-tile+1 <= 0 {
		ys = []int{0}
	} else {
		for y := 0; y < Hh-tile+1; y += step {
			ys = append(ys, y)
		}
	}
	if Ww-tile+1 <= 0 {
		xs = []int{0}
	} else {
		for x := 0; x < Ww-tile+1; x += step {
			xs = append(xs, x)
		}
	}
	if len(ys) == 0 {
		ys = []int{0}
	}
	if len(xs) == 0 {
		xs = []int{0}
	}
	if ys[len(ys)-1]+tile < Hh {
		ys = append(ys, Hh-tile)
	}
	if xs[len(xs)-1]+tile < Ww {
		xs = append(xs, Ww-tile)
	}

	// Собрать список тайлов, затем обработать пулом воркеров: каждый ONNX-вызов
	// однопоточный (см. sessionOptions), а конкурентность по тайлам компенсирует
	// это с большим запасом (замер: 4.92x на 8 тайлах). acc/cnt пишутся под
	// mutex, т.к. соседние тайлы перекрываются (overlap=128) и аккумулируют в
	// одни и те же пиксели; сам Predict() — независимое чтение/запись в локальные
	// буферы, гонок нет.
	type tileJob struct{ y, x, hT, wT int }
	var jobs []tileJob
	for _, y := range ys {
		for _, x := range xs {
			hT := tile
			wT := tile
			if y+hT > Hh {
				hT = Hh - y
			}
			if x+wT > Ww {
				wT = Ww - x
			}
			jobs = append(jobs, tileJob{y, x, hT, wT})
		}
	}

	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	if workers > len(jobs) {
		workers = len(jobs)
	}
	jobCh := make(chan tileJob)
	for wi := 0; wi < workers; wi++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobCh {
				y, x, hT, wT := j.y, j.x, j.hT, j.wT

				// Extract patch
				patch, dark := tilePatch(gray, h, w, y, x, hT, wT)

				// Blank tile -> background
				if float64(dark)/float64(hT*wT) < 0.002 {
					mu.Lock()
					for yy := 0; yy < hT; yy++ {
						for xx := 0; xx < wT; xx++ {
							acc[(0)*Hh*Ww+(y+yy)*Ww+(x+xx)] += 1
							cnt[(y+yy)*Ww+(x+xx)] += 1
						}
					}
					mu.Unlock()
					continue
				}

				// ONNX inference (вне mutex — тяжёлая часть, безопасна конкурентно)
				logits, err := session.Predict(patch, hT, wT, NClasses)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("ONNX predict: %w", err)
					}
					mu.Unlock()
					continue
				}

				softmaxChannelsInPlace(logits, NClasses, hT*wT)

				mu.Lock()
				for c := 0; c < NClasses; c++ {
					ob := c * Hh * Ww
					for yy := 0; yy < hT; yy++ {
						src := c*hT*wT + yy*wT
						dst := ob + (y+yy)*Ww + x
						for xx := 0; xx < wT; xx++ {
							acc[dst+xx] += logits[src+xx]
						}
					}
				}
				for yy := 0; yy < hT; yy++ {
					for xx := 0; xx < wT; xx++ {
						cnt[(y+yy)*Ww+(x+xx)] += 1
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)
	wg.Wait()
	if firstErr != nil {
		return nil, nil, firstErr
	}

	// Normalize + argmax
	cls := make([]uint8, h*w)
	head := make([]float32, h*w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := y*Ww + x
			c := cnt[p]
			if c < 1 {
				c = 1
			}
			best := 0
			bestV := float32(-1)
			hv := float32(0)
			for cl := 0; cl < NClasses; cl++ {
				v := acc[cl*Hh*Ww+p] / c
				if cl >= ClassHeadBlack && cl <= ClassHeadWhole {
					hv += v
				}
				if v > bestV {
					bestV = v
					best = cl
				}
			}
			cls[y*w+x] = uint8(best)
			head[y*w+x] = hv
		}
	}
	return cls, head, nil
}

// tilePatch извлекает тайл [hT, wT] из страницы gray(h,w) с началом в (y,x).
// Пиксели вне страницы считаются белым фоном (255). Значения нормализованы
// делением на 255.0, dark — число пикселей < 128 по исходным uint8.
func tilePatch(gray []uint8, h, w, y, x, hT, wT int) (patch []float32, dark int) {
	patch = make([]float32, hT*wT)
	for yy := 0; yy < hT; yy++ {
		for xx := 0; xx < wT; xx++ {
			v := uint8(255)
			gy, gx := y+yy, x+xx
			if gy < h && gx < w {
				v = gray[gy*w+gx]
			}
			patch[yy*wT+xx] = float32(v) / 255.0
			if v < 128 {
				dark++
			}
		}
	}
	return patch, dark
}

// softmaxChannelsInPlace — softmax вдоль каналов для [C, N] (N = пиксели),
// перезаписывает buf вероятностями без аллокаций.
func softmaxChannelsInPlace(buf []float32, c, n int) {
	for i := 0; i < n; i++ {
		mx := float32(math.Inf(-1))
		for cc := 0; cc < c; cc++ {
			if v := buf[cc*n+i]; v > mx {
				mx = v
			}
		}
		var sum float64
		for cc := 0; cc < c; cc++ {
			e := math.Exp(float64(buf[cc*n+i] - mx))
			buf[cc*n+i] = float32(e)
			sum += e
		}
		for cc := 0; cc < c; cc++ {
			buf[cc*n+i] /= float32(sum)
		}
	}
}

// softmaxChannels — softmax вдоль каналов для [C, N] (N = пиксели).
// Вход не мутирует; результат в новом срезе.
func softmaxChannels(logits []float32, c, n int) []float32 {
	out := make([]float32, c*n)
	copy(out, logits[:c*n])
	softmaxChannelsInPlace(out, c, n)
	return out
}
