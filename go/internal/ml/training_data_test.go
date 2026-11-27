package ml

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTrainingPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(f, img)
	closeErr := f.Close()
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func trainingGray(w, h int, pixels ...byte) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	copy(img.Pix, pixels)
	return img
}

func TestLoadTrainingPair(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mask    image.Image
		wantErr string
	}{
		{"valid", trainingGray(2, 2, 0, 3, 23, 3), ""},
		{"dimension mismatch", trainingGray(1, 4, 0, 3, 23, 3), "dimensions"},
		{"invalid class", trainingGray(2, 2, 0, 3, 23, 24), "(1,1): class ID 24"},
		{"grayscale copy", trainingGray(2, 2, 0, 10, 23, 16), "identical"},
		{"palette", image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White}), "8-bit grayscale"},
		{"16-bit", image.NewGray16(image.Rect(0, 0, 2, 2)), "8-bit grayscale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pair := TrainingPair{ImagePath: filepath.Join(dir, "tile.png"), MaskPath: filepath.Join(dir, "tile_label.png")}
			writeTrainingPNG(t, pair.ImagePath, trainingGray(2, 2, 0, 10, 23, 16))
			writeTrainingPNG(t, pair.MaskPath, tc.mask)
			tile, err := pair.Load()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "tile_label.png") {
					t.Fatalf("Load error = %v, want %q and mask path", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tile.Width != 2 || tile.Height != 2 || !slices.Equal(tile.Gray, []byte{0, 10, 23, 16}) || !slices.Equal(tile.Labels, []byte{0, 3, 23, 3}) {
				t.Fatalf("decoded tile = %+v", tile)
			}
		})
	}
}

func TestInspectTrainingData(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b"} {
		writeTrainingPNG(t, filepath.Join(dir, sub, "tile.png"), trainingGray(2, 1, 255, 0))
		writeTrainingPNG(t, filepath.Join(dir, sub, "tile_label.png"), trainingGray(2, 1, 0, 23))
	}
	if err := os.WriteFile(filepath.Join(dir, "score.mxl"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := InspectTrainingData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pairs != 2 || got.ClassPixels[0] != 2 || got.ClassPixels[23] != 2 {
		t.Fatalf("summary = %+v", got)
	}
}

func TestInspectTrainingDataRejectsIncompleteDataset(t *testing.T) {
	for _, tc := range []struct{ name, file, want string }{
		{"no PNG", "score.mxl", "no PNG image/mask pairs"},
		{"missing mask", "orphan.png", "missing mask"},
		{"missing image", "orphan_label.png", "missing image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.file), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := InspectTrainingData(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("InspectTrainingData error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoadTrainingPairRejectsCorruptPNG(t *testing.T) {
	dir := t.TempDir()
	pair := TrainingPair{ImagePath: filepath.Join(dir, "tile.png"), MaskPath: filepath.Join(dir, "tile_label.png")}
	writeTrainingPNG(t, pair.ImagePath, trainingGray(1, 1, 255))
	writeTrainingPNG(t, pair.MaskPath, trainingGray(1, 1, 23))
	if err := os.Truncate(pair.MaskPath, 40); err != nil {
		t.Fatal(err)
	}
	if _, err := pair.Load(); err == nil || !strings.Contains(err.Error(), "tile_label.png") {
		t.Fatalf("Load error = %v", err)
	}
}
