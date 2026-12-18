package worker

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dieza"
	"dieza-omr/internal/engines"
	"dieza-omr/internal/filestore"
	"dieza-omr/internal/ml"
)

// EngineVersion — версия движка (engine_version в run).
const EngineVersion = "dieza-go-1.5"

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
			processed, err := w.processNext(ctx)
			if err != nil {
				log.Printf("process error: %v", err)
			}
			if processed {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(1 * time.Second):
			}
		}
	}
}

// processNext берёт и обрабатывает одну задачу.
// Возвращает processed=true, если задача была взята из очереди (независимо от исхода обработки).
func (w *Worker) processNext(ctx context.Context) (bool, error) {
	run, err := w.db.DequeueRun(ctx, w.workerID)
	if errors.Is(err, db.ErrNotFound) {
		return false, nil // нет задач
	}
	if err != nil {
		return false, fmt.Errorf("dequeue run: %w", err)
	}

	log.Printf("processing run %d for score %s (pages %v)", run.ID, run.ScoreID, run.Pages)

	score, err := w.db.GetScoreSource(ctx, run.ScoreID)
	if err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return true, fmt.Errorf("get score: %w", err)
	}

	runDir := filepath.Join(w.storagePath, "runs", strconv.FormatInt(run.ID, 10))
	if err := os.MkdirAll(runDir, 0755); err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return true, fmt.Errorf("create run dir: %w", err)
	}

	// Источники старого формата (<sha256> без расширения) домигрируются лениво:
	// внешние движки выбирают способ чтения по имени файла.
	migrated, err := filestore.Ensure(ctx, w.db, score.SourcePath)
	if err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return true, fmt.Errorf("migrate source: %w", err)
	}
	if migrated != score.SourcePath {
		log.Printf("source migrated: %s -> %s", score.SourcePath, migrated)
		score.SourcePath = migrated
	}

	if isOMRFile(score.SourcePath) {
		return true, w.processOMR(ctx, run.ID, score.SourcePath, score.Title, runDir)
	}

	switch engine := engines.Normalize(run.Engine); {
	case engines.IsExternal(engine):
		return true, w.processExternal(ctx, run, engine, score.SourcePath, runDir)
	}

	if err := checkModelAvailable(); err != nil {
		msg := "ML-модель не найдена: " + err.Error()
		w.complete(ctx, run.ID, "error", ptr(msg))
		return true, fmt.Errorf("%s", msg)
	}

	return true, w.processImage(ctx, run.ID, run.ScoreID, score.SourcePath, score.Title, run.Pages, runDir)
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
	overrides, _ := w.db.GetRunOverrides(ctx, runID)
	isPDF := isPDFByMagic(sourcePath)
	n := len(pages)
	if n == 0 {
		n = 1
	}

	var allResults []*ml.Result
	var allWarnings []string
	// lyrics.set_language(reset=True): состояние детекции языка текста создаётся ОДИН раз на
	// прогон и передаётся по указателю через все страницы подряд (LANG всегда 'auto' в
	// продукте — язык не выбирается пользователем, см. lyrics_ocr.go:LangState).
	langState := &ml.LangState{}
	outDir := filepath.Join(runDir, "combined")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")

	// Превью кэшируются рядом с исходником (preview_pN.jpg) — переиспользуем.
	previewDir := filepath.Dir(sourcePath)

	for i, page := range pages {
		if ctx.Err() != nil {
			w.complete(ctx, runID, "error", ptr("отменено"))
			return ctx.Err()
		}

		// 1. Страница в JPEG. 300 dpi: модель сегментации обучена на 300,
		// на 150-дпи превью нотные головки не находятся (0 нот на «Сосне»).
		// Новое имя файла, чтобы не переиспользовались старые 150-дпи превью
		// PDF: без потерь (gray PNG), как load_pages в Python (pdftoppm -gray -png): JPEG q90 портил тонкие ребра и
		// штили, и длительности читались неверно. Картинки-источники читаются как есть.
		pagePNG := filepath.Join(previewDir, fmt.Sprintf("preview300old_p%d.jpg", page))
		if isPDF {
			pagePNG = filepath.Join(previewDir, fmt.Sprintf("preview300gray_p%d.png", page))
		}
		if _, err := os.Stat(pagePNG); err != nil {
			if err := renderPage(sourcePath, page, pagePNG, isPDF, 300); err != nil {
				w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
				return fmt.Errorf("render page %d: %w", page, err)
			}
		}

		// 2. Grayscale
		gray, wImg, hImg, err := loadGray(pagePNG)
		if err != nil {
			w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
			return fmt.Errorf("load page %d: %w", page, err)
		}

		// 2a. Нормализация масштаба (как normalize_page в Python): сегментатор
		// обучен на межлинейке 20 px; на сыром dpi головы нот теряются
		gray, wImg, hImg = normalizeInterline(gray, wImg, hImg)

		// 2b. Ремонт тактовых черт на исходном изображении (engine_pre.barlines.repair,
		// задача 3/9): хоровая печать часто рисует черту только между станами (Mensurstrich)
		// или рваной линией — сегментация такую не видит внутри стана. Перерисовываем её
		// сплошной чертой через оба стана ДО сегментации, как в analyse_page (service.py).
		gray, barlineRep := ml.RepairBarlines(gray, wImg, hImg)

		// 3. U-Net inference (ONNX, tile-based)
		t0 := time.Now()
		cls, _, err := ml.PredictONNX(gray, hImg, wImg)
		if err != nil {
			w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: ML: %v", page, err)))
			return fmt.Errorf("predict page %d: %w", page, err)
		}
		log.Printf("run %d: page %d predicted in %s", runID, page, time.Since(t0).Round(time.Millisecond))

		// 4. Символы: U-Net классы → станы/аккорды/паузы/ключи (ml.Result) — реальный
		// ML-конвейер (pipeline.go), не промежуточный Sheet старого движка.
		clsGrid := ml.NewGrid8(wImg, hImg)
		clsGrid.Pix = cls
		res := ml.Extract(clsGrid, nil, gray)
		// 4b. Пост-обработка страницы (service.go, задача 2/9): разрезать/склеить
		// слитые системы рукописи, достроить головки, которые сеть не распознала
		// (fill_heads/recover_void_heads), и найти пропущенные тактовые черты/
		// репризы/вольты (bars.go, уже перенесён).
		grayGrid := ml.NewGrid8(wImg, hImg)
		grayGrid.Pix = gray
		dieza.AnalysePage(grayGrid, clsGrid, res, langState, i == 0)
		// 4c. Черты, которые repair() перерисовала только в разрыве между станами (задача
		// 3/9) — добавить как sysbars напрямую, раз сегментация их всё равно не завела
		// (scale=1.0: конвейер не масштабирует страницу под normalize_page).
		dieza.InjectGapBarlines(res, barlineRep, 1.0)
		if len(res.Systems) == 0 {
			allWarnings = append(allWarnings, fmt.Sprintf("страница %d: систем не найдено", page))
		}
		allResults = append(allResults, res)

		// 4d. Паспорт (passport.py:build, задача «run.passport никогда не записывается»):
		// структурное авторезюме ПЕРВОЙ страницы — для экрана подтверждения, который
		// показывается ДО полного распознавания всего произведения (app/static/ui.js:179).
		// Строится отдельно от основной сборки: BuildPassport заново прогоняет
		// build_measures/split_by_x/infer_meters/... только по этой одной странице (res),
		// не трогая allResults — полная сборка (dieza.RunPages ниже) по-прежнему строит
		// измерения по всем страницам заново, независимо от этого вызова.
		//
		// Статус run НЕ переводится в 'confirm' и не ждёт подтверждения: EnqueueRun
		// (go/internal/db/db.go) всегда создаёт run сразу в статусе 'queued', и нигде в
		// коде нет перехода в 'confirm' — несмотря на то, что миграция и edits.go это
		// допускают (архитектурный задел на будущее). app/static/ui.js:148 рендерит
		// passportForm только при status=='confirm', так что в текущем упрощённом продукте
		// этот экран сейчас недостижим НЕЗАВИСИМО от run.passport; заполнение run.passport
		// устраняет именно баг из этой задачи (столбец никогда не писался) и не трогает
		// отдельный архитектурный вопрос про статус 'confirm' — его сознательно не меняем
		// (риск сломать работающий воркер выше пользы).
		if i == 0 {
			if passport := dieza.BuildPassport([]*ml.Result{res}, langState.Detected); passport != nil {
				if pj, err := json.Marshal(passport); err != nil {
					log.Printf("run %d: marshal passport: %v", runID, err)
				} else if err := w.db.SetRunPassport(ctx, runID, string(pj)); err != nil {
					log.Printf("run %d: save passport: %v", runID, err)
				}
				w.fillScorePassport(ctx, scoreID, passport)
			}
		}

		// 5. Прогресс
		if err := w.db.SetRunProgress(ctx, runID, (i+1)*100/n); err != nil {
			log.Printf("run %d: save progress: %v", runID, err)
		}
		if err := w.savePageStatus(ctx, runID, page, "done", 0, 0, 0,
			float32(time.Since(started).Seconds())/float32(i+1), allWarnings); err != nil {
			log.Printf("save page status: %v", err)
		}
	}

	// 6. Сборка Score → MusicXML (pipeline.go: build_measures/split_by_x/repair_rhythm/align_rhythm)
	hasSystems := false
	for _, res := range allResults {
		if len(res.Systems) > 0 {
			hasSystems = true
			break
		}
	}
	if !hasSystems {
		msg := "no systems produced: на страницах не найдено систем (нотных станах)"
		w.complete(ctx, runID, "error", ptr(msg))
		return fmt.Errorf("%s", msg)
	}

	w.applyScoreHeader(ctx, scoreID, allResults)
	rep, err := dieza.RunPages(allResults, outPath, title)
	if err != nil {
		w.complete(ctx, runID, "error", ptr(fmt.Sprintf("сборка MusicXML: %v", err)))
		return fmt.Errorf("run pages: %w", err)
	}
	log.Printf("run %d: %s", runID, rep.Summary())

	// ручной размер из паспорта перекрывает вычисленный движком
	if overrides != nil && overrides.Time != nil && *overrides.Time != "" {
		if err := overrideMeter(outPath, *overrides.Time); err != nil {
			log.Printf("run %d: override meter: %v", runID, err)
		}
	}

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
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	if err := w.db.AddExport(ctx, runID, "musicxml", outPath, hash); err != nil {
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}

	if err := w.db.SetRunProgress(ctx, runID, 100); err != nil {
		log.Printf("run %d: save progress: %v", runID, err)
	}
	w.complete(ctx, runID, "done", nil)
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
		if strings.HasSuffix(outPath, ".png") {
			base := strings.TrimSuffix(outPath, ".png")
			cmd = exec.Command("pdftoppm", "-gray", "-png", "-singlefile",
				"-f", fmt.Sprintf("%d", page), "-l", fmt.Sprintf("%d", page),
				"-r", fmt.Sprintf("%d", dpi), sourcePath, base)
		} else {
			base := strings.TrimSuffix(outPath, ".jpg")
			cmd = exec.Command("pdftoppm", "-jpeg", "-jpegopt", "quality=90", "-singlefile",
				"-f", fmt.Sprintf("%d", page), "-l", fmt.Sprintf("%d", page),
				"-r", fmt.Sprintf("%d", dpi), sourcePath, base)
		}
	} else {
		return copyFile(sourcePath, outPath)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, string(out))
	}
	return nil
}

