package ml

// Synthetic data generator for U-Net training.
// Inspired by MuSViT's SynthGenerator (Verovio + random params + textures).
// Generates grayscale images and label masks from MusicXML/SMF sources.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
)

// SynthParams — random rendering options (аналог MuSViT's tk.setOptions).
type SynthParams struct {
	PageWidth    float64 // page width in Verovio units
	StaffLines   float64 // staff line thickness
	BarLines     float64 // bar line thickness
	StaffSpacing float64 // spacing between staff lines
	BeamSlope    float64 // max beam slope
	Resolution   float64 // output resolution multiplier (>1 = upscale)
}

// DefaultSynthParams — typical Verovio defaults with randomness.
func DefaultSynthParams(r *rand.Rand) SynthParams {
	return SynthParams{
		PageWidth:    2100.0,                  // A4 width
		StaffLines:   0.1 + r.Float64()*0.2,   // 0.1-0.3
		BarLines:     0.3 + r.Float64()*0.5,   // 0.3-0.8
		StaffSpacing: 1.0 + r.Float64()*11.0,  // 1-12
		BeamSlope:    10.0 + r.Float64()*10.0, // 10-20
		Resolution:   0.5 + r.Float64()*0.5,   // 0.5-1.0 (downscale)
	}
}

// SynthSource — interface for sources that provide MusicXML content.
type SynthSource interface {
	// XML returns a MusicXML string for one piece/section.
	XML(rng *rand.Rand) string
	// LabelMap converts rendered PNG to a label mask (class IDs).
	LabelMap(rendered image.Image, params SynthParams) (mask []uint8, w, h int)
}

// SynthImageGenerator — generates synthetic training tiles from XML sources.
type SynthImageGenerator struct {
	// Renderer is called to convert XML → image.
	// Replace with actual go-vrv integration.
	RenderFn func(xml string, params SynthParams) (image.Image, error)
}

// GenerateTile — render one piece, extract a random tile.
func (g *SynthImageGenerator) GenerateTile(src SynthSource, params SynthParams, rng *rand.Rand) (img []uint8, label []uint8, ok bool) {
	xml := src.XML(rng)
	rendered, err := g.RenderFn(xml, params)
	if err != nil {
		return nil, nil, false
	}

	// Downscale per params
	if params.Resolution < 1.0 {
		sx := int(float64(rendered.Bounds().Dx()) * params.Resolution)
		sy := int(float64(rendered.Bounds().Dy()) * params.Resolution)
		if sx < 200 || sy < 200 {
			return nil, nil, false
		}
		rendered = scaleImage(rendered, sx, sy)
	}

	// Extract a random tile (e.g., 512×512 crop)
	bounds := rendered.Bounds()
	tw, th := 512, 512
	if bounds.Dx() < tw || bounds.Dy() < th {
		return nil, nil, false
	}

	maxX := bounds.Dx() - tw
	maxY := bounds.Dy() - th
	tx := rng.Intn(maxX + 1)
	ty := rng.Intn(maxY + 1)

	// Extract tile from image
	tileImg := cropImage(rendered, tx, ty, tw, th)
	gray := imageToGray(tileImg)

	// Extract label from tile
	label, lw, lh := src.LabelMap(tileImg, params)
	if lw != tw || lh != th || len(label) != tw*th || bytes.Equal(label, gray) {
		return nil, nil, false
	}
	for _, id := range label {
		if id >= NClasses {
			return nil, nil, false
		}
	}

	return gray, label, true
}

// GenerateBatch — generate n synthetic tiles.
func (g *SynthImageGenerator) GenerateBatch(src SynthSource, n int, rng *rand.Rand) (labels [][]uint8) {
	for i := 0; i < n; i++ {
		params := DefaultSynthParams(rng)
		_, label, ok := g.GenerateTile(src, params, rng)
		if !ok {
			continue
		}
		labels = append(labels, label)
	}
	return labels
}

