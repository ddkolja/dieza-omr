package ml

// Data augmentation для U-Net training. Вдохновлено MuSViT (albumentations) и ScanScore.
// Могут применяться как к grayscale входным изображениям, так и к label-маскам (кроме noise/blur).

import (
	"math"
	"math/rand"
)

// ─── Morphological operations ────────────────────────────────────────────

// MorphDilate — dilate binary mask (k×k square kernel).
func MorphDilate(bm []bool, w, h, k int) []bool {
	out := make([]bool, w*h)
	radius := k / 2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !bm[y*w+x] {
				continue
			}
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					ny, nx := y+dy, x+dx
					if ny >= 0 && ny < h && nx >= 0 && nx < w {
						out[ny*w+nx] = true
					}
				}
			}
		}
	}
	return out
}

// MorphErode — erode binary mask (k×k square kernel).
func MorphErode(bm []bool, w, h, k int) []bool {
	out := make([]bool, w*h)
	radius := k / 2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ok := true
			for dy := -radius; dy <= radius && ok; dy++ {
				for dx := -radius; dx <= radius && ok; dx++ {
					ny, nx := y+dy, x+dx
					if ny >= 0 && ny < h && nx >= 0 && nx < w {
						if !bm[ny*w+nx] {
							ok = false
						}
					} else {
						ok = false
					}
				}
			}
			if ok {
				out[y*w+x] = true
			}
		}
	}
	return out
}

// MorphOpen — erosion then dilation (removes small noise).
func MorphOpen(bm []bool, w, h, k int) []bool {
	return MorphDilate(MorphErode(bm, w, h, k), w, h, k)
}

// MorphClose — dilation then erosion (fills small holes).
func MorphClose(bm []bool, w, h, k int) []bool {
	return MorphErode(MorphDilate(bm, w, h, k), w, h, k)
}

// ─── Image transforms ────────────────────────────────────────────────────

// AugGray — apply grayscale augmentation (brightness, contrast, inversion).
// Returns new []uint8.
func AugGray(src []uint8, w, h int, r *rand.Rand) []uint8 {
	out := make([]uint8, len(src))
	copy(out, src)

	// 1. Brightness jitter: [-30, +30]
	if r.Float64() < 0.75 {
		bias := int(r.Intn(61)) - 30
		for i := range out {
			v := int(out[i]) + bias
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			out[i] = uint8(v)
		}
	}

	// 2. Contrast jitter: [0.5, 2.0]
	if r.Float64() < 0.75 {
		factor := float64(50+r.Intn(151)) / 100.0 // 0.50-2.00
		mean := 128.0
		for i := range out {
			v := float64(out[i]) - mean
			v = v * factor + mean
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			out[i] = uint8(v)
		}
	}

	// 3. Inversion (color sign flipping) — MuSViT SignFlipping
	if r.Float64() < 0.1 {
		for i := range out {
			out[i] = 255 - out[i]
		}
	}

	return out
}

// AugLabel — apply label-specific augmentation.
// Only structural transforms that should preserve class semantics:
//   - morphological ops (dilate/erode) to vary stroke width
//   - small rotation (for staff alignment variation)
//   - noise is NOT applied to labels
func AugLabel(src []uint8, w, h int, r *rand.Rand) []uint8 {
	out := make([]uint8, len(src))
	copy(out, src)

	// 1. Morphological dilation/erosion of class pixels (p=0.6)
	if r.Float64() < 0.6 {
		bm := make([]bool, w*h)
		for i, v := range out {
			bm[i] = v > 0
		}
		k := 1 + r.Intn(3) // kernel 1, 2, or 3
		if r.Float64() < 0.5 {
			bm = MorphDilate(bm, w, h, k)
		} else {
			bm = MorphErode(bm, w, h, k)
		}
		for i, v := range bm {
			if v {
				out[i] = 255
			}
		}
	}

	return out
}

// AugBlur — apply Gaussian-like blur (box blur as approximation).
// Only for grayscale input, NOT for labels.
func AugBlur(src []uint8, w, h int, r *rand.Rand) []uint8 {
	kernel := 1 + r.Intn(3) // 1, 2, or 3
	if kernel <= 1 {
		// skip
		return src
	}
	out := make([]uint8, len(src))
	extent := kernel / 2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum := 0
			count := 0
			for dy := -extent; dy <= extent; dy++ {
				for dx := -extent; dx <= extent; dx++ {
					ny, nx := y+dy, x+dx
					if ny >= 0 && ny < h && nx >= 0 && nx < w {
						sum += int(src[ny*w+nx])
						count++
					}
				}
			}
			out[y*w+x] = uint8(sum / count)
		}
	}
	return out
}

// AugNoise — add Gaussian noise to grayscale image.
func AugNoise(src []uint8, w, h int, r *rand.Rand) []uint8 {
	out := make([]uint8, len(src))
	std := float64(1 + r.Intn(15)) // 1-15
	for i := range src {
		gauss := r.NormFloat64() * std
		v := int(src[i]) + int(gauss)
		if v < 0 {
			v = 0
		} else if v > 255 {
			v = 255
		}
		out[i] = uint8(v)
	}
	return out
}

// AugRotate — small rotation (±3°) with white fill.
func AugRotate(src []uint8, w, h int, r *rand.Rand) []uint8 {
	degrees := (r.Float64()*6 - 3) * math.Pi / 180 // ±3°
	if math.Abs(degrees) < 0.001 {
		// skip tiny rotation
		return src
	}
	cosA := math.Cos(degrees)
	sinA := math.Sin(degrees)
	out := make([]uint8, w*h)
	cx, cy := float64(w)/2, float64(h)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Map output (x,y) to input coordinates
			ox := cosA*(float64(x)-cx) - sinA*(float64(y)-cy) + cx
			oy := sinA*(float64(x)-cx) + cosA*(float64(y)-cy) + cy
			ix, iy := int(math.Round(ox)), int(math.Round(oy))
			if ix >= 0 && ix < w && iy >= 0 && iy < h {
				out[y*w+x] = src[iy*w+ix]
			}
			// else: stays 0 (black fill for rotation gaps)
		}
	}
	return out
}

// AugCompose — full augmentation pipeline (MuSViT-inspired).
// Returns augmented image and label pair.
type AugResult struct {
	Image []uint8 // augmented grayscale image
	Label []uint8 // augmented label
}

func AugCompose(srcImg, srcLabel []uint8, w, h int, r *rand.Rand) AugResult {
	// Image augmentations
	img := AugGray(srcImg, w, h, r)
	if r.Float64() < 0.25 {
		img = AugBlur(img, w, h, r)
	}
	if r.Float64() < 0.3 {
		img = AugNoise(img, w, h, r)
	}
	if r.Float64() < 0.15 {
		img = AugRotate(img, w, h, r)
	}

	// Label augmentations (structural only)
	label := AugLabel(srcLabel, w, h, r)

	return AugResult{Image: img, Label: label}
}
