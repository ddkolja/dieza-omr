package media

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/tiff"
)

func createTestImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if (x+y)%2 == 0 && x < w/2 {
				c = color.RGBA{10, 20, 30, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestLoadGrayAndRenderPreviewFormats(t *testing.T) {
	dir := t.TempDir()
	srcImg := createTestImage(400, 200)

	pngPath := filepath.Join(dir, "score.png")
	jpgPath := filepath.Join(dir, "score.jpg")
	tifPath := filepath.Join(dir, "score.tif")

	writeImg := func(path string, encode func(*os.File) error) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := encode(f); err != nil {
			t.Fatal(err)
		}
	}
	writeImg(pngPath, func(f *os.File) error { return png.Encode(f, srcImg) })
	writeImg(jpgPath, func(f *os.File) error { return jpeg.Encode(f, srcImg, &jpeg.Options{Quality: 95}) })
	writeImg(tifPath, func(f *os.File) error { return tiff.Encode(f, srcImg, nil) })

	for _, tc := range []struct {
		name  string
		path  string
		wantW int
		wantH int
	}{
		{"png", pngPath, 400, 200},
		{"jpg", jpgPath, 400, 200},
		{"tiff", tifPath, 400, 200},
		{"webp", filepath.Join("testdata", "sample.webp"), 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gray, w, h, err := LoadGray(tc.path)
			if err != nil {
				t.Fatalf("LoadGray(%s): %v", tc.path, err)
			}
			if w <= 0 || h <= 0 || len(gray) != w*h {
				t.Fatalf("unexpected dimensions %dx%d len=%d", w, h, len(gray))
			}
			if tc.wantW > 0 && (w != tc.wantW || h != tc.wantH) {
				t.Fatalf("got %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}

			outPreview := filepath.Join(dir, tc.name+"_thumb.jpg")
			if err := RenderPreview(context.Background(), tc.path, 1, outPreview, true); err != nil {
				t.Fatalf("RenderPreview(%s): %v", tc.path, err)
			}
			decImg, format, err := DecodeImage(outPreview)
			if err != nil {
				t.Fatalf("DecodeImage(preview): %v", err)
			}
			if format != "jpeg" {
				t.Fatalf("preview format = %q, want jpeg", format)
			}
			if decImg.Bounds().Dx() > 300 {
				t.Fatalf("thumbnail width = %d, want <= 300", decImg.Bounds().Dx())
			}
		})
	}
}