// SaveTile — save tile as PNG (for verification).
func SaveTile(path string, img []uint8, label []uint8, w, h int) error {
	dir := filepath.Dir(path)
	if dir != "" {
		os.MkdirAll(dir, 0755)
	}

	// Save image
	imgImg := grayToImage(img, w, h)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	png.Encode(f, imgImg)

	// Save label as separate file
	if label != nil {
		labelPath := path[:len(path)-4] + "_label.png"
		labelImg := grayToImage(label, w, h)
		f2, err := os.Create(labelPath)
		if err != nil {
			return err
		}
		defer f2.Close()
		png.Encode(f2, labelImg)
	}

	return nil
}

// ─── Image helpers ───────────────────────────────────────────────────────

func imageToGray(img image.Image) []uint8 {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	gray := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			l := uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
			gray[y*w+x] = l
		}
	}
	return gray
}

func grayToImage(gray []uint8, w, h int) image.Image {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: gray[y*w+x]})
		}
	}
	return img
}

func cropImage(src image.Image, x0, y0, tw, th int) image.Image {
	bounds := src.Bounds()
	x0 = maxI(0, minI(x0, bounds.Dx()-tw))
	y0 = maxI(0, minI(y0, bounds.Dy()-th))

	img := image.NewGray(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			sx := x0 + x
			sy := y0 + y
			r, g, b, _ := src.At(sx, sy).RGBA()
			l := uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
			img.SetGray(x, y, color.Gray{Y: l})
		}
	}
	return img
}

func scaleImage(src image.Image, targetW, targetH int) image.Image {
	// Simple nearest-neighbor scale (fast, no external deps)
	srcBounds := src.Bounds()
	srcW := srcBounds.Dx()
	srcH := srcBounds.Dy()

	img := image.NewGray(image.Rect(0, 0, targetW, targetH))
	for y := 0; y < targetH; y++ {
		for x := 0; x < targetW; x++ {
			sx := (x * srcW) / targetW
			sy := (y * srcH) / targetH
			sx = maxI(0, minI(sx, srcW-1))
			sy = maxI(0, minI(sy, srcH-1))
			r, g, b, _ := src.At(sx, sy).RGBA()
			l := uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
			img.SetGray(x, y, color.Gray{Y: l})
		}
	}
	return img
}

// ─── Textured background (paper textures) ────────────────────────────────

// MixWithTexture — overlay music image on paper texture (MuSViT inkify).
// Uses image masking: music pixels on top, texture underneath.
func MixWithTexture(music []uint8, texture []uint8, w, h int, rng *rand.Rand) []uint8 {
	// Pick random offset into texture
	tx := rng.Intn(maxI(1, len(texture)/w-w))
	ty := rng.Intn(maxI(1, len(texture)/w-h))

	out := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			tIdx := (ty+y)*w + (tx + x)
			if tIdx >= len(texture) {
				tIdx = idx % len(texture)
			}
			// music=dark (low), texture=light (high)
			// Keep the darker of the two (music black on light paper)
			if music[idx] < texture[tIdx] {
				out[idx] = music[idx]
			} else {
				out[idx] = texture[tIdx]
			}
		}
	}
	return out
}

// OilPaint — simple oil painting filter (MuSViT inkify).
// Reduces local variance to simulate ink spread.
func OilPaint(src []uint8, w, h, radius int, rng *rand.Rand) []uint8 {
	out := make([]uint8, len(src))
	amt := rng.Float64() // 0-1: strength of oil painting

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Collect histogram of values in neighborhood
			hist := make([]int, 256)
			count := 0
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					ny, nx := y+dy, x+dx
					if ny >= 0 && ny < h && nx >= 0 && nx < w {
						v := src[ny*w+nx]
						hist[v]++
						count++
					}
				}
			}
			// Find mode (most frequent value)
			mode := uint8(0)
			modeCount := 0
			for v, c := range hist {
				if c > modeCount {
					modeCount = c
					mode = uint8(v)
				}
			}
			// Blend original with mode
			out[y*w+x] = uint8(float64(src[y*w+x])*(1-amt) + float64(mode)*amt)
		}
	}
	return out
}
