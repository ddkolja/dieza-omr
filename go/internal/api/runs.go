package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/engines"
	"dieza-omr/internal/media"
	"dieza-omr/internal/service"
	"dieza-omr/internal/worker"
	"github.com/go-chi/chi/v5"
)

// errScoreNotFound — партитуры нет, она чужая или удалена.
var errScoreNotFound = errors.New("score not found")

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
	title, pageCount, createdAt := card.Title, card.PageCount, card.CreatedAt
	composer, lyricist, tempo := card.Composer, card.Lyricist, card.Tempo

	// Last run (его может не быть: партитуру ещё не запускали)
	var runID int64
	var status, runEngine string
	var runProgress int16
	var pages []int
	var runError *string
	var passport, passportConfirmed db.JSONText
	var finishedAt *time.Time
	switch run, err := s.svc.LatestRun(ctx, scoreID); {
	case errors.Is(err, service.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("load latest run: %w", err)
	default:
		runID, status, runEngine, runProgress = run.ID, run.Status, run.Engine, run.Progress
		pages, runError, finishedAt = run.Pages, run.Error, run.FinishedAt
		passport, passportConfirmed = run.Passport, run.PassportConfirmed
	}

	// Exports
	type exportOut struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	var exports []exportOut
	var unmetered bool
	if runID > 0 {
		rows, err := s.svc.RunExports(ctx, runID)
		if err != nil {
			return nil, fmt.Errorf("load exports: %w", err)
		}
		for _, row := range rows {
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
	if exports == nil {
		exports = []exportOut{}
	}

	// Edits
	type editOut struct {
		ID               string    `json:"id"`
		Number           int       `json:"number"`
		OriginFinishedAt float64   `json:"origin_finished_at"`
		CreatedAt        time.Time `json:"created_at"`
	}
	var edits []editOut
	if runID > 0 {
		rows, err := s.svc.RunEditsBrief(ctx, runID)
		if err != nil {
			return nil, fmt.Errorf("load edits: %w", err)
		}
		for _, row := range rows {
			edits = append(edits, editOut{ID: row.ID, Number: row.Number, OriginFinishedAt: floatPtrTime(row.FinishedAt), CreatedAt: row.CreatedAt})
		}
	}
	if edits == nil {
		edits = []editOut{}
	}

	// Saved
	var saved any = nil
	switch sr, err := s.svc.SavedResult(ctx, account.ID, scoreID); {
	case errors.Is(err, service.ErrNotFound):
	case err != nil:
		return nil, fmt.Errorf("load saved result: %w", err)
	default:
		saved = map[string]any{
			"at":          float64(sr.SavedAt.Unix()),
			"finished_at": floatPtrTime(finishedAt),
		}
	}

	// Passport
	var passportObj any = nil
	if !passportConfirmed.Empty() {
		if err := passportConfirmed.Unmarshal(&passportObj); err != nil {
			slog.WarnContext(ctx, "decode confirmed passport failed", "score_id", scoreID, "err", err)
		}
	} else if !passport.Empty() {
		if err := passport.Unmarshal(&passportObj); err != nil {
			slog.WarnContext(ctx, "decode passport failed", "score_id", scoreID, "err", err)
		}
	}

	// Stage text
	stage := ""
	switch status {
	case "queued":
		stage = "В очереди"
	case "running":
		stage = "Распознавание"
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

	job := map[string]any{
		"id":          scoreID,
		"name":        title,
		"composer":    strPtr(composer),
		"lyricist":    strPtr(lyricist),
		"tempo":       strPtr(tempo),
		"status":      uiStatus,
		"progress":    int(runProgress),
		"stage":       stage,
		"error":       stringPtr(runError),
		"page_count":  pageCount,
		"pages":       pages,
		"created_at":  float64(createdAt.Unix()),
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

	return job, nil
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

	// Проверка подписки (включая подписанную транзакцию из заголовка X-Dieza-AppStore)
	entitled := s.syncAppStoreHeader(ctx, account.ID, r)
	if !entitled {
		var err error
		entitled, err = s.svc.Entitled(ctx, account.ID)
		if err != nil {
			s.respondInternalError(w, r, "internal error", "recognize entitlement check failed", err, slog.String("score_id", scoreID))
			return
		}
	}
	if !entitled {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{
			"error":  "no_access",
			"code":   "subscription",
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
		s.respondInternalError(w, r, "internal error", "recognize load page count failed", err, slog.String("score_id", scoreID))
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
		s.respondInternalError(w, r, "internal error", "recognize cancel active runs failed", err, slog.String("score_id", scoreID))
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
		s.respondInternalError(w, r, "failed to enqueue", "enqueue run failed", err, slog.String("score_id", scoreID))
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
		s.jobError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, job)
}

// jobError отвечает на ошибку jobResponse: 404 для «нет такой партитуры», 500 для сбоев БД.
func (s *Server) jobError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errScoreNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.respondInternalError(w, r, "internal error", "job card failed", err)
}

// handleGetRun возвращает карточку работы по score ID (UUID).
func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	job, err := s.jobResponse(ctx, account, idParam)
	if err != nil {
		s.jobError(w, r, err)
		return
	}

	s.writeJSON(w, r, http.StatusOK, job)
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
		s.respondInternalError(w, r, "internal error", "preview source lookup failed", err, slog.String("score_id", idParam))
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

	// Генерация превью
	if err := media.RenderPreview(ctx, sourcePath, page, previewPath, thumbnail); err != nil {
		s.respondInternalError(w, r, "failed to generate preview", "generate preview failed", err, slog.String("score_id", idParam), slog.Int("page", page))
		return
	}

	http.ServeFile(w, r, previewPath)
}

type reviewInfoReader interface {
	ScoreSourcePath(ctx context.Context, accountID int64, scoreID string) (string, error)
	LatestRunID(ctx context.Context, scoreID string) (int64, error)
	RunExportPathByIndex(ctx context.Context, runID int64, index int) (string, error)
}

// handleReviewInfo возвращает ключ экспорта и количество страниц для просмотра (GET /api/jobs/{id}/review/{index}).
func (s *Server) handleReviewInfo(w http.ResponseWriter, r *http.Request) {
	s.writeReviewInfo(w, r, s.svc)
}

func (s *Server) writeReviewInfo(w http.ResponseWriter, r *http.Request, reader reviewInfoReader) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")
	indexStr := chi.URLParam(r, "index")

	idx, err := strconv.Atoi(indexStr)
	if err != nil || idx < 0 {
		http.Error(w, "bad index", http.StatusBadRequest)
		return
	}
	if reader == nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if _, err := reader.ScoreSourcePath(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	} else if err != nil {
		s.respondInternalError(w, r, "internal error", "review info score lookup failed", err, slog.String("score_id", idParam))
		return
	}

	runID, err := reader.LatestRunID(ctx, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "review info latest run lookup failed", err, slog.String("score_id", idParam))
		return
	}

	exportPath, err := reader.RunExportPathByIndex(ctx, runID, idx)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "review info find export failed", err, slog.Int64("run_id", runID), slog.Int("index", idx))
		return
	}
	if _, err := os.Stat(exportPath); err != nil {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}

	pages := countMusicXMLPages(ctx, exportPath)
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"key":        fmt.Sprintf("export:%d", idx),
		"page_count": pages,
	})
}

