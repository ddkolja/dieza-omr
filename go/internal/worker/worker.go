package worker

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dieza"
	"dieza-omr/internal/engines"
	"dieza-omr/internal/filestore"
	"dieza-omr/internal/media"
	"dieza-omr/internal/ml"
)

// EngineVersion — версия движка (engine_version в run).
const EngineVersion = "dieza-go-1.5"

type workerDB interface {
	filestore.SourceRepointer
	DequeueRun(ctx context.Context, workerID string) (*db.Run, error)
	GetScoreSource(ctx context.Context, scoreID string) (*db.ScoreSource, error)
	GetRunOverrides(ctx context.Context, runID int64) (*db.Overrides, error)
	SetRunPassport(ctx context.Context, runID int64, passportJSON string) error
	SetRunProgress(ctx context.Context, runID int64, progress int) error
	SavePageStatus(ctx context.Context, p db.PageStatus) error
	AddExport(ctx context.Context, runID int64, kind, path, sha256Hex string) error
	CompleteRun(ctx context.Context, runID int64, status string, errMsg *string) error
	FillScorePassport(ctx context.Context, scoreID, composer, lyricist, tempo string) error
	GetScoreAuthors(ctx context.Context, scoreID string) (composer, lyricist *string, err error)
}

// Worker обрабатывает задачи распознавания.
type Worker struct {
	db          workerDB
	workerID    string
	storagePath string
}

func New(database *db.DB, workerID, storagePath string) *Worker {
	if storagePath == "" {
		storagePath = "/var/lib/dieza-omr"
	}
	var store workerDB
	if database != nil {
		store = database
	}
	return &Worker{
		db:          store,
		workerID:    workerID,
		storagePath: storagePath,
	}
}

func (w *Worker) log() *slog.Logger {
	return slog.Default().With(slog.String("worker_id", w.workerID))
}

func (w *Worker) logRun(runID int64) *slog.Logger {
	return w.log().With(slog.Int64("run_id", runID))
}

func (w *Worker) logPage(runID int64, page int) *slog.Logger {
	return w.logRun(runID).With(slog.Int("page", page))
}