// copyFile копирует файл средствами os/io — без внешней утилиты cp, которой нет на Windows.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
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

// overrideMeter заменяет вычисленный размер на заданный пользователем во всём файле.
func overrideMeter(path, meter string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	parts := strings.SplitN(meter, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("размер %q: ожидается вид 3/4", meter)
	}
	out := meterRe.ReplaceAllStringFunc(string(data), func(m string) string {
		return "<beats>" + parts[0] + "</beats><beat-type>" + parts[1] + "</beat-type>"
	})
	return os.WriteFile(path, []byte(out), 0644)
}

var meterRe = regexp.MustCompile(`<beats>[^<]*</beats><beat-type>[^<]*</beat-type>`)

// normalizeInterline масштабирует страницу так, чтобы межлинейка стала 20 px
// (ml.TargetIL) — как normalize_page в Python: сегментатор обучен на этом масштабе.
// На сыром dpi головы нот теряются (на 150 dpi — все).
func normalizeInterline(gray []uint8, w, h int) ([]uint8, int, int) {
	out, nw, nh, f, il := ml.NormalizePage(gray, w, h)
	log.Printf("normalize: interline %.2f -> %.0f (x%.4f), страница %dx%d -> %dx%d", il, ml.TargetIL, f, w, h, nw, nh)
	return out, nw, nh
}

