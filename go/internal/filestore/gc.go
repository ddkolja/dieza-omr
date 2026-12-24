package filestore

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// GCOptions configures storage garbage collection for orphaned and soft-deleted files.
type GCOptions struct {
	DryRun bool
	MinAge time.Duration
	Now    func() time.Time
	Logger *slog.Logger
}

// GCReport summarizes the results of a storage GC pass.
type GCReport struct {
	ScannedFiles int
	DeletedFiles int
	DeletedDirs  int
	FreedBytes   int64
	Errors       int
}

// GC removes orphaned source files (e.g. from soft-deleted scores), orphaned cached previews,
// stale temporary uploads, and orphaned run/edit directories under storagePath.
func GC(ctx context.Context, storagePath string, liveSources map[string]struct{}, liveRunIDs map[int64]struct{}, opts GCOptions) (GCReport, error) {
	var rep GCReport
	if storagePath == "" {
		return rep, fmt.Errorf("storage path is empty")
	}
	root := filepath.Clean(storagePath)
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	normalizedLive := make(map[string]struct{}, len(liveSources))
	liveDirs := make(map[string]struct{}, len(liveSources))
	for p := range liveSources {
		cp := filepath.Clean(p)
		normalizedLive[cp] = struct{}{}
		liveDirs[filepath.Dir(cp)] = struct{}{}
	}

	if err := gcSources(ctx, filepath.Join(root, "sources"), normalizedLive, liveDirs, now, opts, logger, &rep); err != nil {
		return rep, err
	}
	if err := gcRuns(ctx, filepath.Join(root, "runs"), liveRunIDs, now, opts, logger, &rep); err != nil {
		return rep, err
	}
	if err := gcEdits(ctx, filepath.Join(root, "edits"), liveRunIDs, now, opts, logger, &rep); err != nil {
		return rep, err
	}

	logger.Info("storage gc finished",
		"dry_run", opts.DryRun,
		"scanned_files", rep.ScannedFiles,
		"deleted_files", rep.DeletedFiles,
		"deleted_dirs", rep.DeletedDirs,
		"freed_bytes", rep.FreedBytes,
		"errors", rep.Errors,
	)
	return rep, nil
}

func isPreviewFile(name string) bool {
	return strings.HasPrefix(name, "preview_p") || strings.HasPrefix(name, "preview300")
}

func isTempUploadFile(name string) bool {
	return strings.HasPrefix(name, ".upload-")
}

func gcSources(ctx context.Context, sourcesDir string, liveSources, liveDirs map[string]struct{}, now time.Time, opts GCOptions, logger *slog.Logger, rep *GCReport) error {
	if _, err := os.Stat(sourcesDir); os.IsNotExist(err) {
		return nil
	}
	type candidate struct {
		path    string
		dir     string
		name    string
		size    int64
		modTime time.Time
	}
	var previews []candidate
	var subdirs []string

	err := filepath.WalkDir(sourcesDir, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			rep.Errors++
			logger.Error("gc walk error", "path", path, "err", walkErr)
			return nil
		}
		if d.IsDir() {
			if path != sourcesDir {
				subdirs = append(subdirs, path)
			}
			return nil
		}
		rep.ScannedFiles++
		info, err := d.Info()
		if err != nil {
			rep.Errors++
			logger.Error("gc stat error", "path", path, "err", err)
			return nil
		}
		if opts.MinAge > 0 && now.Sub(info.ModTime()) < opts.MinAge {
			return nil
		}
		name := d.Name()
		clean := filepath.Clean(path)
		if isPreviewFile(name) {
			previews = append(previews, candidate{path: clean, dir: filepath.Dir(clean), name: name, size: info.Size(), modTime: info.ModTime()})
			return nil
		}
		if isTempUploadFile(name) {
			removeFile(clean, "temp_upload", info.Size(), opts.DryRun, logger, rep)
			return nil
		}
		if _, ok := liveSources[clean]; !ok {
			removeFile(clean, "orphan_source", info.Size(), opts.DryRun, logger, rep)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk sources: %w", err)
	}

	for _, p := range previews {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, hasLive := liveDirs[p.dir]; !hasLive {
			removeFile(p.path, "orphan_preview", p.size, opts.DryRun, logger, rep)
		}
	}

	if !opts.DryRun {
		// Remove empty subdirectories bottom-up.
		for i := len(subdirs) - 1; i >= 0; i-- {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			entries, err := os.ReadDir(subdirs[i])
			if err == nil && len(entries) == 0 {
				if err := os.Remove(subdirs[i]); err == nil {
					rep.DeletedDirs++
				}
			}
		}
	}
	return nil
}

