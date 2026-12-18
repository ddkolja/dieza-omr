package api

import (
	"bytes"
	"context"
	"dieza-omr/internal/engines"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"dieza-omr/internal/worker"
	"github.com/go-chi/chi/v5"
)

// errScoreNotFound — партитуры нет, она чужая или удалена.
var errScoreNotFound = errors.New("score not found")

// errPreviewAborted — превью не сгенерировано: ведущая горутина упала с паникой.
var errPreviewAborted = errors.New("preview generation aborted")

// jobCardInput — данные для сборки карточки работы без обращения к БД.
type jobCardInput struct {
	id        string
	title     string
	composer  *string
	lyricist  *string
	tempo     *string
	createdAt time.Time
	pageCount int
	run       *db.RunCard
	exports   []db.RunExport
	edits     []db.EditBrief
	saved     *db.SavedResult
}

// jobResponse — карточка работы в формате, который ждёт ui.js.
func (s *Server) jobResponse(ctx context.Context, account *db.Account, scoreID string) (map[string]any, error) {
	// Score
	card, err := s.svc.ScoreCard(ctx, account.ID, scoreID)
	if errors.Is(err, service.ErrNotFound) {
		return nil, errScoreNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load score card: %w", err)
	}

	// Last run (его может не быть: партитуру ещё не запускали)
	var run *db.RunCard
	switch r, err := s.svc.LatestRun(ctx, scoreID); {
	case errors.Is(err, service.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("load latest run: %w", err)
	default:
		run = r
	}

	var exports []db.RunExport
	var edits []db.EditBrief
	if run != nil {
		exports, err = s.svc.RunExports(ctx, run.ID)
		if err != nil {
			return nil, fmt.Errorf("load exports: %w", err)
		}
		edits, err = s.svc.RunEditsBrief(ctx, run.ID)
		if err != nil {
			return nil, fmt.Errorf("load edits: %w", err)
		}
	}

	var saved *db.SavedResult
	switch sr, err := s.svc.SavedResult(ctx, account.ID, scoreID); {
	case errors.Is(err, service.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("load saved result: %w", err)
	default:
		saved = sr
	}

	return s.buildJobCard(jobCardInput{
		id: scoreID, title: card.Title, composer: card.Composer, lyricist: card.Lyricist, tempo: card.Tempo,
		createdAt: card.CreatedAt, pageCount: card.PageCount,
		run: run, exports: exports, edits: edits, saved: saved,
	}), nil
}

// buildJobCard собирает карточку работы в формате, который ждёт ui.js.
// Чистая функция: без БД и сети; общая для jobResponse и handleListJobs.
func (s *Server) buildJobCard(in jobCardInput) map[string]any {
	// Last run (его может не быть: партитуру ещё не запускали)
	status, runEngine := "", ""
	var runProgress int16
	pages := []int{}
	var runError *string
	var passport, passportConfirmed db.JSONText
	var finishedAt *time.Time
	if in.run != nil {
		status, runEngine, runProgress = in.run.Status, in.run.Engine, in.run.Progress
		if in.run.Pages != nil {
			pages = in.run.Pages
		}
		runError, finishedAt = in.run.Error, in.run.FinishedAt
		passport, passportConfirmed = in.run.Passport, in.run.PassportConfirmed
	}

	// Exports
	type exportOut struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	exports := make([]exportOut, 0, len(in.exports))
	unmetered := false
	if in.run != nil {
		for _, row := range in.exports {
			// ui.js ждёт имя файла (…musicxml/…mxl) и kind "score" для главного результата
			e := exportOut{ID: row.ID, Kind: row.Kind, Name: filepath.Base(row.Path)}
			if status == "done" && e.Kind == "musicxml" {
				unmetered = true
			}
			if e.Kind == "musicxml" || e.Kind == "mxl" {
				e.Kind = "score"
			}
			exports = append(exports, e)
		}
	}

	// Edits
	type editOut struct {
		ID               string    `json:"id"`
		Number           int       `json:"number"`
		OriginFinishedAt float64   `json:"origin_finished_at"`
		CreatedAt        time.Time `json:"created_at"`
	}
	edits := make([]editOut, 0, len(in.edits))
	if in.run != nil {
		for _, row := range in.edits {
			edits = append(edits, editOut{ID: row.ID, Number: row.Number, OriginFinishedAt: floatPtrTime(row.FinishedAt), CreatedAt: row.CreatedAt})
		}
	}

	// Saved
	var saved any = nil
	if in.saved != nil {
		saved = map[string]any{
			"at":          float64(in.saved.SavedAt.Unix()),
			"finished_at": floatPtrTime(finishedAt),
		}
	}

	// Passport
	var passportObj any = nil
	if !passportConfirmed.Empty() {
		if err := passportConfirmed.Unmarshal(&passportObj); err != nil {
			log.Printf("job %s: decode confirmed passport: %v", in.id, err)
		}
	} else if !passport.Empty() {
		if err := passport.Unmarshal(&passportObj); err != nil {
			log.Printf("job %s: decode passport: %v", in.id, err)
		}
	}

	// Stage text
	stage := ""
	switch status {
	case "queued":
		stage = "В очереди"
	case "running":
		stage = "Распознавание"
	case "confirm":
		stage = "Паспорт"
	case "done":
		stage = "Готово"
	case "error":
		stage = "Ошибка"
	case "":
		stage = "Выберите страницы"
	}

	// Map status: "canceled" → "interrupted"
	uiStatus := status
	if uiStatus == "canceled" {
		uiStatus = "interrupted"
	}
	if uiStatus == "" {
		uiStatus = "ready"
	}

	return map[string]any{
		"id":          in.id,
		"name":        in.title,
		"composer":    strPtr(in.composer),
		"lyricist":    strPtr(in.lyricist),
		"tempo":       strPtr(in.tempo),
		"status":      uiStatus,
		"progress":    int(runProgress),
		"stage":       stage,
		"error":       stringPtr(runError),
		"page_count":  in.pageCount,
		"pages":       pages,
		"created_at":  float64(in.createdAt.Unix()),
		"exports":     exports,
		"edits":       edits,
		"saved":       saved,
		"passport":    passportObj,
		"layout":      "original",
		"language":    "auto",
		"unmetered":   unmetered,
		"engine":      engines.Normalize(runEngine),
		"warnings":    []string{},
		"finished_at": floatPtrTime(finishedAt),
	}
}

func strPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func floatPtrTime(t *time.Time) float64 {
	if t == nil {
		return 0
	}
	return float64(t.Unix())
}

// handleRecognize запускает распознавание партитуры.
func (s *Server) handleRecognize(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	scoreID := chi.URLParam(r, "id")

	// Проверка подписки
	entitled, err := s.svc.Entitled(ctx, account.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !entitled {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{
			"error":  "no_access",
			"detail": "Распознавание доступно по подписке или промокоду",
			"url":    "/subscribe",
		})
		return
	}

	// Parse request body for options
	var body struct {
		Pages    any    `json:"pages"`
		Language string `json:"language"`
		Layout   string `json:"layout"`
		Time     string `json:"time"`
		Key      *int   `json:"key"`
		Clef     string `json:"clef"`
		Engine   string `json:"engine"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		body.Pages = "all"
		body.Language = "auto"
		body.Layout = "original"
	}

	// Партитура принадлежит пользователю; заодно берём число страниц
	pageCount, err := s.svc.ScorePageCount(ctx, account.ID, scoreID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("recognize: load page count: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Определяем страницы
	var pages []int
	if body.Pages == nil || body.Pages == "all" || body.Pages == "" {
		pages = make([]int, pageCount)
		for i := 0; i < pageCount; i++ {
			pages[i] = i + 1
		}
	} else if pagesArr, ok := body.Pages.([]any); ok {
		pages = make([]int, 0, len(pagesArr))
		for _, p := range pagesArr {
			if pi, ok := p.(float64); ok {
				pages = append(pages, int(pi))
			}
		}
	} else if pi, ok := body.Pages.(float64); ok {
		pages = []int{int(pi)}
	}
	if len(pages) == 0 {
		http.Error(w, "no pages selected", http.StatusBadRequest)
		return
	}

	engine := engines.Normalize(body.Engine)
	if !engines.Valid(engine) {
		http.Error(w, "unknown engine", http.StatusBadRequest)
		return
	}
	if !engines.Available(engine) {
		http.Error(w, "engine is not available on this server", http.StatusUnprocessableEntity)
		return
	}
	language := body.Language
	if language == "" {
		language = "auto"
	}
	layout := body.Layout
	if layout == "" {
		layout = "original"
	}

	// Отменяем предыдущий незавершённый run для этой партитуры
	if err := s.svc.CancelActiveRuns(ctx, account.ID, scoreID, "Заменено новым запуском"); err != nil {
		log.Printf("recognize: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Ручные переопределения паспорта (размер, тональность, ключ)
	var overrides *db.Overrides
	if body.Time != "" || body.Key != nil || body.Clef != "" {
		overrides = &db.Overrides{}
		if body.Time != "" {
			overrides.Time = &body.Time
		}
		overrides.Key = body.Key
		if body.Clef != "" {
			overrides.Clef = &body.Clef
		}
	}

	// Создание задачи
	_, err = s.svc.EnqueueRun(ctx, scoreID, pages, worker.EngineVersion, engine, overrides)
	if err != nil {
		log.Printf("enqueue run: %v", err)
		http.Error(w, "failed to enqueue", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	s.writeJobCard(w, r, account, scoreID)
}

// writeJobCard отдаёт карточку задания — форма ответа, которую ждёт ui.js
// (объект с id/status/exports, а не {"status": "..."}).
func (s *Server) writeJobCard(w http.ResponseWriter, r *http.Request, account *db.Account, scoreID string) {
	job, err := s.jobResponse(r.Context(), account, scoreID)
	if err != nil {
		jobError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(job)
}

// jobError отвечает на ошибку jobResponse: 404 для «нет такой партитуры», 500 для сбоев БД.
func jobError(w http.ResponseWriter, err error) {
	if errors.Is(err, errScoreNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("job card: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// handleGetRun возвращает карточку работы по score ID (UUID).
func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	job, err := s.jobResponse(ctx, account, idParam)
	if err != nil {
		jobError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(job)
}

// handlePreview отдаёт превью страницы.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")
	pageStr := chi.URLParam(r, "page")

	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		http.Error(w, "bad page", http.StatusBadRequest)
		return
	}

	// Проверка доступа к score
	sourcePath, err := s.svc.ScoreSourcePath(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("preview: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	thumbnail := r.URL.Query().Get("thumbnail") == "true"

	// Кэш превью рядом с исходником
	dir := filepath.Dir(sourcePath)
	previewPath := filepath.Join(dir, fmt.Sprintf("preview_p%d%s.jpg", page, map[bool]string{true: "_thumb", false: ""}[thumbnail]))

	if _, err := os.Stat(previewPath); err == nil {
		http.ServeFile(w, r, previewPath)
		return
	}

	// Генерация превью: одновременные запросы одной страницы запускают pdftoppm один раз,
	// результат пишется во временный файл и атомарно переименовывается.
	if err := s.generatePreviewOnce(previewPath, func() error {
		if _, err := os.Stat(previewPath); err == nil {
			return nil // уже сгенерировано другим запросом
		}
		tmp, err := os.CreateTemp(filepath.Dir(previewPath), "preview-*.jpg")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		tmp.Close()
		if err := os.Remove(tmpPath); err != nil {
			return err
		}
		if err := generatePreview(sourcePath, page, tmpPath, thumbnail); err != nil {
			os.Remove(tmpPath)
			return err
		}
		if err := os.Rename(tmpPath, previewPath); err != nil {
			os.Remove(tmpPath)
			return err
		}
		return nil
	}); err != nil {
		log.Printf("generate preview: %v", err)
		http.Error(w, "failed to generate preview", http.StatusInternalServerError)
		return
	}

	http.ServeFile(w, r, previewPath)
}

// generatePreviewOnce дедуплицирует генерацию превью по ключу: пока ведущая горутина
// выполняет fn, ожидающие блокируются на done и получают тот же результат.
// Ключ освобождается в defer, в том числе при панике fn; тогда ожидающие получают
// errPreviewAborted, а паника не подавляется.
func (s *Server) generatePreviewOnce(key string, fn func() error) error {
	s.previewMu.Lock()
	if s.previewFlights == nil {
		s.previewFlights = map[string]*previewFlight{}
	}
	if f := s.previewFlights[key]; f != nil {
		s.previewMu.Unlock()
		<-f.done
		return f.err
	}
	f := &previewFlight{done: make(chan struct{}), err: errPreviewAborted}
	s.previewFlights[key] = f
	s.previewMu.Unlock()

	defer func() {
		s.previewMu.Lock()
		close(f.done)
		delete(s.previewFlights, key)
		s.previewMu.Unlock()
	}()

	err := fn()
	s.previewMu.Lock()
	f.err = err
	s.previewMu.Unlock()
	return err
}

// isPDFByMagic — файл в хранилище без расширения, определяем тип по магическим байтам.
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

// generatePreview создаёт превью страницы.
func generatePreview(sourcePath string, page int, outPath string, thumbnail bool) error {
	isPDF := isPDFByMagic(sourcePath)
	var cmd *exec.Cmd
	if isPDF {
		dpi := 150
		if thumbnail {
			dpi = 72
		}
		base := strings.TrimSuffix(outPath, ".jpg")
		cmd = exec.Command("pdftoppm", "-jpeg", "-singlefile",
			"-f", strconv.Itoa(page), "-l", strconv.Itoa(page),
			"-r", strconv.Itoa(dpi), sourcePath, base)
	} else {
		// Изображение: ресайз через ImageMagick
		resize := "1200x"
		if thumbnail {
			resize = "300x"
		}
		cmd = exec.Command("convert", sourcePath, "-resize", resize, outPath)
	}
	return cmd.Run()
}

// handleReviewSVG отдаёт SVG для просмотра результата.
func (s *Server) handleReviewSVG(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")
	key := chi.URLParam(r, "key")
	pageStr := strings.TrimSuffix(chi.URLParam(r, "page"), ".svg")

	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		http.Error(w, "bad page", http.StatusBadRequest)
		return
	}

	// Проверяем доступ к score
	if _, err := s.svc.ScoreSourcePath(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	} else if err != nil {
		log.Printf("review svg: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	scoreID := idParam

	// Находим последний run
	runID, err := s.svc.LatestRunID(ctx, scoreID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("review svg: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Определяем export по key
	var exportPath string
	switch {
	case strings.HasPrefix(key, "export:"):
		idx, _ := strconv.Atoi(strings.TrimPrefix(key, "export:"))
		exportPath, err = s.svc.RunExportPathByIndex(ctx, runID, idx)
	case strings.HasPrefix(key, "edit:"):
		exportPath, err = s.svc.RunEditPath(ctx, runID, strings.TrimPrefix(key, "edit:"))
	case key == "saved":
		exportPath, err = s.svc.SavedExportPath(ctx, account.ID, scoreID)
	default:
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("review svg: find export: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Рендер MusicXML → SVG
	svg, err := renderMusicXMLToSVG(exportPath, page)
	if err != nil {
		log.Printf("render svg: %v", err)
		http.Error(w, "failed to render", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write([]byte(svg))
}

// renderMusicXMLToSVG рендерит MusicXML в SVG через verovio.
// Результат кэшируется рядом с исходником в <musicxml>.svg (инвалидация по mtime исходника).
func renderMusicXMLToSVG(musicXMLPath string, page int) (string, error) {
	srcInfo, err := os.Stat(musicXMLPath)
	if err != nil {
		return "", err
	}
	cachePath := musicXMLPath + ".svg"
	if cached, ok := readSVGCache(cachePath, srcInfo.ModTime()); ok {
		return string(cached), nil
	}

	// verovio [-o outfile] infile; "-o -" пишет SVG в stdout (проверено на 6.4.1)
	cmd := exec.Command("verovio", musicXMLPath, "-o", "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		log.Printf("verovio render: %v: %s", err, strings.TrimSpace(stderr.String()))
	} else if stdout.Len() > 0 {
		svg := stdout.String()
		if err := writeSVGCacheAtomic(cachePath, []byte(svg)); err != nil {
			log.Printf("svg cache write %s: %v", cachePath, err)
		}
		return svg, nil
	}

	// Fallback: заглушка SVG (не кэшируется)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="1100" viewBox="0 0 800 1100">
  <rect width="800" height="1100" fill="white"/>
  <text x="400" y="550" text-anchor="middle" font-size="24" fill="#666">Страница %d</text>
  <text x="400" y="590" text-anchor="middle" font-size="14" fill="#999">Рендер через verovio</text>
</svg>`, page), nil
}

// readSVGCache читает кэш SVG, если он не устарел относительно исходника.
// ok=false, если файла нет, это каталог, mtime кэша < srcMod, чтение упало или файл пуст.
func readSVGCache(cachePath string, srcMod time.Time) ([]byte, bool) {
	info, err := os.Stat(cachePath)
	if err != nil || info.IsDir() || info.ModTime().Before(srcMod) {
		return nil, false
	}
	b, err := os.ReadFile(cachePath)
	if err != nil || len(b) == 0 {
		return nil, false
	}
	return b, true
}

// writeSVGCacheAtomic атомарно пишет кэш SVG: CreateTemp в том же каталоге,
// Write -> Chmod 0644 -> Close -> Rename; временный файл удаляется при любой ошибке.
func writeSVGCacheAtomic(cachePath string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(cachePath), filepath.Base(cachePath)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, cachePath)
}

// handleFileDownload отдаёт файл по ID.
func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	fileIDStr := chi.URLParam(r, "fileId")

	fileID, err := strconv.ParseInt(fileIDStr, 10, 64)
	if err != nil {
		http.Error(w, "bad file id", http.StatusBadRequest)
		return
	}

	filePath, err := s.svc.AccountExportPath(ctx, account.ID, fileID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("file download: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.ServeFile(w, r, filePath)
}

// handleListEdits возвращает список правок.
func (s *Server) handleListEdits(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	w.Header().Set("Content-Type", "application/json")
	runID, err := s.svc.LatestRunIDForAccount(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		json.NewEncoder(w).Encode([]any{})
		return
	}
	if err != nil {
		log.Printf("list edits: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	rows, err := s.svc.RunEdits(ctx, runID)
	if err != nil {
		log.Printf("list edits: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	type EditOut struct {
		ID           string     `json:"id"`
		Number       int        `json:"number"`
		Source       string     `json:"source"`
		SourceSHA256 string     `json:"source_sha256"`
		SHA256       string     `json:"sha256"`
		Change       string     `json:"change"`
		CreatedAt    time.Time  `json:"created_at"`
		FinishedAt   *time.Time `json:"finished_at,omitempty"`
	}
	edits := make([]EditOut, 0, len(rows))
	for _, e := range rows {
		edits = append(edits, EditOut{
			ID: e.ID, Number: e.Number, Source: e.Source,
			SourceSHA256: hex.EncodeToString(e.SourceSHA256), SHA256: hex.EncodeToString(e.SHA256),
			Change: e.Change, CreatedAt: e.CreatedAt, FinishedAt: e.FinishedAt,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(edits)
}

// handleEditDownload отдаёт файл правки.
func (s *Server) handleEditDownload(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	editID := chi.URLParam(r, "editId")

	format := chi.URLParam(r, "format")
	if format != "mxl" && format != "musicxml" {
		http.Error(w, "bad format", http.StatusBadRequest)
		return
	}
	editPath, err := s.svc.ScoreEditPath(ctx, account.ID, chi.URLParam(r, "id"), editID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "edit not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("edit download: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	filename := strings.TrimSuffix(filepath.Base(editPath), filepath.Ext(editPath)) + "." + format
	w.Header().Set("Cache-Control", "private, no-store")
	if format == "musicxml" {
		w.Header().Set("Content-Type", musicXMLType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		http.ServeFile(w, r, editPath)
		return
	}
	data, err := os.ReadFile(editPath)
	if os.IsNotExist(err) {
		http.Error(w, "edit file not found", http.StatusNotFound)
		return
	}
	if err == nil {
		data, err = packMXL(data)
	}
	if err != nil {
		log.Printf("edit MXL download: %v", err)
		http.Error(w, "failed to package edit", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mxlType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Write(data)
}

// handleEditReview отдаёт SVG для просмотра правки.
func (s *Server) handleEditReview(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")
	key := chi.URLParam(r, "editId")

	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		page, _ = strconv.Atoi(p)
	}

	if _, err := s.svc.ScoreSourcePath(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	} else if err != nil {
		log.Printf("edit review: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	runID, err := s.svc.LatestRunID(ctx, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("edit review: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	editPath, err := s.svc.RunEditPath(ctx, runID, key)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "edit not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("edit review: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	svg, err := renderMusicXMLToSVG(editPath, page)
	if err != nil {
		http.Error(w, "failed to render", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write([]byte(svg))
}

// handleSaved возвращает сохранённый результат.
func (s *Server) handleSaved(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	w.Header().Set("Content-Type", "application/json")
	sr, err := s.svc.SavedResult(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		json.NewEncoder(w).Encode(map[string]any{"saved": false})
		return
	}
	if err != nil {
		log.Printf("saved: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]any{
		"saved": map[string]any{
			"at":          float64(sr.SavedAt.Unix()),
			"finished_at": floatPtrTime(sr.RunFinishedAt),
		},
	})
}

// handleSaveResult сохраняет результат.
func (s *Server) handleSaveResult(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Сохраняем последний export (создаём или обновляем запись)
	if err := s.svc.SaveLatestResult(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	} else if err != nil {
		log.Printf("save result: %v", err)
		http.Error(w, "failed to save", http.StatusInternalServerError)
		return
	}

	s.writeJobCard(w, r, account, idParam)
}

// handleDeleteSaved удаляет сохранённый результат.
func (s *Server) handleDeleteSaved(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	if err := s.svc.DeleteSavedResult(ctx, account.ID, idParam); err != nil {
		log.Printf("delete saved: %v", err)
		http.Error(w, "failed to delete", http.StatusInternalServerError)
		return
	}

	s.writeJobCard(w, r, account, idParam)
}

// handleSavedDownload отдаёт сохранённый файл.
func (s *Server) handleSavedDownload(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	filePath, err := s.svc.SavedExportPath(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "saved result not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("saved download: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.ServeFile(w, r, filePath)
}

// handleSavedReview отдаёт SVG для сохранённого результата.
func (s *Server) handleSavedReview(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		page, _ = strconv.Atoi(p)
	}

	filePath, err := s.svc.SavedExportPath(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "saved result not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("saved review: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	svg, err := renderMusicXMLToSVG(filePath, page)
	if err != nil {
		http.Error(w, "failed to render", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write([]byte(svg))
}

// handleDeleteScore удаляет партитуру (soft delete).
func (s *Server) handleDeleteScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	if err := s.svc.DeleteScore(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	} else if err != nil {
		log.Printf("delete score: %v", err)
		http.Error(w, "failed to delete", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// handleDeleteResult удаляет результат (все exports).
func (s *Server) handleDeleteResult(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Удаляем saved
	if err := s.svc.DeleteSavedResult(ctx, account.ID, idParam); err != nil {
		log.Printf("delete result: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Отменяем все runs
	if err := s.svc.CancelActiveRuns(ctx, account.ID, idParam, "Удалено пользователем"); err != nil {
		log.Printf("delete result: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	s.writeJobCard(w, r, account, idParam)
}

func stringPtr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// handleEngines — список движков распознавания для выбора перед запуском.
func (s *Server) handleEngines(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"default": engines.Default, "engines": engines.List()})
}
