package api

import (
	"errors"
	"fmt"
	"log/slog"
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
		slog.ErrorContext(ctx, "export path", "err", err, "run_id", runID, "export_id", exportID)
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

// handleDownload отдаёт файл экспорта последнего запуска партитуры по индексу (0-based),
// либо указанного запуска при передаче ?run_id=<id>.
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

	var path string
	if runIDStr := r.URL.Query().Get("run_id"); runIDStr != "" {
		runID, err := strconv.ParseInt(runIDStr, 10, 64)
		if err != nil || runID <= 0 {
			http.Error(w, "bad run_id", http.StatusBadRequest)
			return
		}
		path, err = s.svc.ScoreRunExportPathByIndex(ctx, account.ID, idParam, runID, index)
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, "export not found", http.StatusNotFound)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "export by run and index", "err", err, "score_id", idParam, "run_id", runID, "index", index)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	} else {
		path, err = s.svc.ScoreExportPathByIndex(ctx, account.ID, idParam, index)
		if errors.Is(err, service.ErrNotFound) {
			http.Error(w, "export not found", http.StatusNotFound)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "export by index", "err", err, "score_id", idParam, "index", index)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}

	http.ServeFile(w, r, path)
}
