package ml

import (
	"os"
	"runtime"
	"strconv"
)

// numWorkers — число потоков для свёрток. DIEZA_THREADS переопределяет.
var numWorkers = func() int {
	if v := os.Getenv("DIEZA_THREADS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return runtime.NumCPU()
}()