// processOMR — полный конвейер dieza_engine над файлом .omr.
func (w *Worker) processOMR(ctx context.Context, runID int64, sourcePath, title, runDir string) error {
	started := time.Now()
	outDir := filepath.Join(runDir, "combined")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")

	report, err := dieza.Run(sourcePath, outPath, title)
	if err != nil {
		w.complete(ctx, runID, "error", ptr(err.Error()))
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
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}
	if err := w.db.AddExport(ctx, runID, "musicxml", outPath, hash); err != nil {
		w.complete(ctx, runID, "error", ptr(err.Error()))
		return err
	}

	w.complete(ctx, runID, "done", nil)
	log.Printf("run %d completed in %s: %d measures, %d mismatched voices",
		runID, time.Since(started).Round(time.Millisecond), report.Measures, report.DurationMismatch)
	return nil
}

// savePageStatus сохраняет статус страницы в БД.
func (w *Worker) savePageStatus(ctx context.Context, runID int64, page int, status string, measures, badMeasures, notes int, seconds float32, warnings []string) error {
	warningsJSON, _ := json.Marshal(warnings)
	return w.db.SavePageStatus(ctx, db.PageStatus{
		RunID: runID, Page: page, Status: status, Measures: measures, BadMeasures: badMeasures,
		Notes: notes, Seconds: seconds, WarningsJSON: string(warningsJSON),
	})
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

// complete отмечает запуск завершённым; сбой БД логируется, иначе запуск тихо останется в running.
func (w *Worker) complete(ctx context.Context, runID int64, status string, errMsg *string) {
	if err := w.db.CompleteRun(ctx, runID, status, errMsg); err != nil {
		log.Printf("run %d: complete as %s failed: %v", runID, status, err)
	}
}
