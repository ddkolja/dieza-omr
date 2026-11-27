package ml

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
)

// Tensor — float32-массив с формой (каналы-первыми для весов: [O,C,K,K]).
type Tensor struct {
	Shape []int
	Data  []float32
}

// Size — число элементов.
func (t *Tensor) Size() int {
	n := 1
	for _, d := range t.Shape {
		n *= d
	}
	return n
}

// Weights — именованные тензоры модели.
type Weights map[string]*Tensor

// LoadWeights читает бинарный файл, сгенерированный tools/convert_weights.py.
func LoadWeights(path string) (Weights, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var magic [9]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return nil, err
	}
	if string(magic[:]) != "DIEZAUNET" {
		return nil, fmt.Errorf("bad weights magic: %q", string(magic[:]))
	}

	var n uint32
	if err := binary.Read(f, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	w := make(Weights, int(n))
	for i := 0; i < int(n); i++ {
		var nameLen uint16
		if err := binary.Read(f, binary.LittleEndian, &nameLen); err != nil {
			return nil, err
		}
		name := make([]byte, nameLen)
		if _, err := io.ReadFull(f, name); err != nil {
			return nil, err
		}
		var ndim uint8
		if err := binary.Read(f, binary.LittleEndian, &ndim); err != nil {
			return nil, err
		}
		dims := make([]int, ndim)
		for d := range dims {
			var v uint32
			if err := binary.Read(f, binary.LittleEndian, &v); err != nil {
				return nil, err
			}
			dims[d] = int(v)
		}
		t := &Tensor{Shape: dims}
		size := 1
		for _, d := range dims {
			size *= d
		}
		t.Data = make([]float32, size)
		if err := binary.Read(f, binary.LittleEndian, t.Data); err != nil {
			return nil, err
		}
		w[string(name)] = t
	}
	return w, nil
}

// Tensor helpers over [C,H,W] layout.

func idx3(c, h, w, H, W int) int {
	return (c*H+h)*W + w
}

// conv2d — свёртка 3x3, padding=1, stride=1 (same). bias может быть nil.
// weight: [O,C,3,3]. Вход предварительно паддится нулями, ядро развёрнуто; параллелится по oc.
func conv2d(x []float32, cIn, hIn, wIn int, weight *Tensor, bias []float32, out []float32) {
	cOut := weight.Shape[0]
	H, W := hIn, wIn
	if hIn <= 0 || wIn <= 0 {
		return
	}
	// zero-pad вход [cIn, hIn+2, wIn+2]
	ph, pw := hIn+2, wIn+2
	xp := make([]float32, cIn*ph*pw)
	for ic := 0; ic < cIn; ic++ {
		src := ic * hIn * wIn
		dst := ic * ph * pw
		for y := 0; y < hIn; y++ {
			copy(xp[dst+(y+1)*pw+1:], x[src+y*wIn:src+y*wIn+wIn])
		}
	}
	var wg sync.WaitGroup
	chunk := (cOut + numWorkers - 1) / numWorkers
	for start := 0; start < cOut; start += chunk {
		end := start + chunk
		if end > cOut {
			end = cOut
		}
		wg.Add(1)
		go func(oc0, oc1 int) {
			defer wg.Done()
			for oc := oc0; oc < oc1; oc++ {
				b := float32(0)
				if bias != nil {
					b = bias[oc]
				}
				ob := oc * H * W
				for i := 0; i < H*W; i++ {
					out[ob+i] = b
				}
				wBase := oc * cIn * 9
				for ic := 0; ic < cIn; ic++ {
					wp := weight.Data[wBase+ic*9:]
					w0, w1, w2 := wp[0], wp[1], wp[2]
					w3, w4, w5 := wp[3], wp[4], wp[5]
					w6, w7, w8 := wp[6], wp[7], wp[8]
					ib := ic * ph * pw
					for y := 0; y < H; y++ {
						r0 := ib + y*pw
						r1 := r0 + pw
						r2 := r1 + pw
						o := ob + y*W
						for xx := 0; xx < W; xx++ {
							out[o+xx] += xp[r0+xx]*w0 + xp[r0+xx+1]*w1 + xp[r0+xx+2]*w2 +
								xp[r1+xx]*w3 + xp[r1+xx+1]*w4 + xp[r1+xx+2]*w5 +
								xp[r2+xx]*w6 + xp[r2+xx+1]*w7 + xp[r2+xx+2]*w8
						}
					}
				}
			}
		}(start, end)
	}
	wg.Wait()
}

