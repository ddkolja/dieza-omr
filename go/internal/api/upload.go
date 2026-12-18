package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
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

// maxUploadBytes — максимальный размер загружаемого файла (100 МиБ).
const maxUploadBytes = int64(100 << 20)

// errUploadTooLarge — тело загрузки превысило лимит (HTTP 413).
var errUploadTooLarge = errors.New("file too large")

// uploadByteLimit — действующий лимит размера файла; равен maxUploadBytes,
// в тестах подменяется на меньший.
var uploadByteLimit = maxUploadBytes

// streamUploadToTemp стримит r во временный файл в dir, считая sha256 и
// запоминая первые ≤16 байт. При ошибке (включая превышение limit) временный
// файл удаляется. Превышение лимита → errUploadTooLarge.
func streamUploadToTemp(dir string, r io.Reader, limit int64) (tmpPath, shaHex string, size int64, head []byte, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", 0, nil, err
	}
	tmp, err := os.CreateTemp(dir, "upload-*")
	if err != nil {
		return "", "", 0, nil, err
	}
	tmpPath = tmp.Name()
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmpPath)
			tmpPath, shaHex, size, head = "", "", 0, nil
		}
	}()
	h := sha256.New()
	n, copyErr := io.Copy(tmp, io.TeeReader(io.LimitReader(r, limit+1), h))
	if copyErr != nil {
		err = copyErr
		return
	}
	if n > limit {
		err = errUploadTooLarge
		return
	}
	if err = tmp.Close(); err != nil {
		return
	}
	f, err2 := os.Open(tmpPath)
	if err2 != nil {
		err = err2
		return
	}
	defer f.Close()
	buf := make([]byte, 16)
	k, _ := io.ReadFull(f, buf)
	head = buf[:k]
	return tmpPath, hex.EncodeToString(h.Sum(nil)), n, head, nil
}

// countOMRSheets — число листов (sheet#N) в .omr zip.
func countOMRSheets(data []byte) (int, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, err
	}
	return countOMRSheetsZip(z), nil
}

// countOMRSheetsFile — число листов (sheet#N) в .omr zip, открытом с диска.
func countOMRSheetsFile(path string, size int64) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	z, err := zip.NewReader(f, size)
	if err != nil {
		return 0, err
	}
	return countOMRSheetsZip(z), nil
}

func countOMRSheetsZip(z *zip.Reader) int {
	sheets := map[string]bool{}
	for _, f := range z.File {
		name := f.Name
		if i := strings.Index(name, "/"); i > 0 && strings.HasPrefix(name[:i], "sheet#") {
			sheets[name[:i]] = true
		}
	}
	return len(sheets)
}

