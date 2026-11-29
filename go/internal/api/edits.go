package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5"
)

// handleResume возобновляет прерванное распознавание.
func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Может быть и score ID
	var scoreID string
	if _, err := strconv.ParseInt(idParam, 10, 64); err != nil {
		scoreID = idParam
	} else {
		// Это run ID — найдём score
		var err error
		scoreID, err = s.scoreIDFromRunID(ctx, idParam, account.ID)
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("resume: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}

	// Возвращаем в очередь последний прерванный run (проверка владельца — в самом запросе)
	if err := s.svc.ResumeRun(ctx, account.ID, scoreID); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "нет прерванной обработки", http.StatusNotFound)
		return
	} else if err != nil {
		log.Printf("resume: %v", err)
		http.Error(w, "failed to resume", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"status": "queued"})
}

// handleCancel отменяет запущенное распознавание.
func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Может быть score ID или run ID
	var runID int64
	var status string
	scoreID := idParam
	if rid, err := strconv.ParseInt(idParam, 10, 64); err == nil {
		runID = rid
		ref, err := s.svc.RunRef(ctx, account.ID, runID)
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, "run not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Printf("cancel: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		status, scoreID = ref.Status, ref.ScoreID
	} else {
		active, err := s.svc.LatestActiveRun(ctx, account.ID, idParam)
		if errors.Is(err, service.ErrNotFound) {
			// Нечего останавливать — отдаём текущую карточку задания
			s.writeJobCard(w, r, account, idParam)
			return
		}
		if err != nil {
			log.Printf("cancel: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		runID, status = active.ID, active.Status
	}

	if status != "queued" && status != "running" && status != "confirm" {
		http.Error(w, "распознавание не идёт", http.StatusConflict)
		return
	}

	if _, err := s.svc.CancelRun(ctx, runID, "Распознавание остановлено"); err != nil {
		log.Printf("cancel: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	s.writeJobCard(w, r, account, scoreID)
}

// handleConfirm подтверждает паспорт первой страницы.
func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	// Может быть score ID
	var runID int64
	if _, err := strconv.ParseInt(idParam, 10, 64); err == nil {
		runID, _ = strconv.ParseInt(idParam, 10, 64)
	} else {
		var err error
		runID, err = s.svc.LatestRunIDInStatus(ctx, account.ID, idParam, "confirm")
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, "паспорт не нужен", http.StatusConflict)
			return
		}
		if err != nil {
			log.Printf("confirm: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}

	ref, err := s.svc.RunRef(ctx, account.ID, runID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("confirm: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	status, confirmScoreID := ref.Status, ref.ScoreID

	if status != "confirm" {
		http.Error(w, "паспорт уже подтверждён или распознавание не запущено", http.StatusConflict)
		return
	}

	var body struct {
		Title    string   `json:"title"`
		Composer string   `json:"composer"`
		Lyricist string   `json:"lyricist"`
		Kind     string   `json:"kind_ru"`
		Parts    []string `json:"parts"`
		Meter    string   `json:"meter"`
		Fifths   *int     `json:"fifths"`
		Mode     string   `json:"mode"`
		Tempo    string   `json:"tempo"`
		BPM      *int     `json:"bpm"`
		Language string   `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	passportJSON, _ := json.Marshal(body)
	if err := s.svc.ConfirmRun(ctx, runID, string(passportJSON)); errors.Is(err, service.ErrNotFound) {
		http.Error(w, "паспорт уже подтверждён или распознавание не запущено", http.StatusConflict)
		return
	} else if err != nil {
		log.Printf("confirm: %v", err)
		http.Error(w, "failed to confirm", http.StatusInternalServerError)
		return
	}

	if _, err := strconv.ParseInt(idParam, 10, 64); err != nil {
		confirmScoreID = idParam // idParam — уже score ID
	}
	s.writeJobCard(w, r, account, confirmScoreID)
}

// handleSaveEdit сохраняет исправление ноты.
func (s *Server) handleSaveEdit(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	var body struct {
		Source string `json:"source"`
		SHA256 string `json:"sha256"`
		NoteID string `json:"note_id"`
		Pitch  struct {
			Step   string `json:"step"`
			Alter  int    `json:"alter"`
			Octave *int   `json:"octave"`
		} `json:"pitch"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	if err := d.Decode(&body); err != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	claimed, err := hex.DecodeString(body.SHA256)
	if err != nil || len(claimed) != sha256.Size || len(body.NoteID) > 256 || strings.TrimSpace(body.NoteID) == "" || body.Pitch.Octave == nil {
		http.Error(w, "invalid edit request", http.StatusBadRequest)
		return
	}
	pitch := notePitch{body.Pitch.Step, body.Pitch.Alter, *body.Pitch.Octave}
	if !pitch.valid() {
		http.Error(w, "invalid pitch", http.StatusBadRequest)
		return
	}

	runID, source, ok := s.readScoreSource(w, r, account, body.Source, false)
	if !ok {
		return
	}
	// Hash and parse the same bytes, without reopening or locking the export.
	sourceHash := sha256.Sum256(source)
	if !bytes.Equal(claimed, sourceHash[:]) {
		http.Error(w, "score source has changed", http.StatusConflict)
		return
	}
	output, err := editNotePitch(source, body.NoteID, pitch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	editID, newNum, err := s.persistPitchEdit(ctx, runID, body.Source, body.NoteID, pitch, sourceHash, output)
	if err != nil {
		log.Printf("save edit: %v", err)
		http.Error(w, "failed to save edit", http.StatusInternalServerError)
		return
	}

	job, err := s.jobResponse(ctx, account, idParam)
	if err != nil {
		jobError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"edit": map[string]any{"id": editID, "number": newNum},
		"job":  job,
	})
}

func (s *Server) persistPitchEdit(ctx context.Context, runID int64, source, id string, pitch notePitch, sourceHash [32]byte, output []byte) (string, int, error) {
	dir := filepath.Join(s.cfg.StoragePath, "edits", fmt.Sprintf("run_%d", runID))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", 0, err
	}
	f, err := os.CreateTemp(dir, "edit_*.musicxml")
	if err != nil {
		return "", 0, err
	}
	keep := false
	defer func() {
		if !keep {
			if err := os.Remove(f.Name()); err != nil {
				log.Printf("remove unpublished edit: %v", err)
			}
		}
	}()
	_, err = f.Write(output)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return "", 0, err
	}
	outputHash := sha256.Sum256(output)
	editID := fmt.Sprintf("%d_%s", runID, strings.TrimSuffix(filepath.Base(f.Name()), ".musicxml"))

	// Serialize only version assignment and publication, not source reads or XML work.
	number, err := s.svc.AddPitchEdit(ctx, db.NewPitchEdit{
		ID: editID, RunID: runID, Source: source, SourceSHA256: sourceHash, SHA256: outputHash, Path: f.Name(),
		ChangeJSON: mustJSON(map[string]string{"type": "note_pitch", "note_id": id}), NoteID: id, PitchJSON: mustJSON(pitch),
	})
	if err != nil {
		return "", 0, err
	}
	keep = true
	return editID, number, nil
}

func (s *Server) handleReadScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	_, data, ok := s.readScoreSource(w, r, account, r.URL.Query().Get("source"), true)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	json.NewEncoder(w).Encode(map[string]string{"musicxml": string(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data))})
}

func (s *Server) readScoreSource(w http.ResponseWriter, r *http.Request, account *db.Account, source string, allowSaved bool) (int64, []byte, bool) {
	ctx := r.Context()
	scoreID := chi.URLParam(r, "id")
	var ref *db.SourceRef
	var err error
	if source == "saved" && allowSaved {
		ref, err = s.svc.SavedScoreSource(ctx, account.ID, scoreID)
	} else {
		kind, key, found := strings.Cut(source, ":")
		idx, idxErr := strconv.Atoi(key)
		if !found || key == "" || (kind != "export" && kind != "edit") || (kind == "export" && (idxErr != nil || idx < 0 || strconv.Itoa(idx) != key)) {
			http.Error(w, "bad source", http.StatusBadRequest)
			return 0, nil, false
		}
		if kind == "export" {
			ref, err = s.svc.LatestExportSource(ctx, account.ID, scoreID, idx)
		} else {
			ref, err = s.svc.LatestEditSource(ctx, account.ID, scoreID, key)
		}
	}
	if errors.Is(err, service.ErrNotFound) || (err == nil && (ref.Path == nil || *ref.Path == "")) {
		http.Error(w, "score source not found", http.StatusNotFound)
		return 0, nil, false
	}
	if err != nil {
		log.Printf("find score source: %v", err)
		http.Error(w, "failed to find score source", http.StatusInternalServerError)
		return 0, nil, false
	}
	runID, path := ref.RunID, ref.Path
	if strings.ToLower(filepath.Ext(*path)) != ".musicxml" {
		http.Error(w, "score source must be MusicXML", http.StatusUnsupportedMediaType)
		return 0, nil, false
	}
	const maxScoreBytes = 32 << 20
	f, err := os.Open(*path)
	if errors.Is(err, os.ErrNotExist) {
		http.Error(w, "score file not found", http.StatusNotFound)
		return 0, nil, false
	}
	if err != nil {
		log.Printf("read score source: %v", err)
		http.Error(w, "failed to read score source", http.StatusInternalServerError)
		return 0, nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScoreBytes+1))
	if err != nil {
		log.Printf("read score source: %v", err)
		http.Error(w, "failed to read score source", http.StatusInternalServerError)
		return 0, nil, false
	}
	if len(data) > maxScoreBytes {
		http.Error(w, "score source is too large", http.StatusRequestEntityTooLarge)
		return 0, nil, false
	}
	return runID, data, true
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// scoreIDFromRunID находит score ID по run ID; service.ErrNotFound, если запуска нет или он чужой.
func (s *Server) scoreIDFromRunID(ctx context.Context, runIDStr string, accountID int64) (string, error) {
	runID, _ := strconv.ParseInt(runIDStr, 10, 64)
	return s.svc.ScoreIDForRun(ctx, accountID, runID)
}
