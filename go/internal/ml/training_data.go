package ml

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const trainingMaskSuffix = "_label.png"
const maxTrainingPixels = 16 * 1024 * 1024

// TrainingPair is an aligned input image and a dense class-ID mask.
type TrainingPair struct {
	ImagePath, MaskPath string
}

// TrainingTile stores unpadded, row-major grayscale bytes and class IDs.
type TrainingTile struct {
	Width, Height int
	Gray, Labels  []uint8
}

// Load decodes a pair without resizing, color conversion, or label scaling.
func (p TrainingPair) Load() (TrainingTile, error) {
	gray, err := readTrainingPNG(p.ImagePath)
	if err != nil {
		return TrainingTile{}, fmt.Errorf("image %q: %w", p.ImagePath, err)
	}
	mask, err := readTrainingPNG(p.MaskPath)
	if err != nil {
		return TrainingTile{}, fmt.Errorf("mask %q: %w", p.MaskPath, err)
	}
	if gray.Rect != mask.Rect {
		return TrainingTile{}, fmt.Errorf("mask %q: dimensions %v do not match image %q dimensions %v", p.MaskPath, mask.Rect.Size(), p.ImagePath, gray.Rect.Size())
	}
	// PNG decodes grayscale into a contiguous *image.Gray with origin (0,0).
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	for i, label := range mask.Pix {
		if label >= NClasses {
			return TrainingTile{}, fmt.Errorf("mask %q at (%d,%d): class ID %d outside [0,%d]", p.MaskPath, i%w, i/w, label, NClasses-1)
		}
	}
	// Reject grayscale copies even when every byte happens to be <24.
	if bytes.Equal(gray.Pix, mask.Pix) {
		return TrainingTile{}, fmt.Errorf("mask %q: pixels identical to image %q (not independent labels)", p.MaskPath, p.ImagePath)
	}
	return TrainingTile{Width: w, Height: h, Gray: gray.Pix, Labels: mask.Pix}, nil
}

func readTrainingPNG(path string) (*image.Gray, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Go's decoder expands 1/2/4-bit PNGs into grayscale bytes; we need
	// the stored bytes to be the IDs, so require 8 bits explicitly in IHDR.
	var header [26]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	if string(header[12:16]) != "IHDR" || header[24] != 8 || header[25] != 0 {
		return nil, fmt.Errorf("expected an 8-bit grayscale PNG")
	}
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxTrainingPixels/cfg.Height {
		return nil, fmt.Errorf("dimensions %dx%d exceed limit of %d pixels", cfg.Width, cfg.Height, maxTrainingPixels)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	gray, ok := img.(*image.Gray)
	if !ok {
		return nil, fmt.Errorf("expected opaque 8-bit grayscale PNG")
	}
	return gray, nil
}

// TrainingDataSummary reports structural coverage, not annotation quality.
type TrainingDataSummary struct {
	Pairs       int
	ClassPixels [NClasses]uint64
}

// InspectTrainingData scans a dedicated directory in lexical walk order. Every
// .png must belong to a pair (tile.png, tile_label.png) in the same directory.
// Non-PNG files are ignored. It decodes one pair at a time and returns no
// summary on failure, so a broken dataset cannot appear partially accepted.
func InspectTrainingData(root string) (TrainingDataSummary, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return TrainingDataSummary{}, err
	}
	if !info.IsDir() {
		return TrainingDataSummary{}, fmt.Errorf("%q is not a directory", root)
	}
	files := make(map[string]bool)
	var paths []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".png" {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%q: not a regular PNG file", path)
		}
		files[path] = true
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return TrainingDataSummary{}, err
	}
	var summary TrainingDataSummary
	for _, path := range paths {
		if stem, isMask := strings.CutSuffix(path, trainingMaskSuffix); isMask {
			if strings.HasSuffix(stem+".png", trainingMaskSuffix) || !files[stem+".png"] {
				return TrainingDataSummary{}, fmt.Errorf("mask %q: missing image %q (the _label suffix is reserved for masks)", path, stem+".png")
			}
			continue
		}
		mask := strings.TrimSuffix(path, ".png") + trainingMaskSuffix
		if !files[mask] {
			return TrainingDataSummary{}, fmt.Errorf("image %q: missing mask %q", path, mask)
		}
		tile, err := (TrainingPair{ImagePath: path, MaskPath: mask}).Load()
		if err != nil {
			return TrainingDataSummary{}, err
		}
		summary.Pairs++
		for _, label := range tile.Labels {
			summary.ClassPixels[label]++
		}
	}
	if summary.Pairs == 0 {
		return TrainingDataSummary{}, fmt.Errorf("%q: no PNG image/mask pairs (expected tile.png + tile_label.png)", root)
	}
	return summary, nil
}
