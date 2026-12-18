package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dieza-omr/internal/db"
)

func TestStreamUploadToTemp(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "tmp")
		data := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCD")
		tmpPath, shaHex, size, head, err := streamUploadToTemp(dir, bytes.NewReader(data), 1024)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer os.Remove(tmpPath)
		if filepath.Dir(tmpPath) != dir {
			t.Fatalf("temp file %q not in %q", tmpPath, dir)
		}
		wantSum := sha256.Sum256(data)
		if shaHex != hex.EncodeToString(wantSum[:]) {
			t.Fatalf("sha = %s, want %x", shaHex, wantSum)
		}
		if size != int64(len(data)) {
			t.Fatalf("size = %d, want %d", size, len(data))
		}
		if !bytes.Equal(head, data[:16]) {
			t.Fatalf("head = %q, want %q", head, data[:16])
		}
		stored, err := os.ReadFile(tmpPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(stored, data) {
			t.Fatalf("temp content differs from input")
		}
	})

	t.Run("limit exceeded", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "tmp")
		_, _, _, _, err := streamUploadToTemp(dir, bytes.NewReader(bytes.Repeat([]byte("a"), 11)), 10)
		if !errors.Is(err, errUploadTooLarge) {
			t.Fatalf("err = %v, want errUploadTooLarge", err)
		}
		assertDirEmpty(t, dir)
	})

	t.Run("reader error", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "tmp")
		_, _, _, _, err := streamUploadToTemp(dir, &failingReader{n: 5}, 1024)
		if err == nil {
			t.Fatal("expected error from failing reader")
		}
		assertDirEmpty(t, dir)
	})
}

type failingReader struct{ n int }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.n > 0 {
		k := f.n
		if k > len(p) {
			k = len(p)
		}
		for i := 0; i < k; i++ {
			p[i] = 'x'
		}
		f.n -= k
		return k, nil
	}
	return 0, errors.New("boom")
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("dir %q not empty: %v", dir, names)
	}
}

func TestUploadTitleAfterFile(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	cookie := s.cookie(s.account(t, 1))

	pdf, err := os.ReadFile(filepath.Join(repoRoot, scorePDF))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("files", "song.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(pdf); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("title", "Название после файла"); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("train_consent", "true"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	var job jobCard
	h.request(t, "POST", "/api/jobs", cookie, form.FormDataContentType(), &buf).want(t, 201).decode(t, &job)
	if job.ID == "" {
		t.Fatal("empty job id")
	}
	if job.Name != "Название после файла" {
		t.Fatalf("name = %q, want title after file", job.Name)
	}
	title := scalar[string](t, s, `SELECT title AS v FROM score WHERE id = #{id}`, db.P("id", job.ID))
	if title != "Название после файла" {
		t.Fatalf("stored title = %q", title)
	}
	consent := scalar[bool](t, s, `SELECT train_consent AS v FROM score WHERE id = #{id}`, db.P("id", job.ID))
	if !consent {
		t.Fatal("train_consent after file not stored")
	}
}

func TestUploadTooLargeIs413(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	cookie := s.cookie(s.account(t, 1))

	old := uploadByteLimit
	uploadByteLimit = 64
	t.Cleanup(func() { uploadByteLimit = old })

	pdf, err := os.ReadFile(filepath.Join(repoRoot, scorePDF))
	if err != nil {
		t.Fatal(err)
	}
	h.upload(t, cookie, scorePDF, pdf).want(t, 413)
	if leftovers := uploadLeftovers(t, s.storage); len(leftovers) != 0 {
		t.Fatalf("leftover upload files after 413: %v", leftovers)
	}
}

func TestEnqueueHeaderOCRBounded(t *testing.T) {
	t.Run("queue full is skipped", func(t *testing.T) {
		s := &Server{ocrSem: make(chan struct{}, 2)}
		s.ocrSem <- struct{}{}
		s.ocrSem <- struct{}{}
		done := make(chan struct{})
		go func() {
			s.enqueueHeaderOCR("score-1", "/nonexistent/path.png", false)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("enqueueHeaderOCR blocked when queue is full")
		}
		if n := len(s.ocrSem); n != 2 {
			t.Fatalf("len(ocrSem) = %d, want 2", n)
		}
	})

	t.Run("slot released after OCR", func(t *testing.T) {
		s := &Server{ocrSem: make(chan struct{}, 2)}
		s.enqueueHeaderOCR("score-2", "/nonexistent/path.png", false)
		deadline := time.Now().Add(5 * time.Second)
		for len(s.ocrSem) != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("ocrSem slot not released: len=%d", len(s.ocrSem))
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

func TestCountOMRSheetsFile(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"sheet#1/page.xml", "sheet#1/extra.txt", "sheet#2/page.xml", "meta.json"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "score.omr")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := countOMRSheetsFile(path, info.Size())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 2 {
		t.Fatalf("countOMRSheetsFile = %d, want 2", n)
	}

	bad := filepath.Join(t.TempDir(), "bad.omr")
	if err := os.WriteFile(bad, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := countOMRSheetsFile(bad, int64(len("not a zip"))); err == nil {
		t.Fatal("expected error for invalid zip")
	}
}
