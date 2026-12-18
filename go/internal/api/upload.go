package api

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"dieza-omr/internal/db"
	"dieza-omr/internal/filestore"
	"dieza-omr/internal/service"
)

type uploadService interface {
	FindScoreIDByHash(ctx context.Context, accountID int64, sha256Hex string) (string, error)
	ScorePassportState(ctx context.Context, scoreID string) (*db.ScorePassportState, error)
	RepointScoreSource(ctx context.Context, oldPath, newPath string) error
	CreateScore(ctx context.Context, n db.NewScore) (*db.Score, error)
	Audit(ctx context.Context, accountID int64, action, targetType, targetID string, details any) error
}

func (s *Server) uploader() uploadService {
	if s.uploadSvc != nil {
		return s.uploadSvc
	}
	return s.svc
}

const (
	defaultMaxUploadBytes int64 = 100 << 20 // 100 MiB
	maxMultipartOverhead  int64 = 1 << 20   // 1 MiB for form fields and multipart framing
	maxFormFieldBytes     int64 = 64 << 10
	uploadCopyBufSize           = 32 << 10
)

type headSniffer struct {
	buf [16]byte
	n   int
}

func (h *headSniffer) Write(p []byte) (int, error) {
	if h.n < len(h.buf) {
		copied := copy(h.buf[h.n:], p)
		h.n += copied
	}
	return len(p), nil
}

func (h *headSniffer) Bytes() []byte {
	return h.buf[:h.n]
}

// countOMRSheets — число листов (sheet#N) в .omr zip.
func countOMRSheets(r io.ReaderAt, size int64) (int, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return 0, err
	}
	sheets := map[string]bool{}
	for _, f := range z.File {
		name := f.Name
		if i := strings.Index(name, "/"); i > 0 && strings.HasPrefix(name[:i], "sheet#") {
			sheets[name[:i]] = true
		}
	}
	return len(sheets), nil
}

func isSupportedUploadExt(filename string) bool {
	for _, ext := range []string{".omr", ".pdf", ".png", ".jpg", ".jpeg", ".tif", ".tiff", ".webp"} {
		if strings.HasSuffix(filename, ext) {
			return true
		}
	}
	return false
}