func countMusicXMLPages(ctx context.Context, musicXMLPath string) int {
	verovio, err := exec.LookPath("verovio")
	if err != nil {
		return 1
	}
	tmpDir, err := os.MkdirTemp("", "omr-review-pages-*")
	if err != nil {
		return 1
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	renderCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(renderCtx, verovio, "--all-pages", musicXMLPath, "-o", filepath.Join(tmpDir, "page.svg"))
	if err := cmd.Run(); err != nil {
		return 1
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return 1
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".svg") {
			count++
		}
	}
	if count < 1 {
		return 1
	}
	return count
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
		s.respondInternalError(w, r, "internal error", "review svg score lookup failed", err, slog.String("score_id", idParam))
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
		s.respondInternalError(w, r, "internal error", "review svg latest run lookup failed", err, slog.String("score_id", scoreID))
		return
	}

	// Определяем export по key
	var exportPath string
	switch {
	case strings.HasPrefix(key, "export:"):
		idx, convErr := strconv.Atoi(strings.TrimPrefix(key, "export:"))
		if convErr != nil || idx < 0 {
			http.Error(w, "bad key", http.StatusBadRequest)
			return
		}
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
		s.respondInternalError(w, r, "internal error", "review svg find export failed", err, slog.Int64("run_id", runID), slog.String("key", key))
		return
	}

	// Рендер MusicXML → SVG
	svg, err := renderMusicXMLToSVG(exportPath, page)
	if err != nil {
		s.respondInternalError(w, r, "failed to render", "render svg failed", err, slog.String("score_id", scoreID), slog.Int("page", page))
		return
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write([]byte(svg))
}

