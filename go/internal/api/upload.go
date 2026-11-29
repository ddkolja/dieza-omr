package api

import (
	"archive/zip"
	"bytes"
	"context"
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

// countOMRSheets — число листов (sheet#N) в .omr zip.
func countOMRSheets(data []byte) (int, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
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

// handleUploadScore обрабатывает загрузку новой партитуры.
func (s *Server) handleUploadScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	// Парсинг multipart формы (максимум 100 МБ)
	if err := r.ParseMultipartForm(100 << 20); err != nil {
		http.Error(w, "invalid multipart form", http.StatusBadRequest)
		return
	}

	// Заголовок (опционально)
	title := r.FormValue("title")
	if title == "" {
		title = "Untitled"
	}

	// Согласие на обучение
	trainConsent := r.FormValue("train_consent") == "true"

	// Файл
	// страница шлёт поле files (можно несколько файлов), новый API — file; берём первый
	file, header, err := r.FormFile("files")
	if err != nil {
		file, header, err = r.FormFile("file")
	}
	if err != nil {
		http.Error(w, `{"detail":"Выберите файл с нотами"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()
	if title == "Untitled" {
		title = strings.TrimSuffix(header.Filename, filepath.Ext(header.Filename))
	}

	// Проверка типа файла
	filename := strings.ToLower(header.Filename)
	isOMR := strings.HasSuffix(filename, ".omr")
	if !isOMR &&
		!strings.HasSuffix(filename, ".pdf") &&
		!strings.HasSuffix(filename, ".png") &&
		!strings.HasSuffix(filename, ".jpg") &&
		!strings.HasSuffix(filename, ".jpeg") &&
		!strings.HasSuffix(filename, ".tiff") &&
		!strings.HasSuffix(filename, ".webp") {
		http.Error(w, "unsupported file type", http.StatusBadRequest)
		return
	}

	// Чтение и хеширование
	hasher := sha256.New()
	fileBytes, err := io.ReadAll(io.TeeReader(file, hasher))
	if err != nil {
		log.Printf("read file: %v", err)
		http.Error(w, "failed to read file", http.StatusInternalServerError)
		return
	}
	sha256Hex := hex.EncodeToString(hasher.Sum(nil))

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
			go s.ocrScoreHeader(context.Background(), existingScoreID, existingPath, strings.HasSuffix(filename, ".pdf"))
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
	head := fileBytes
	if len(head) > 16 {
		head = head[:16]
	}
	ext := filestore.ExtFor(filename, head)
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
	if err := os.WriteFile(filePath, fileBytes, 0644); err != nil {
		log.Printf("write file: %v", err)
		http.Error(w, "failed to save file", http.StatusInternalServerError)
		return
	}

	// Определение количества страниц
	pageCount := 1
	if isOMR {
		// .omr — zip: страницы = каталоги sheet#N
		n, err := countOMRSheets(fileBytes)
		if err != nil || n == 0 {
			http.Error(w, "invalid .omr file", http.StatusBadRequest)
			return
		}
		pageCount = n
	} else if strings.HasSuffix(filename, ".pdf") {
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
	if err := s.svc.Audit(ctx, account.ID, "upload", "score", score.ID, map[string]any{"title": title, "size": len(fileBytes)}); err != nil {
		log.Printf("audit upload: %v", err)
	}

	// Предраспознавание шапки: название уже из файла, авторов и темп читает OCR
	log.Printf("passport: hook reached score=%s", score.ID)
	go s.ocrScoreHeader(context.Background(), score.ID, filePath, strings.HasSuffix(filename, ".pdf"))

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
