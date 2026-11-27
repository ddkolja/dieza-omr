package api

import (
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/go-chi/chi/v5"
	"dieza-omr/internal/db"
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

	// Проверка прав
	var exists bool
	err := s.db.Pool().QueryRow(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM run r
			JOIN score s ON s.id = r.score_id
			JOIN export e ON e.run_id = r.id
			WHERE r.id = $1 AND e.id = $2 AND s.account_id = $3 AND s.deleted_at IS NULL
		)`,
		runID, exportID, account.ID).Scan(&exists)
	if err != nil || !exists {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}

	// Получение пути к файлу
	var filePath string
	err = s.db.Pool().QueryRow(ctx,
		`SELECT path FROM export WHERE id = $1`,
		exportID).Scan(&filePath)
	if err != nil {
		http.Error(w, "export not found", http.StatusNotFound)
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

	// Находим последний export по score ID
	var path string
	err = s.db.Pool().QueryRow(ctx, `
		SELECT e.path FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE s.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL
		ORDER BY e.id LIMIT 1 OFFSET $3`,
		idParam, account.ID, index).Scan(&path)
	if err != nil {
		http.Error(w, "export not found", http.StatusNotFound)
		return
	}

	http.ServeFile(w, r, path)
}
