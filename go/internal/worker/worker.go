package worker

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dieza"
	"dieza-omr/internal/ml"
)

// EngineVersion — версия движка (engine_version в run).
const EngineVersion = "dieza-go-1.1"

// Worker обрабатывает задачи распознавания.
type Worker struct {
	db          *db.DB
	workerID    string
	storagePath string
}

func New(db *db.DB, workerID, storagePath string) *Worker {
	if storagePath == "" {
		storagePath = "/var/lib/dieza-omr"
	}
	return &Worker{
		db:          db,
		workerID:    workerID,
		storagePath: storagePath,
	}
}

// Run запускает главный цикл обработки задач.
func (w *Worker) Run(ctx context.Context) {
	log.Printf("worker %s started, engine %s", w.workerID, EngineVersion)

	for {
		select {
		case <-ctx.Done():
			log.Printf("worker %s stopping", w.workerID)
			return
		default:
			if err := w.processNext(ctx); err != nil {
				log.Printf("process error: %v", err)
			}
			time.Sleep(1 * time.Second)
		}
	}
}

// processNext берёт и обрабатывает одну задачу.
func (w *Worker) processNext(ctx context.Context) error {
	run, err := w.db.DequeueRun(ctx, w.workerID)
	if err != nil {
		return nil // нет задач
	}

	log.Printf("processing run %d for score %s (pages %v)", run.ID, run.ScoreID, run.Pages)

	var score struct {
		SourcePath string
		Title      string
	}
	err = w.db.Pool().QueryRow(ctx,
		`SELECT source_path, title FROM score WHERE id = $1`,
		run.ScoreID).Scan(&score.SourcePath, &score.Title)
	if err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return fmt.Errorf("get score: %w", err)
	}

	runDir := filepath.Join(w.storagePath, "runs", strconv.FormatInt(run.ID, 10))
	if err := os.MkdirAll(runDir, 0755); err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return fmt.Errorf("create run dir: %w", err)
	}

	if isOMRFile(score.SourcePath) {
		return w.processOMR(ctx, run.ID, score.SourcePath, score.Title, runDir)
	}

	if err := checkModelAvailable(); err != nil {
		msg := "ML-модель не найдена: " + err.Error()
		w.db.CompleteRun(ctx, run.ID, "error", ptr(msg))
		return fmt.Errorf("%s", msg)
	}

	return w.processImage(ctx, run.ID, run.ScoreID, score.SourcePath, score.Title, run.Pages, runDir)
}

// checkModelAvailable — модель существует на диске.
func checkModelAvailable() error {
	modelPath := os.Getenv("OMR_MODEL_PATH")
	if modelPath == "" {
		modelPath = "models/dieza-unet-v3.onnx"
		if _, err := os.Stat(modelPath); err != nil {
			execPath, _ := os.Executable()
			modelPath = filepath.Join(filepath.Dir(execPath), "..", "models", "dieza-unet-v3.onnx")
		}
	}
	if _, err := os.Stat(modelPath); err != nil {
		return fmt.Errorf("файл %s: %v", modelPath, err)
	}
	return nil
}

// isOMRFile — .omr это zip с каталогами sheet#N.
func isOMRFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return false
	}
	for _, zf := range z.File {
		name := zf.Name
		if i := strings.Index(name, "/"); i > 0 && strings.HasPrefix(name[:i], "sheet#") {
			return true
		}
	}
	return false
}

// processImage — PDF/картинки: страница → JPEG → U-Net (ONNX) → символы → Sheet → MusicXML.
func (w *Worker) processImage(ctx context.Context, runID int64, scoreID, sourcePath, title string, pages []int, runDir string) error {
	started := time.Now()
	isPDF := isPDFByMagic(sourcePath)
	n := len(pages)
	if n == 0 {
		n = 1
	}

	var allSheets []*dieza.Sheet
	var allWarnings []string
	outDir := filepath.Join(runDir, "combined")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")

	// Превью кэшируются рядом с исходником (preview_pN.jpg) — переиспользуем.
	previewDir := filepath.Dir(sourcePath)

	for i, page := range pages {
		if ctx.Err() != nil {
			w.db.CompleteRun(ctx, runID, "error", ptr("отменено"))
			return ctx.Err()
		}

		// 1. Страница в JPEG
		pagePNG := filepath.Join(previewDir, fmt.Sprintf("preview_p%d.jpg", page))
		if _, err := os.Stat(pagePNG); err != nil {
			if err := renderPage(sourcePath, page, pagePNG, isPDF, 150); err != nil {
				w.db.CompleteRun(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
				return fmt.Errorf("render page %d: %w", page, err)
			}
		}

		// 2. Grayscale
		gray, wImg, hImg, err := loadGray(pagePNG)
		if err != nil {
			w.db.CompleteRun(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
			return fmt.Errorf("load page %d: %w", page, err)
		}

		// 3. U-Net inference (ONNX, tile-based)
		t0 := time.Now()
		cls, _, err := ml.PredictONNX(gray, hImg, wImg)
		if err != nil {
			w.db.CompleteRun(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: ML: %v", page, err)))
			return fmt.Errorf("predict page %d: %w", page, err)
		}
		log.Printf("run %d: page %d predicted in %s", runID, page, time.Since(t0).Round(time.Millisecond))

		// 4. Символы → Sheet
		clsGrid := ml.NewGrid8(wImg, hImg)
		clsGrid.Pix = cls
		sheets := dieza.ResultFromImage(clsGrid, gray, wImg, hImg)
		if len(sheets) == 0 {
			allWarnings = append(allWarnings, fmt.Sprintf("страница %d: систем не найдено", page))
		}
		for _, sh := range sheets {
			sh.Number = page
			allSheets = append(allSheets, sh)
		}

		// 5. Прогресс
		w.db.Pool().Exec(ctx, `UPDATE run SET progress = $2 WHERE id = $1`,
			runID, int16((i+1)*100/n))
		if err := w.savePageStatus(ctx, runID, page, "done", 0, 0, 0,
			float32(time.Since(started).Seconds())/float32(i+1), allWarnings); err != nil {
			log.Printf("save page status: %v", err)
		}
	}

	// 6. Сборка Score → MusicXML
	if len(allSheets) == 0 {
		msg := "no sheets produced: на страницах не найдено систем (нотных станах)"
		w.db.CompleteRun(ctx, runID, "error", ptr(msg))
		return fmt.Errorf("%s", msg)
	}

	rep, err := dieza.RunSheets(allSheets, outPath, title)
	if err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(fmt.Sprintf("сборка MusicXML: %v", err)))
		return fmt.Errorf("run sheets: %w", err)
	}
	log.Printf("run %d: %s", runID, rep.Summary())

	// Статистика по страницам
	for _, p := range rep.Pages {
		if err := w.savePageStatus(ctx, runID, p.Page, "done", p.Measures, 0, p.Notes,
			float32(time.Since(started).Seconds())/float32(len(rep.Pages)+1), rep.Warnings); err != nil {
			log.Printf("save page status: %v", err)
		}
	}

	// 7. Экспорт
	hash, err := fileSHA256(outPath)
	if err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	if _, err := w.db.Pool().Exec(ctx,
		`INSERT INTO export (run_id, kind, path, sha256)
		 VALUES ($1, 'musicxml', $2, decode($3, 'hex'))`,
		runID, outPath, hash); err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}

	w.db.Pool().Exec(ctx, `UPDATE run SET progress = 100 WHERE id = $1`, runID)
	w.db.CompleteRun(ctx, runID, "done", nil)
	log.Printf("run %d completed in %s: %d measures, %d mismatched voices",
		runID, time.Since(started).Round(time.Millisecond), rep.Measures, rep.DurationMismatch)
	return nil
}

