package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5"
)

// handleDownloadExport отдаёт файл экспорта.
func (s *Server) handleDownloadExport(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	runIDStr := chi.URLParam(r, "id")
	exportIDStr := chi.URLParam(r, "exportId")

	// Конвертация в int
	var runID, exportID int
	if _, err := fmt.Sscanf(runIDStr, "%d", &runID); err != nil {
		http.Error(w, "invalid run id", http.StatusBadRequest)
		return
	}
	if _, err := fmt.Sscanf(exportIDStr, "%d", &exportID); err != nil {
		http.Error(w, "invalid export id", http.StatusBadRequest)
		return
	}

	// Проверка прав и путь к файлу
	filePath, err := s.svc.ExportPathByID(ctx, account.ID, runID, exportID)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("export path: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Проверка что файл существует
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		http.Error(w, "file not found on disk", http.StatusNotFound)
		return
	}

	// Отдача файла
	http.ServeFile(w, r, filePath)
}

// handleDownload отдаёт файл экспорта по индексу (0-based).
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")
	indexStr := chi.URLParam(r, "index")

	index, err := strconv.Atoi(indexStr)
	if err != nil {
		http.Error(w, "bad index", http.StatusBadRequest)
		return
	}

	// Находим export по score ID и индексу
	path, err := s.svc.ScoreExportPathByIndex(ctx, account.ID, idParam, index)
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("export by index: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.ServeFile(w, r, path)
}
