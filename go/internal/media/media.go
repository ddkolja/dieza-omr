// Package media provides shared image decoding, grayscale conversion, and
// page/preview rendering for PDFs and raster scores.
package media

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"dieza-omr/internal/filestore"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// DecodeImage opens and decodes JPEG, PNG, TIFF, or WebP images.
func DecodeImage(path string) (image.Image, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	img, format, err := image.Decode(f)
	if err != nil {
		return nil, "", fmt.Errorf("decode %s: %w", path, err)
	}
	return img, format, nil
}

// LoadGray decodes an image (JPEG, PNG, TIFF, or WebP) into 8-bit grayscale pixels.
func LoadGray(path string) ([]uint8, int, int, error) {
	img, _, err := DecodeImage(path)
	if err != nil {
		return nil, 0, 0, err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	gray := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			l := uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000 / 257)
			gray[y*w+x] = l
		}
	}
	return gray, w, h, nil
}

// RenderPDFPage renders a single PDF page with pdftoppm to outPath.
func RenderPDFPage(ctx context.Context, pdfPath string, page int, outPath string, dpi int, grayPNG bool) error {
	if page < 1 {
		return fmt.Errorf("invalid page %d", page)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	base := strings.TrimSuffix(outPath, filepath.Ext(outPath))
	var args []string
	if grayPNG || strings.EqualFold(filepath.Ext(outPath), ".png") {
		args = []string{"-gray", "-png"}
	} else {
		args = []string{"-jpeg"}
		if dpi >= 200 {
			args = append(args, "-jpegopt", "quality=90")
		}
	}
	args = append(args, "-singlefile", "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-r", strconv.Itoa(dpi), pdfPath, base)
	cmd := exec.CommandContext(ctx, "pdftoppm", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pdftoppm: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// RenderPreview generates a JPEG preview or thumbnail for a PDF or raster image.
func RenderPreview(ctx context.Context, sourcePath string, page int, outPath string, thumbnail bool) error {
	if filestore.IsPDFByMagic(sourcePath) {
		dpi := 150
		if thumbnail {
			dpi = 72
		}
		return RenderPDFPage(ctx, sourcePath, page, outPath, dpi, false)
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	img, _, err := DecodeImage(sourcePath)
	if err != nil {
		return err
	}

	targetW := 1200
	if thumbnail {
		targetW = 300
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	var dst image.Image = img
	if srcW > targetW && srcW > 0 && srcH > 0 {
		dstH := max(1, srcH*targetW/srcW)
		scaled := image.NewRGBA(image.Rect(0, 0, targetW, dstH))
		draw.BiLinear.Scale(scaled, scaled.Bounds(), img, b, draw.Over, nil)
		dst = scaled
	}

	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create preview dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".preview-*.jpg")
	if err != nil {
		return fmt.Errorf("create temp preview: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			// Best-effort cleanup of temp preview file on error.
			_ = os.Remove(tmpPath)
		}
	}()

	encErr := jpeg.Encode(tmp, dst, &jpeg.Options{Quality: 88})
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(encErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("encode preview: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("chmod preview: %w", err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("rename preview: %w", err)
	}
	cleanup = false
	return nil
}