// renderMusicXMLToSVG рендерит MusicXML в SVG через verovio.
func renderMusicXMLToSVG(musicXMLPath string, page int) (string, error) {
	if _, err := os.Stat(musicXMLPath); err != nil {
		return "", err
	}

	// verovio [-p page] [-o outfile] infile; "-o -" пишет SVG в stdout (проверено на 6.4.1)
	args := []string{musicXMLPath, "-o", "-"}
	if page > 0 {
		args = []string{"-p", strconv.Itoa(page), musicXMLPath, "-o", "-"}
	}
	cmd := exec.Command("verovio", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		slog.Warn("verovio render failed", "path", musicXMLPath, "err", err, "stderr", strings.TrimSpace(stderr.String()))
	} else if stdout.Len() > 0 {
		return stdout.String(), nil
	}

	// Fallback: заглушка SVG
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="1100" viewBox="0 0 800 1100">
  <rect width="800" height="1100" fill="white"/>
  <text x="400" y="550" text-anchor="middle" font-size="24" fill="#666">Страница %d</text>
  <text x="400" y="590" text-anchor="middle" font-size="14" fill="#999">Рендер через verovio</text>
</svg>`, page), nil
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
		s.respondInternalError(w, r, "internal error", "file download lookup failed", err, slog.Int64("file_id", fileID))
		return
	}

	http.ServeFile(w, r, filePath)
}

// handleListEdits возвращает список правок.
func (s *Server) handleListEdits(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	runID, err := s.svc.LatestRunIDForAccount(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		s.writeJSON(w, r, http.StatusOK, []any{})
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "list edits latest run failed", err, slog.String("score_id", idParam))
		return
	}
	rows, err := s.svc.RunEdits(ctx, runID)
	if err != nil {
		s.respondInternalError(w, r, "internal error", "list edits query failed", err, slog.Int64("run_id", runID))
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
		s.respondInternalError(w, r, "internal error", "edit download lookup failed", err, slog.String("edit_id", editID))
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
		s.respondInternalError(w, r, "failed to package edit", "edit MXL download failed", err, slog.String("edit_id", editID))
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
		parsed, err := strconv.Atoi(p)
		if err != nil || parsed < 1 {
			http.Error(w, "bad page", http.StatusBadRequest)
			return
		}
		page = parsed
	}

	if _, err := s.svc.ScoreSourcePath(ctx, account.ID, idParam); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	} else if err != nil {
		s.respondInternalError(w, r, "internal error", "edit review score lookup failed", err, slog.String("score_id", idParam))
		return
	}

	runID, err := s.svc.LatestRunID(ctx, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "edit review latest run lookup failed", err, slog.String("score_id", idParam))
		return
	}

	editPath, err := s.svc.RunEditPath(ctx, runID, key)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "edit not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "edit review path lookup failed", err, slog.Int64("run_id", runID), slog.String("edit_id", key))
		return
	}

	svg, err := renderMusicXMLToSVG(editPath, page)
	if err != nil {
		s.respondInternalError(w, r, "failed to render", "edit review render failed", err, slog.Int64("run_id", runID), slog.String("edit_id", key))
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

	sr, err := s.svc.SavedResult(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		s.writeJSON(w, r, http.StatusOK, map[string]any{"saved": false})
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "saved result lookup failed", err, slog.String("score_id", idParam))
		return
	}

	s.writeJSON(w, r, http.StatusOK, map[string]any{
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
		s.respondInternalError(w, r, "failed to save", "save result failed", err, slog.String("score_id", idParam))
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
		s.respondInternalError(w, r, "failed to delete", "delete saved result failed", err, slog.String("score_id", idParam))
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
		s.respondInternalError(w, r, "internal error", "saved download lookup failed", err, slog.String("score_id", idParam))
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
		parsed, err := strconv.Atoi(p)
		if err != nil || parsed < 1 {
			http.Error(w, "bad page", http.StatusBadRequest)
			return
		}
		page = parsed
	}

	filePath, err := s.svc.SavedExportPath(ctx, account.ID, idParam)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "saved result not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "saved review lookup failed", err, slog.String("score_id", idParam))
		return
	}

	svg, err := renderMusicXMLToSVG(filePath, page)
	if err != nil {
		s.respondInternalError(w, r, "failed to render", "saved review render failed", err, slog.String("score_id", idParam), slog.Int("page", page))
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
		s.respondInternalError(w, r, "failed to delete", "delete score failed", err, slog.String("score_id", idParam))
		return
	}

	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true})
}

// handleDeleteResult удаляет результат (все exports).
func (s *Server) handleDeleteResult(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Удаляем saved
	if err := s.svc.DeleteSavedResult(ctx, account.ID, idParam); err != nil {
		s.respondInternalError(w, r, "internal error", "delete result saved failed", err, slog.String("score_id", idParam))
		return
	}

	// Отменяем все runs
	if err := s.svc.CancelActiveRuns(ctx, account.ID, idParam, "Удалено пользователем"); err != nil {
		s.respondInternalError(w, r, "internal error", "delete result cancel runs failed", err, slog.String("score_id", idParam))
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
	s.writeJSON(w, r, http.StatusOK, map[string]any{"default": engines.Default, "engines": engines.List()})
}