// handleUploadScore обрабатывает загрузку новой партитуры потоково во временный файл
// с ограничением размера, fsync и атомарным rename.
func (s *Server) handleUploadScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	limit := s.maxUploadBytes
	if limit <= 0 {
		limit = defaultMaxUploadBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+maxMultipartOverhead)

	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart form", http.StatusBadRequest)
		return
	}

	var (
		title        string
		trainConsent bool
		gotFile      bool
		origFilename string
		filename     string
		isOMR        bool
		written      int64
		sha256Hex    string
		head         []byte
		tmpFile      *os.File
		tmpPath      string
	)
	defer func() {
		if tmpFile != nil {
			// Best-effort close on early exit before atomic rename.
			_ = tmpFile.Close()
		}
		if tmpPath != "" {
			// Best-effort cleanup of unrenamed temp upload file.
			_ = os.Remove(tmpPath)
		}
	}()

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid multipart form", http.StatusBadRequest)
			return
		}

		formName := part.FormName()
		partFilename := part.FileName()

		if partFilename == "" {
			valBytes, readErr := io.ReadAll(io.LimitReader(part, maxFormFieldBytes+1))
			// Best-effort close of form field part after reading.
			_ = part.Close()
			if readErr != nil {
				var maxErr *http.MaxBytesError
				if errors.As(readErr, &maxErr) {
					http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "invalid multipart form", http.StatusBadRequest)
				return
			}
			if int64(len(valBytes)) > maxFormFieldBytes {
				http.Error(w, "form field too large", http.StatusBadRequest)
				return
			}
			switch formName {
			case "title":
				title = string(valBytes)
			case "train_consent":
				trainConsent = string(valBytes) == "true"
			}
			continue
		}

		if gotFile || (formName != "files" && formName != "file") {
			// Ignore extra file parts or unrelated file fields after capturing the primary file.
			_ = part.Close()
			continue
		}

		gotFile = true
		origFilename = partFilename
		filename = strings.ToLower(partFilename)
		isOMR = strings.HasSuffix(filename, ".omr")
		if !isSupportedUploadExt(filename) {
			// Best-effort close of rejected multipart part.
			_ = part.Close()
			http.Error(w, "unsupported file type", http.StatusBadRequest)
			return
		}

		sourcesDir := filepath.Join(s.cfg.StoragePath, "sources")
		if err := os.MkdirAll(sourcesDir, 0o755); err != nil {
			// Best-effort close of multipart part on dir creation error.
			_ = part.Close()
			s.respondInternalError(w, r, "failed to save file", "create upload temp dir failed", err)
			return
		}
		tmpFile, err = os.CreateTemp(sourcesDir, ".upload-*")
		if err != nil {
			// Best-effort close of multipart part on temp file creation error.
			_ = part.Close()
			s.respondInternalError(w, r, "failed to save file", "create upload temp file failed", err)
			return
		}
		tmpPath = tmpFile.Name()

		hasher := sha256.New()
		var sniffer headSniffer
		buf := make([]byte, uploadCopyBufSize)
		n, copyErr := io.CopyBuffer(io.MultiWriter(tmpFile, hasher, &sniffer), io.LimitReader(part, limit+1), buf)
		// Best-effort close of multipart file part after streaming.
		_ = part.Close()
		if copyErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(copyErr, &maxErr) {
				http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
				return
			}
			s.respondInternalError(w, r, "failed to read file", "stream upload failed", copyErr)
			return
		}
		if n > limit {
			http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
			return
		}
		written = n
		sha256Hex = hex.EncodeToString(hasher.Sum(nil))
		head = sniffer.Bytes()
	}

	if !gotFile {
		http.Error(w, `{"detail":"Выберите файл с нотами"}`, http.StatusBadRequest)
		return
	}
	if title == "" {
		title = strings.TrimSuffix(origFilename, filepath.Ext(origFilename))
		if title == "" {
			title = "Untitled"
		}
	}

	// Проверка дубликата
	up := s.uploader()
	existingScoreID, err := up.FindScoreIDByHash(ctx, account.ID, sha256Hex)
	if err != nil && !errors.Is(err, service.ErrNotFound) {
		s.respondInternalError(w, r, "internal error", "find duplicate score failed", err)
		return
	}
	if err == nil {
		// Дубликат — временный файл не нужен (его удалит defer), возвращаем существующий скор.
		var passportEmpty bool
		var existingPath string
		if state, err := up.ScorePassportState(ctx, existingScoreID); err != nil {
			slog.WarnContext(ctx, "load duplicate score state failed", "score_id", existingScoreID, "err", err)
		} else {
			passportEmpty, existingPath = state.PassportEmpty, state.SourcePath
		}
		if migrated, err := filestore.Ensure(ctx, up, existingPath); err != nil {
			slog.WarnContext(ctx, "migrate duplicate source failed", "score_id", existingScoreID, "err", err)
		} else {
			existingPath = migrated
		}
		if passportEmpty && s.svc != nil {
			go s.ocrScoreHeader(context.Background(), existingScoreID, existingPath, filestore.IsPDFByMagic(existingPath))
		}
		if r.URL.Path == "/api/jobs" && s.svc != nil {
			job, err := s.jobResponse(ctx, account, existingScoreID)
			if err == nil {
				s.writeJSON(w, r, http.StatusOK, job)
				return
			}
		}
		s.writeJSON(w, r, http.StatusOK, map[string]any{
			"id":      existingScoreID,
			"message": "duplicate file, returning existing score",
		})
		return
	}

	// Расширение по сигнатуре (.omr — по имени файла).
	ext := filestore.ExtFor(filename, head)
	if ext == "" {
		http.Error(w, "unsupported file type", http.StatusBadRequest)
		return
	}
	if isOMR && ext != ".omr" {
		ext = ".omr"
	}

	// Определение количества страниц для .omr до публикации файла.
	pageCount := 1
	if isOMR {
		n, err := countOMRSheets(tmpFile, written)
		if err != nil || n == 0 {
			http.Error(w, "invalid .omr file", http.StatusBadRequest)
			return
		}
		pageCount = n
	}

	filePath := filestore.Path(s.cfg.StoragePath, sha256Hex, ext)
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		s.respondInternalError(w, r, "failed to save file", "create storage dir failed", err)
		return
	}
	if err := tmpFile.Sync(); err != nil {
		s.respondInternalError(w, r, "failed to save file", "fsync upload temp file failed", err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		tmpFile = nil
		s.respondInternalError(w, r, "failed to save file", "close upload temp file failed", err)
		return
	}
	tmpFile = nil
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		s.respondInternalError(w, r, "failed to save file", "chmod upload temp file failed", err)
		return
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		s.respondInternalError(w, r, "failed to save file", "atomic rename upload failed", err)
		return
	}
	tmpPath = ""

	if ext == ".pdf" {
		pageCount = pdfPageCount(filePath)
	}

	// Создание записи в БД
	score, err := up.CreateScore(ctx, db.NewScore{
		AccountID:    account.ID,
		Title:        title,
		SourcePath:   filePath,
		SHA256Hex:    sha256Hex,
		PageCount:    pageCount,
		TrainConsent: trainConsent,
	})
	if err != nil {
		s.respondInternalError(w, r, "failed to create score", "insert score failed", err)
		return
	}

	// Логирование
	if err := up.Audit(ctx, account.ID, "upload", "score", score.ID, map[string]any{"title": title, "size": written}); err != nil {
		slog.WarnContext(ctx, "audit upload failed", "score_id", score.ID, "err", err)
	}

	// Предраспознавание шапки: название уже из файла, авторов и темп читает OCR
	slog.InfoContext(ctx, "upload completed, scheduling header ocr", "score_id", score.ID, "ext", ext, "bytes", written)
	if s.svc != nil {
		go s.ocrScoreHeader(context.Background(), score.ID, filePath, ext == ".pdf")
	}

	if r.URL.Path == "/api/jobs" && s.svc != nil {
		job, err := s.jobResponse(ctx, account, score.ID)
		if err == nil {
			s.writeJSON(w, r, http.StatusCreated, job)
			return
		}
		slog.WarnContext(ctx, "load job card after upload failed", "score_id", score.ID, "err", err)
	}
	s.writeJSON(w, r, http.StatusCreated, map[string]any{
		"score": score,
	})
}

// pdfPageCount считает страницы PDF внешней программой pdfinfo; при неудаче — одна страница.
func pdfPageCount(path string) int {
	out, err := exec.Command("pdfinfo", path).Output()
	if err != nil {
		return 1
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "Pages:") {
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pages:"))); err == nil && n > 0 {
				return n
			}
		}
	}
	return 1
}