// isPDFByMagic — файл в хранилище лежит без расширения, определяем тип по магическим байтам.
func isPDFByMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 5)
	if _, err := f.Read(buf); err != nil {
		return false
	}
	return string(buf) == "%PDF-"
}

// renderPage — PDF → JPEG (pdftoppm) или копия изображения.
func renderPage(sourcePath string, page int, outPath string, isPDF bool, dpi int) error {
	var cmd *exec.Cmd
	if isPDF {
		base := strings.TrimSuffix(outPath, ".jpg")
		cmd = exec.Command("pdftoppm", "-jpeg", "-jpegopt", "quality=90", "-singlefile",
			"-f", fmt.Sprintf("%d", page), "-l", fmt.Sprintf("%d", page),
			"-r", fmt.Sprintf("%d", dpi), sourcePath, base)
	} else {
		cmd = exec.Command("cp", sourcePath, outPath)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, string(out))
	}
	return nil
}

// loadGray читает изображение (JPEG/PNG) в grayscale []uint8.
func loadGray(path string) ([]uint8, int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()

	var img image.Image
	if strings.EqualFold(filepath.Ext(path), ".png") {
		img, err = png.Decode(f)
	} else {
		img, err = jpeg.Decode(f)
		if err != nil {
			f.Seek(0, 0)
			var format string
			img, format, err = image.Decode(f)
			_ = format
		}
	}
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode %s: %w", path, err)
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

// processOMR — полный конвейер dieza_engine над файлом .omr.
func (w *Worker) processOMR(ctx context.Context, runID int64, sourcePath, title, runDir string) error {
	started := time.Now()
	outDir := filepath.Join(runDir, "combined")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")

	report, err := dieza.Run(sourcePath, outPath, title)
	if err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return fmt.Errorf("dieza run: %w", err)
	}
	log.Printf("run %d: %s", runID, report.Summary())

	// статистика по страницам
	for _, p := range report.Pages {
		if err := w.savePageStatus(ctx, runID, p.Page, "done", p.Measures, 0, p.Notes,
			float32(time.Since(started).Seconds())/float32(len(report.Pages)+1), report.Warnings); err != nil {
			return err
		}
	}

	// экспорт
	hash, err := fileSHA256(outPath)
	if err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	if _, err := w.db.Pool().Exec(ctx,
		`INSERT INTO export (run_id, kind, path, sha256)
		 VALUES ($1, 'musicxml', $2, decode($3, 'hex'))`,
		runID, outPath, hash); err != nil {
		w.db.CompleteRun(ctx, runID, "error", ptr(err.Error()))
		return err
	}

	w.db.CompleteRun(ctx, runID, "done", nil)
	log.Printf("run %d completed in %s: %d measures, %d mismatched voices",
		runID, time.Since(started).Round(time.Millisecond), report.Measures, report.DurationMismatch)
	return nil
}

// savePageStatus сохраняет статус страницы в БД.
func (w *Worker) savePageStatus(ctx context.Context, runID int64, page int, status string, measures, badMeasures, notes int, seconds float32, warnings []string) error {
	warningsJSON, _ := json.Marshal(warnings)
	_, err := w.db.Pool().Exec(ctx,
		`INSERT INTO run_page (run_id, page, status, measures, bad_measures, notes, seconds, warnings)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (run_id, page) DO UPDATE SET
		   status = EXCLUDED.status,
		   measures = EXCLUDED.measures,
		   bad_measures = EXCLUDED.bad_measures,
		   notes = EXCLUDED.notes,
		   seconds = EXCLUDED.seconds,
		   warnings = EXCLUDED.warnings`,
		runID, page, status, measures, badMeasures, notes, seconds, warningsJSON)
	return err
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func ptr(s string) *string {
	return &s
}