func gcRuns(ctx context.Context, runsDir string, liveRunIDs map[int64]struct{}, now time.Time, opts GCOptions, logger *slog.Logger, rep *GCReport) error {
	entries, err := os.ReadDir(runsDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read runs dir: %w", err)
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !entry.IsDir() {
			continue
		}
		runID, err := strconv.ParseInt(entry.Name(), 10, 64)
		if err != nil {
			continue
		}
		if _, live := liveRunIDs[runID]; live {
			continue
		}
		dirPath := filepath.Join(runsDir, entry.Name())
		removeOrphanRunDir(ctx, dirPath, "orphan_run", now, opts, logger, rep)
	}
	return nil
}

func gcEdits(ctx context.Context, editsDir string, liveRunIDs map[int64]struct{}, now time.Time, opts GCOptions, logger *slog.Logger, rep *GCReport) error {
	entries, err := os.ReadDir(editsDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read edits dir: %w", err)
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run_") {
			continue
		}
		runID, err := strconv.ParseInt(strings.TrimPrefix(entry.Name(), "run_"), 10, 64)
		if err != nil {
			continue
		}
		if _, live := liveRunIDs[runID]; live {
			continue
		}
		dirPath := filepath.Join(editsDir, entry.Name())
		removeOrphanRunDir(ctx, dirPath, "orphan_edit", now, opts, logger, rep)
	}
	return nil
}

func removeOrphanRunDir(ctx context.Context, dirPath, kind string, now time.Time, opts GCOptions, logger *slog.Logger, rep *GCReport) {
	info, err := os.Stat(dirPath)
	if err != nil {
		rep.Errors++
		logger.Error("gc stat dir error", "path", dirPath, "err", err)
		return
	}
	if opts.MinAge > 0 && now.Sub(info.ModTime()) < opts.MinAge {
		return
	}
	var bytesTotal int64
	var filesTotal int
	if err := filepath.WalkDir(dirPath, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			rep.Errors++
			logger.Error("gc walk dir error", "path", dirPath, "err", walkErr)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			bytesTotal += fi.Size()
			filesTotal++
			rep.ScannedFiles++
		}
		return nil
	}); err != nil {
		rep.Errors++
		logger.Error("gc walk dir failed", "path", dirPath, "err", err)
		return
	}
	logger.Info("gc target", "dry_run", opts.DryRun, "kind", kind, "path", dirPath, "files", filesTotal, "bytes", bytesTotal)
	if opts.DryRun {
		rep.DeletedDirs++
		rep.DeletedFiles += filesTotal
		rep.FreedBytes += bytesTotal
		return
	}
	if err := os.RemoveAll(dirPath); err != nil {
		rep.Errors++
		logger.Error("gc remove dir failed", "path", dirPath, "err", err)
		return
	}
	rep.DeletedDirs++
	rep.DeletedFiles += filesTotal
	rep.FreedBytes += bytesTotal
}

func removeFile(path, kind string, size int64, dryRun bool, logger *slog.Logger, rep *GCReport) {
	logger.Info("gc target", "dry_run", dryRun, "kind", kind, "path", path, "bytes", size)
	if dryRun {
		rep.DeletedFiles++
		rep.FreedBytes += size
		return
	}
	if err := os.Remove(path); err != nil {
		rep.Errors++
		logger.Error("gc remove file failed", "path", path, "err", err)
		return
	}
	rep.DeletedFiles++
	rep.FreedBytes += size
}
