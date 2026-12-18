package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5/middleware"
)

type stubUploadService struct {
	byHash       map[string]string
	created      []db.NewScore
	createErr    error
	findErr      error
	auditErr     error
	auditedCount int
}

func (s *stubUploadService) FindScoreIDByHash(_ context.Context, _ int64, sha string) (string, error) {
	if s.findErr != nil {
		return "", s.findErr
	}
	if id, ok := s.byHash[sha]; ok {
		return id, nil
	}
	return "", service.ErrNotFound
}

func (s *stubUploadService) ScorePassportState(_ context.Context, _ string) (*db.ScorePassportState, error) {
	return &db.ScorePassportState{PassportEmpty: false}, nil
}

func (s *stubUploadService) RepointScoreSource(_ context.Context, _, _ string) error { return nil }

func (s *stubUploadService) CreateScore(_ context.Context, n db.NewScore) (*db.Score, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	s.created = append(s.created, n)
	return &db.Score{
		ID:         "score-1",
		AccountID:  n.AccountID,
		Title:      n.Title,
		SourcePath: n.SourcePath,
		PageCount:  n.PageCount,
	}, nil
}

func (s *stubUploadService) Audit(_ context.Context, _ int64, _, _, _ string, _ any) error {
	s.auditedCount++
	return s.auditErr
}

func makeMultipartReq(t *testing.T, field, filename string, data []byte, fields map[string]string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if filename != "" {
		part, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/scores", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	ctx := context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 7})
	ctx = context.WithValue(ctx, middleware.RequestIDKey, "req-upload-test")
	return req.WithContext(ctx)
}

func assertNoUploadTemps(t *testing.T, storage string) {
	t.Helper()
	_ = filepath.WalkDir(storage, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".upload-") {
			t.Fatalf("leftover temp upload file: %s", path)
		}
		return nil
	})
}

func TestStreamingUploadFormatsAtomicRenameAndLimits(t *testing.T) {
	storage := t.TempDir()
	up := &stubUploadService{byHash: map[string]string{}}
	srv := &Server{
		cfg:            &config.Config{StoragePath: storage},
		maxUploadBytes: 2048,
		uploadSvc:      up,
	}

	// 1. Valid TIFF upload streams to temp, fsyncs, and atomically renames to content-addressed path.
	tifPayload := append([]byte("II*\x00"), bytes.Repeat([]byte{0x42}, 600)...)
	sum := sha256.Sum256(tifPayload)
	wantHash := hex.EncodeToString(sum[:])

	rec := httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "files", "score.tif", tifPayload, map[string]string{"train_consent": "true"}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("TIFF upload status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(up.created) != 1 || up.created[0].SHA256Hex != wantHash || !strings.HasSuffix(up.created[0].SourcePath, ".tif") {
		t.Fatalf("unexpected created score: %+v", up.created)
	}
	gotBytes, err := os.ReadFile(up.created[0].SourcePath)
	if err != nil || !bytes.Equal(gotBytes, tifPayload) {
		t.Fatalf("stored file mismatch: err=%v len=%d", err, len(gotBytes))
	}
	assertNoUploadTemps(t, storage)

	// 2. Duplicate upload returns 200 and cleans up temp file.
	up.byHash[wantHash] = "existing-score-id"
	rec = httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "file", "dup.tiff", tifPayload, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "existing-score-id") {
		t.Fatalf("duplicate upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertNoUploadTemps(t, storage)

	// 3. Valid WebP upload is accepted and stored with .webp extension.
	webpPayload := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), bytes.Repeat([]byte{0x01}, 128)...)
	rec = httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "files", "page.webp", webpPayload, map[string]string{"title": "My WebP"}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("WebP upload status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(up.created) != 2 || !strings.HasSuffix(up.created[1].SourcePath, ".webp") || up.created[1].Title != "My WebP" {
		t.Fatalf("unexpected webp created score: %+v", up.created)
	}
	assertNoUploadTemps(t, storage)

	// 4. Valid .omr zip counts sheet#N directories directly from streamed temp file.
	var omrBuf bytes.Buffer
	zw := zip.NewWriter(&omrBuf)
	for _, entry := range []string{"sheet#1/info.xml", "sheet#2/info.xml"} {
		w, err := zw.Create(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("<sheet/>")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "files", "choir.omr", omrBuf.Bytes(), nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("OMR upload status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(up.created) != 3 || up.created[2].PageCount != 2 {
		t.Fatalf("expected 2 OMR sheets, got %+v", up.created)
	}
	assertNoUploadTemps(t, storage)

	// 5. Oversized upload is rejected with 413 and cleans up temp file.
	oversized := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("A"), 3000)...)
	rec = httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "files", "big.png", oversized, nil))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	assertNoUploadTemps(t, storage)

	// 6. Spoofed extension with invalid magic bytes is rejected with 400 and cleans up temp file.
	rec = httptest.NewRecorder()
	srv.handleUploadScore(rec, makeMultipartReq(t, "files", "bad.png", []byte("not-actually-a-png"), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad magic upload status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	assertNoUploadTemps(t, storage)
}

type failingMeReader struct{}

func (failingMeReader) Entitled(context.Context, int64) (bool, error) {
	return false, errors.New("db connection lost")
}
func (failingMeReader) IdentityProviders(context.Context, int64) ([]string, error) {
	return nil, nil
}

func TestWriteAPIMeLogs500WithSlog(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	srv := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	ctx := context.WithValue(req.Context(), ctxKeyAccount, &db.Account{ID: 42})
	ctx = context.WithValue(ctx, middleware.RequestIDKey, "req-me-500")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	srv.writeAPIMe(rec, req, failingMeReader{})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	logs := logBuf.String()
	for _, want := range []string{`"level":"ERROR"`, `"request_id":"req-me-500"`, `"path":"/api/me"`, `"db connection lost"`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected %s in slog output, got %s", want, logs)
		}
	}
}