// Run запускает главный цикл обработки задач.
func (w *Worker) Run(ctx context.Context) {
	w.log().Info("worker started", "engine", EngineVersion)

	for {
		select {
		case <-ctx.Done():
			w.log().Info("worker stopping")
			return
		default:
			processed, err := w.processNext(ctx)
			if err != nil {
				if ctx.Err() != nil {
					w.log().Info("worker stopping")
					return
				}
				w.log().Error("process error", "err", err)
			}
			if processed {
				continue
			}
			select {
			case <-ctx.Done():
				w.log().Info("worker stopping")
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

	w.logRun(run.ID).Info("processing run", "score_id", run.ScoreID, "pages", run.Pages)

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
		w.logRun(run.ID).Info("source migrated", "old_path", score.SourcePath, "new_path", migrated)
		score.SourcePath = migrated
	}

	if isOMRFile(score.SourcePath) {
		return true, w.processOMR(ctx, run.ID, score.SourcePath, score.Title, runDir)
	}

	switch engine := engines.Normalize(run.Engine); {
	case engines.IsExternal(engine):
		return true, w.processExternal(ctx, run, engine, score.SourcePath, runDir)
	}

	if err := ml.CheckModelAvailable(); err != nil {
		msg := "ML-модель не найдена: " + err.Error()
		w.complete(ctx, run.ID, "error", ptr(msg))
		return true, fmt.Errorf("%s", msg)
	}

	return true, w.processImage(ctx, run.ID, run.ScoreID, score.SourcePath, score.Title, run.Pages, runDir)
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

// processImage — PDF/картинки: страница → gray → U-Net (ONNX) → символы → Sheet → MusicXML.
func (w *Worker) processImage(ctx context.Context, runID int64, scoreID, sourcePath, title string, pages []int, runDir string) error {
	started := time.Now()
	overrides, err := w.db.GetRunOverrides(ctx, runID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		w.logRun(runID).Warn("load run overrides failed", "err", err)
	}
	isPDF := filestore.IsPDFByMagic(sourcePath)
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

		// 1-2. Рендер PDF-страницы (300 dpi gray PNG) и декодирование в grayscale;
		// растровые изображения (PNG/JPEG/TIFF/WebP) декодируются напрямую без промежуточной копии.
		var gray []uint8
		var wImg, hImg int
		if isPDF {
			pagePNG := filepath.Join(previewDir, fmt.Sprintf("preview300gray_p%d.png", page))
			if _, statErr := os.Stat(pagePNG); statErr != nil {
				if err := media.RenderPDFPage(ctx, sourcePath, page, pagePNG, 300, true); err != nil {
					w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
					return fmt.Errorf("render page %d: %w", page, err)
				}
			}
			gray, wImg, hImg, err = media.LoadGray(pagePNG)
		} else {
			gray, wImg, hImg, err = media.LoadGray(sourcePath)
		}
		if err != nil {
			w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: %v", page, err)))
			return fmt.Errorf("load page %d: %w", page, err)
		}

		// 2a. Нормализация масштаба (как normalize_page в Python): сегментатор
		// обучен на межлинейке 20 px; на сыром dpi головы нот теряются
		gray, wImg, hImg = w.normalizeInterline(runID, page, gray, wImg, hImg)

		// 2b. Ремонт тактовых черт на исходном изображении (engine_pre.barlines.repair,
		// задача 3/9): хоровая печать часто рисует черту только между станами (Mensurstrich)
		// или рваной линией — сегментация такую не видит внутри стана. Перерисовываем её
		// сплошной чертой через оба стана ДО сегментации, как в analyse_page (service.py).
		gray, barlineRep := ml.RepairBarlines(gray, wImg, hImg)

		// 3. U-Net inference (ONNX, tile-based, с проверкой ctx.Done между тайлами)
		t0 := time.Now()
		cls, _, err := ml.PredictONNX(ctx, gray, hImg, wImg)
		if err != nil {
			if ctx.Err() != nil {
				w.complete(ctx, runID, "error", ptr("отменено"))
				return err
			}
			w.complete(ctx, runID, "error", ptr(fmt.Sprintf("страница %d: ML: %v", page, err)))
			return fmt.Errorf("predict page %d: %w", page, err)
		}
		w.logPage(runID, page).Info("page predicted", "duration_ms", time.Since(t0).Round(time.Millisecond).Milliseconds())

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

		// 4d. Паспорт первой страницы: сохраняется в run.passport для отображения
		// в верхней панели после распознавания (fillPassport в ui.js) и заполнения
		// пустых полей score. Отдельная блокирующая стадия подтверждения 'confirm'
		// удалена (пользователь правит паспорт и переопределения size/key прямо в панели).
		if i == 0 {
			if passport := dieza.BuildPassport([]*ml.Result{res}, langState.Detected); passport != nil {
				if pj, err := json.Marshal(passport); err != nil {
					w.logPage(runID, page).Warn("marshal passport failed", "err", err)
				} else if err := w.db.SetRunPassport(ctx, runID, string(pj)); err != nil {
					w.logPage(runID, page).Warn("save passport failed", "err", err)
				}
				w.fillScorePassport(ctx, scoreID, passport)
			}
		}

		// 5. Прогресс
		if err := w.db.SetRunProgress(ctx, runID, (i+1)*100/n); err != nil {
			w.logPage(runID, page).Warn("save progress failed", "err", err)
		}
		if err := w.savePageStatus(ctx, runID, page, "done", 0, 0, 0,
			float32(time.Since(started).Seconds())/float32(i+1), allWarnings); err != nil {
			w.logPage(runID, page).Warn("save page status failed", "err", err)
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
	w.logRun(runID).Info("run assembled", "summary", rep.Summary())

	// ручной размер из паспорта перекрывает вычисленный движком
	if overrides != nil && overrides.Time != nil && *overrides.Time != "" {
		if err := overrideMeter(outPath, *overrides.Time); err != nil {
			w.logRun(runID).Warn("override meter failed", "err", err)
		}
	}

	// Статистика по страницам
	for _, p := range rep.Pages {
		if err := w.savePageStatus(ctx, runID, p.Page, "done", p.Measures, 0, p.Notes,
			float32(time.Since(started).Seconds())/float32(len(rep.Pages)+1), rep.Warnings); err != nil {
			w.logPage(runID, p.Page).Warn("save page status failed", "err", err)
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
		w.logRun(runID).Warn("save progress failed", "err", err)
	}
	w.complete(ctx, runID, "done", nil)
	w.logRun(runID).Info("run completed",
		"duration_ms", time.Since(started).Round(time.Millisecond).Milliseconds(),
		"measures", rep.Measures,
		"duration_mismatch", rep.DurationMismatch,
	)
	return nil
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
func (w *Worker) normalizeInterline(runID int64, page int, gray []uint8, width, height int) ([]uint8, int, int) {
	out, nw, nh, f, il := ml.NormalizePage(gray, width, height)
	w.logPage(runID, page).Info("normalized interline",
		"interline", il,
		"target_il", ml.TargetIL,
		"scale", f,
		"src_size", fmt.Sprintf("%dx%d", width, height),
		"dst_size", fmt.Sprintf("%dx%d", nw, nh),
	)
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
	w.logRun(runID).Info("omr assembled", "summary", report.Summary())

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
	w.logRun(runID).Info("omr run completed",
		"duration_ms", time.Since(started).Round(time.Millisecond).Milliseconds(),
		"measures", report.Measures,
		"duration_mismatch", report.DurationMismatch,
	)
	return nil
}

// savePageStatus сохраняет статус страницы в БД.
func (w *Worker) savePageStatus(ctx context.Context, runID int64, page int, status string, measures, badMeasures, notes int, seconds float32, warnings []string) error {
	warningsJSON, err := json.Marshal(warnings)
	if err != nil {
		w.logPage(runID, page).Warn("marshal page warnings failed", "err", err)
		warningsJSON = []byte("[]")
	}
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
// Использует context.WithoutCancel, чтобы отмена контекста воркера не мешала зафиксировать статус в БД.
func (w *Worker) complete(ctx context.Context, runID int64, status string, errMsg *string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := w.db.CompleteRun(cleanupCtx, runID, status, errMsg); err != nil {
		w.logRun(runID).Error("complete run failed", "status", status, "err", err)
	}
}
