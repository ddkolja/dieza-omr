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
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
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
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}

	// Находим последний незавершённый run
	var runID int64
	var status string
	var err error
	if scoreID != "" {
		err = s.db.Pool().QueryRow(ctx,
			`SELECT id, status FROM run WHERE score_id = $1 AND status IN ('error', 'canceled')
			 ORDER BY queued_at DESC LIMIT 1`,
			scoreID).Scan(&runID, &status)
	}
	if err != nil {
		http.Error(w, "нет прерванной обработки", http.StatusNotFound)
		return
	}

	// Сброс статуса
	_, err = s.db.Pool().Exec(ctx,
		`UPDATE run SET status = 'queued', error = NULL, progress = 0, locked_by = NULL, locked_at = NULL WHERE id = $1`,
		runID)
	if err != nil {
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
		err := s.db.Pool().QueryRow(ctx,
			`SELECT r.status, r.score_id FROM run r JOIN score s ON s.id = r.score_id
			 WHERE r.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL`,
			runID, account.ID).Scan(&status, &scoreID)
		if err != nil {
			http.Error(w, "run not found", http.StatusNotFound)
			return
		}
	} else {
		err := s.db.Pool().QueryRow(ctx,
			`SELECT r.id, r.status FROM run r JOIN score s ON s.id = r.score_id
			 WHERE s.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL
			 AND r.status IN ('queued', 'running', 'confirm')
			 ORDER BY r.queued_at DESC LIMIT 1`,
			idParam, account.ID).Scan(&runID, &status)
		if err != nil {
			// Нечего останавливать — отдаём текущую карточку задания
			s.writeJobCard(w, r, account, idParam)
			return
		}
	}

	if status != "queued" && status != "running" && status != "confirm" {
		http.Error(w, "распознавание не идёт", http.StatusConflict)
		return
	}

	_, _ = s.db.Pool().Exec(ctx,
		`UPDATE run SET status = 'canceled', error = 'Распознавание остановлено', finished_at = now(), locked_by = NULL WHERE id = $1`,
		runID)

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
		err := s.db.Pool().QueryRow(ctx,
			`SELECT r.id FROM run r JOIN score s ON s.id = r.score_id
			 WHERE s.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL
			 AND r.status = 'confirm'
			 ORDER BY r.queued_at DESC LIMIT 1`,
			idParam, account.ID).Scan(&runID)
		if err != nil {
			http.Error(w, "паспорт не нужен", http.StatusConflict)
			return
		}
	}

	var status string
	var confirmScoreID string
	err := s.db.Pool().QueryRow(ctx,
		`SELECT r.status, r.score_id FROM run r JOIN score s ON s.id = r.score_id
		 WHERE r.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL`,
		runID, account.ID).Scan(&status, &confirmScoreID)
	if err != nil {
		http.Error(w, "run not found", http.StatusNotFound)
		return
	}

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
	_, err = s.db.Pool().Exec(ctx,
		`UPDATE run SET passport_confirmed = $2, status = 'queued', progress = 0, error = NULL, locked_by = NULL, locked_at = NULL WHERE id = $1`,
		runID, passportJSON)
	if err != nil {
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
		http.Error(w, "not found", http.StatusNotFound)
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
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	var lockedID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM run WHERE id=$1 FOR NO KEY UPDATE`, runID).Scan(&lockedID); err != nil {
		return "", 0, err
	}
	var number int
	err = tx.QueryRow(ctx, `
		INSERT INTO edit (id,run_id,source,source_sha256,sha256,path,change,note_id,pitch,number,finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,(SELECT COALESCE(MAX(number),0)+1 FROM edit WHERE run_id=$2),
		        (SELECT finished_at FROM run WHERE id=$2)) RETURNING number`,
		editID, runID, source, sourceHash[:], outputHash[:], f.Name(), mustJSON(map[string]string{"type": "note_pitch", "note_id": id}), id, mustJSON(pitch)).Scan(&number)
	if err != nil {
		return "", 0, err
	}
	if err := tx.Commit(ctx); err != nil {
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
	var runID int64
	var path *string
	var err error
	if source == "saved" && allowSaved {
		err = s.db.Pool().QueryRow(ctx, `SELECT e.run_id,e.path FROM saved_result sr JOIN score s ON s.id=sr.score_id
			JOIN export e ON e.id=sr.export_id JOIN run r ON r.id=e.run_id AND r.score_id=s.id
			WHERE s.id::text=$1 AND s.account_id=$2 AND s.deleted_at IS NULL`, scoreID, account.ID).Scan(&runID, &path)
	} else {
		kind, key, found := strings.Cut(source, ":")
		idx, idxErr := strconv.Atoi(key)
		if !found || key == "" || (kind != "export" && kind != "edit") || (kind == "export" && (idxErr != nil || idx < 0 || strconv.Itoa(idx) != key)) {
			http.Error(w, "bad source", http.StatusBadRequest)
			return 0, nil, false
		}
		const latest = `WITH latest AS (SELECT r.id FROM run r JOIN score s ON s.id=r.score_id
			WHERE s.id::text=$1 AND s.account_id=$2 AND s.deleted_at IS NULL ORDER BY r.queued_at DESC,r.id DESC LIMIT 1) `
		if kind == "export" {
			err = s.db.Pool().QueryRow(ctx, latest+`SELECT e.run_id,e.path FROM export e JOIN latest l ON l.id=e.run_id ORDER BY e.id LIMIT 1 OFFSET $3`, scoreID, account.ID, idx).Scan(&runID, &path)
		} else {
			err = s.db.Pool().QueryRow(ctx, latest+`SELECT e.run_id,e.path FROM edit e JOIN latest l ON l.id=e.run_id WHERE e.id=$3`, scoreID, account.ID, key).Scan(&runID, &path)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (path == nil || *path == "")) {
		http.Error(w, "score source not found", http.StatusNotFound)
		return 0, nil, false
	}
	if err != nil {
		log.Printf("find score source: %v", err)
		http.Error(w, "failed to find score source", http.StatusInternalServerError)
		return 0, nil, false
	}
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

// scoreIDFromRunID находит score ID по run ID.
func (s *Server) scoreIDFromRunID(ctx context.Context, runIDStr string, accountID int64) (string, error) {
	runID, _ := strconv.ParseInt(runIDStr, 10, 64)
	var scoreID string
	err := s.db.Pool().QueryRow(ctx,
		`SELECT r.score_id FROM run r JOIN score s ON s.id = r.score_id
		 WHERE r.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL`,
		runID, accountID).Scan(&scoreID)
	return scoreID, err
}