// handleUploadScore обрабатывает загрузку новой партитуры.
func (s *Server) handleUploadScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	// Потоковый разбор multipart: файл сразу пишется во временный файл
	// (лимит maxUploadBytes), поля title/train_consent читаются в любом порядке.
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart form", http.StatusBadRequest)
		return
	}

	var (
		title        string
		titleSeen    bool
		trainConsent bool
		consentSeen  bool
		filename     string
		tmpPath      string
		sha256Hex    string
		size         int64
		head         []byte
	)
	tmpDir := filepath.Join(s.cfg.StoragePath, "tmp")
	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			if tmpPath != "" {
				os.Remove(tmpPath)
			}
			http.Error(w, "invalid multipart form", http.StatusBadRequest)
			return
		}
		switch name := part.FormName(); {
		case name == "title" || name == "train_consent":
			val, rerr := io.ReadAll(io.LimitReader(part, 1<<20))
			if rerr != nil {
				part.Close()
				if tmpPath != "" {
					os.Remove(tmpPath)
				}
				http.Error(w, "invalid multipart form", http.StatusBadRequest)
				return
			}
			if name == "title" {
				if !titleSeen {
					title = string(val)
					titleSeen = true
				}
			} else if !consentSeen {
				trainConsent = string(val) == "true"
				consentSeen = true
			}
		// страница шлёт поле files (можно несколько файлов), новый API — file; берём первый
		case (name == "files" || name == "file") && tmpPath == "":
			filename = part.FileName()
			tmpPath, sha256Hex, size, head, err = streamUploadToTemp(tmpDir, part, uploadByteLimit)
			if err != nil {
				if errors.Is(err, errUploadTooLarge) {
					http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
					return
				}
				log.Printf("read file: %v", err)
				http.Error(w, "failed to read file", http.StatusInternalServerError)
				return
			}
		}
		part.Close()
	}

	if tmpPath == "" {
		http.Error(w, `{"detail":"Выберите файл с нотами"}`, http.StatusBadRequest)
		return
	}
	// Временный файл удаляется при любом исходе, кроме успешного rename.
	defer func() {
		if tmpPath != "" {
			os.Remove(tmpPath)
		}
	}()

	// Заголовок (опционально)
	if title == "" {
		title = "Untitled"
	}
	if title == "Untitled" {
		title = strings.TrimSuffix(filename, filepath.Ext(filename))
	}

	// Проверка типа файла
	lowerName := strings.ToLower(filename)
	isOMR := strings.HasSuffix(lowerName, ".omr")
	if !isOMR &&
		!strings.HasSuffix(lowerName, ".pdf") &&
		!strings.HasSuffix(lowerName, ".png") &&
		!strings.HasSuffix(lowerName, ".jpg") &&
		!strings.HasSuffix(lowerName, ".jpeg") &&
		!strings.HasSuffix(lowerName, ".tiff") &&
		!strings.HasSuffix(lowerName, ".webp") {
		http.Error(w, "unsupported file type", http.StatusBadRequest)
		return
	}

	// Проверка дубликата
	existingScoreID, err := s.svc.FindScoreIDByHash(ctx, account.ID, sha256Hex)
	if err != nil && !errors.Is(err, service.ErrNotFound) {
		log.Printf("find duplicate score: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err == nil {
		// Дубликат — возвращаем существующий; если паспорт не заполнен, досознаём OCR
		var passportEmpty bool
		var existingPath string
		if state, err := s.svc.ScorePassportState(ctx, existingScoreID); err != nil {
			log.Printf("load duplicate score state: %v", err)
		} else {
			passportEmpty, existingPath = state.PassportEmpty, state.SourcePath
		}
		if migrated, err := filestore.Ensure(ctx, s.svc, existingPath); err != nil {
			log.Printf("migrate duplicate source: %v", err)
		} else {
			existingPath = migrated
		}
		if passportEmpty {
			s.enqueueHeaderOCR(existingScoreID, existingPath, strings.HasSuffix(lowerName, ".pdf"))
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/jobs" {
			job, err := s.jobResponse(ctx, account, existingScoreID)
			if err == nil {
				json.NewEncoder(w).Encode(job)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id":      existingScoreID,
			"message": "duplicate file, returning existing score",
		})
		return
	}

	// Сохранение файла: <sha256><ext>, расширение по сигнатуре (.omr — по имени файла).
	ext := filestore.ExtFor(lowerName, head)
	if ext == "" {
		http.Error(w, "unsupported file type", http.StatusBadRequest)
		return
	}
	if isOMR && ext != ".omr" {
		ext = ".omr"
	}
	filePath := filestore.Path(s.cfg.StoragePath, sha256Hex, ext)
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		log.Printf("create storage dir: %v", err)
		http.Error(w, "failed to save file", http.StatusInternalServerError)
		return
	}
	// Rename атомарен в пределах одной ФС (tmp/ и sources/ в StoragePath).
	if err := os.Rename(tmpPath, filePath); err != nil {
		log.Printf("move temp file: %v", err)
		http.Error(w, "failed to save file", http.StatusInternalServerError)
		return
	}
	tmpPath = ""
	if err := os.Chmod(filePath, 0o644); err != nil {
		log.Printf("chmod file: %v", err)
		os.Remove(filePath)
		http.Error(w, "failed to save file", http.StatusInternalServerError)
		return
	}

	// Определение количества страниц
	pageCount := 1
	if isOMR {
		// .omr — zip: страницы = каталоги sheet#N
		n, err := countOMRSheetsFile(filePath, size)
		if err != nil || n == 0 {
			http.Error(w, "invalid .omr file", http.StatusBadRequest)
			return
		}
		pageCount = n
	} else if strings.HasSuffix(lowerName, ".pdf") {
		pageCount = pdfPageCount(filePath)
	}

	// Создание записи в БД
	score, err := s.svc.CreateScore(ctx, db.NewScore{
		AccountID:    account.ID,
		Title:        title,
		SourcePath:   filePath,
		SHA256Hex:    sha256Hex,
		PageCount:    pageCount,
		TrainConsent: trainConsent,
	})
	if err != nil {
		log.Printf("insert score: %v", err)
		http.Error(w, "failed to create score", http.StatusInternalServerError)
		return
	}

	// Логирование
	if err := s.svc.Audit(ctx, account.ID, "upload", "score", score.ID, map[string]any{"title": title, "size": size}); err != nil {
		log.Printf("audit upload: %v", err)
	}

	// Предраспознавание шапки: название уже из файла, авторов и темп читает OCR
	log.Printf("passport: hook reached score=%s", score.ID)
	s.enqueueHeaderOCR(score.ID, filePath, strings.HasSuffix(lowerName, ".pdf"))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if r.URL.Path == "/api/jobs" {
		job, err := s.jobResponse(ctx, account, score.ID)
		if err == nil {
			json.NewEncoder(w).Encode(job)
			return
		}
	}
	json.NewEncoder(w).Encode(map[string]any{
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