// batchnorm2d (eval): y = (x - mean)/sqrt(var + eps) * gamma + beta.
func batchnorm2d(x []float32, c, h, w int, gamma, beta, mean, vari *Tensor) {
	eps := float32(1e-5)
	for cc := 0; cc < c; cc++ {
		g := gamma.Data[cc]
		b := beta.Data[cc]
		inv := float32(1.0 / math.Sqrt(float64(vari.Data[cc])+float64(eps)))
		off := cc * h * w
		scale := g * inv
		shift := b - mean.Data[cc]*scale
		for i := 0; i < h*w; i++ {
			x[off+i] = x[off+i]*scale + shift
		}
	}
}

// relu in-place.
func relu(x []float32) {
	for i := range x {
		if x[i] < 0 {
			x[i] = 0
		}
	}
}

// maxpool2d 2x2 stride 2.
func maxpool2d(x []float32, c, h, w int) []float32 {
	h2, w2 := h/2, w/2
	out := make([]float32, c*h2*w2)
	for cc := 0; cc < c; cc++ {
		ib := cc * h * w
		ob := cc * h2 * w2
		for y := 0; y < h2; y++ {
			for xx := 0; xx < w2; xx++ {
				a := x[ib+(2*y)*w+2*xx]
				b := x[ib+(2*y)*w+2*xx+1]
				c1 := x[ib+(2*y+1)*w+2*xx]
				d := x[ib+(2*y+1)*w+2*xx+1]
				m := a
				if b > m {
					m = b
				}
				if c1 > m {
					m = c1
				}
				if d > m {
					m = d
				}
				out[ob+y*w2+xx] = m
			}
		}
	}
	return out
}

// convTranspose2d 2x2 stride 2 (scatter). weight: [cIn, cOut, 2, 2].
func convTranspose2d(x []float32, cIn, hIn, wIn int, weight *Tensor, bias []float32) ([]float32, int, int) {
	cOut := weight.Shape[1]
	hOut, wOut := hIn*2, wIn*2
	out := make([]float32, cOut*hOut*wOut)
	if bias != nil {
		for oc := 0; oc < cOut; oc++ {
			b := bias[oc]
			ob := oc * hOut * wOut
			for i := 0; i < hOut*wOut; i++ {
				out[ob+i] = b
			}
		}
	}
	for ic := 0; ic < cIn; ic++ {
		ib := ic * hIn * wIn
		wBase := ic * cOut * 4
		for iy := 0; iy < hIn; iy++ {
			for ix := 0; ix < wIn; ix++ {
				v := x[ib+iy*wIn+ix]
				for oc := 0; oc < cOut; oc++ {
					ob := oc * hOut * wOut
					kw := wBase + oc*4
					out[ob+(2*iy)*wOut+2*ix] += v * weight.Data[kw]
					out[ob+(2*iy)*wOut+2*ix+1] += v * weight.Data[kw+1]
					out[ob+(2*iy+1)*wOut+2*ix] += v * weight.Data[kw+2]
					out[ob+(2*iy+1)*wOut+2*ix+1] += v * weight.Data[kw+3]
				}
			}
		}
	}
	return out, hOut, wOut
}

// block — Block(a,b): conv+bn+relu+conv+bn+relu. Возвращает результат [b,H,W].
func block(x []float32, c, h, w int, prefix string, wt Weights, buf []float32) ([]float32, int) {
	cOut := wt[prefix+".c.0.weight"].Shape[0]
	conv2d(x, c, h, w, wt[prefix+".c.0.weight"], nil, buf[:cOut*h*w])
	batchnorm2d(buf[:cOut*h*w], cOut, h, w, wt[prefix+".c.1.weight"], wt[prefix+".c.1.bias"],
		wt[prefix+".c.1.running_mean"], wt[prefix+".c.1.running_var"])
	relu(buf[:cOut*h*w])
	tmp := make([]float32, cOut*h*w)
	conv2d(buf[:cOut*h*w], cOut, h, w, wt[prefix+".c.3.weight"], nil, tmp)
	batchnorm2d(tmp, cOut, h, w, wt[prefix+".c.4.weight"], wt[prefix+".c.4.bias"],
		wt[prefix+".c.4.running_mean"], wt[prefix+".c.4.running_var"])
	relu(tmp)
	return tmp, cOut
}
