// Package ingest конвертирует PDF/изображения в страницы для обработки.
package ingest

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
)

// Page представляет одну страницу для распознавания.
type Page struct {
	Number   int
	Image    image.Image
	FilePath string
}

// Ingest конвертирует PDF или изображение в страницы.
func Ingest(inputPath, outputDir string) ([]Page, error) {
	// Определяем формат по содержимому файла
	format, err := detectFormat(inputPath)
	if err != nil {
		return nil, fmt.Errorf("detect format: %w", err)
	}

	switch format {
	case "pdf":
		return ingestPDF(inputPath, outputDir)
	case "png":
		return ingestImage(inputPath, outputDir)
	default:
		return nil, fmt.Errorf("unsupported format: %s", format)
	}
}

// detectFormat определяет формат файла по содержимому.
func detectFormat(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Читаем первые 8 байт для определения формата
	buf := make([]byte, 8)
	if _, err := f.Read(buf); err != nil {
		return "", err
	}

	// PDF начинается с %PDF
	if string(buf[:4]) == "%PDF" {
		return "pdf", nil
	}

	// PNG начинается с 89 50 4E 47
	if buf[0] == 0x89 && buf[1] == 0x50 && buf[2] == 0x4E && buf[3] == 0x47 {
		return "png", nil
	}

	// JPEG начинается с FF D8 FF
	if buf[0] == 0xFF && buf[1] == 0xD8 && buf[2] == 0xFF {
		return "jpeg", nil
	}

	return "", fmt.Errorf("unknown format")
}

// ingestPDF конвертирует PDF в страницы через pdftoppm.
func ingestPDF(pdfPath, outputDir string) ([]Page, error) {
	// Проверяем наличие pdftoppm
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return nil, fmt.Errorf("pdftoppm not found: install poppler-utils")
	}

	// Конвертируем PDF в PNG с разрешением 300 DPI
	pattern := filepath.Join(outputDir, "page")
	cmd := exec.Command("pdftoppm", "-png", "-r", "300", pdfPath, pattern)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pdftoppm failed: %w", err)
	}

	// Находим созданные файлы
	matches, err := filepath.Glob(filepath.Join(outputDir, "page-*.png"))
	if err != nil || len(matches) == 0 {
		return nil, fmt.Errorf("no pages generated")
	}

	// Загружаем изображения
	var pages []Page
	for i, match := range matches {
		img, err := loadPNG(match)
		if err != nil {
			return nil, fmt.Errorf("load page %d: %w", i+1, err)
		}
		pages = append(pages, Page{
			Number:   i + 1,
			Image:    img,
			FilePath: match,
		})
	}

	return pages, nil
}

// ingestImage загружает одно изображение как одну страницу.
func ingestImage(imgPath, outputDir string) ([]Page, error) {
	img, err := loadImage(imgPath)
	if err != nil {
		return nil, fmt.Errorf("load image: %w", err)
	}

	// Копируем в outputDir для единообразия
	destPath := filepath.Join(outputDir, "page-1.png")
	if err := savePNG(img, destPath); err != nil {
		return nil, fmt.Errorf("save page: %w", err)
	}

	return []Page{{
		Number:   1,
		Image:    img,
		FilePath: destPath,
	}}, nil
}

// loadPNG загружает PNG изображение.
func loadPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

// savePNG сохраняет PNG изображение.
func savePNG(img image.Image, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// loadImage загружает изображение любого формата.
func loadImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	return img, err
}

// ToGrayscale конвертирует изображение в градации серого.
func ToGrayscale(img image.Image) *image.Gray {
	bounds := img.Bounds()
	gray := image.NewGray(bounds)

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			//_weighted average для grayscale
			lum := (19595*r + 38470*g + 7471*b + 1<<15) >> 24
			gray.SetGray(x, y, color.Gray{Y: uint8(lum)})
		}
	}

	return gray
}

// Binarize применяет бинаризацию (Otsu's method).
func Binarize(gray *image.Gray, threshold uint8) *image.Gray {
	bounds := gray.Bounds()
	binary := image.NewGray(bounds)

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			v := gray.GrayAt(x, y).Y
			if v > threshold {
				binary.SetGray(x, y, color.Gray{Y: 255})
			} else {
				binary.SetGray(x, y, color.Gray{Y: 0})
			}
		}
	}

	return binary
}

// DetectStaves детектирует нотные станы на изображении.
// Возвращает Y-координаты линий станов.
func DetectStaves(binary *image.Gray) []int {
	bounds := binary.Bounds()
	height := bounds.Max.Y - bounds.Min.Y

	// Подсчитываем чёрные пиксели по каждой строке
	rowCounts := make([]int, height)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if binary.GrayAt(x, y).Y == 0 {
				rowCounts[y]++
			}
		}
	}

	// Находим строки с высокой плотностью (горизонтальные линии)
	var staves []int
	threshold := bounds.Dx() / 10 // 10% ширины
	for y := 0; y < height; y++ {
		if rowCounts[y] > threshold {
			staves = append(staves, y)
		}
	}

	return staves
}
