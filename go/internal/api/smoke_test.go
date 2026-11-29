package api

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSmoke(t *testing.T) {
	if os.Getenv("OMR_RUN_SMOKE") != "1" {
		t.Skip("run make check for the binary smoke test")
	}
	if os.Getenv("OMR_TEST_DATABASE_URL") == "" {
		t.Fatal("OMR_TEST_DATABASE_URL is required")
	}
	s := newTestStack(t)
	a := s.account(t, 1)
	s.grant(t, a)
	owner := s.cookie(a)
	other := s.cookie(s.account(t, 2))
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	model := os.Getenv("OMR_MODEL_PATH")
	if model == "" {
		model = filepath.Join(root, "models", "dieza-unet-v3.onnx")
	}
	if _, err := os.Stat(model); err != nil {
		t.Fatalf("ONNX model: %v", err)
	}
	dir := t.TempDir()
	for _, command := range []string{"api", "worker"} {
		build := exec.Command("go", "build", "-o", filepath.Join(dir, command), "./cmd/"+command)
		build.Dir = filepath.Join(root, "go")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", command, err, out)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	apiDone := startSmokeProcess(t, filepath.Join(dir, "api"),
		"OMR_DATABASE_URL="+s.dsn, "OMR_STORAGE_PATH="+s.storage,
		"OMR_SESSION_KEY="+s.secret, "OMR_SECRET="+s.secret,
		"OMR_PORT="+port, "OMR_STATIC_DIR="+filepath.Join(root, "app", "static"))
	client := &http.Client{Timeout: 15 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	h := testHTTP{"http://127.0.0.1:" + port, client}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		requireRunning(t, "api", apiDone)
		resp, err := client.Get(h.base + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("API did not become healthy")
		}
	}
	var health struct {
		OK      bool
		Service string
	}
	h.request(t, "GET", "/health", nil, "", nil).want(t, 200).decode(t, &health)
	if !health.OK || health.Service != "dieza-omr" {
		t.Fatalf("unexpected health: %+v", health)
	}
	h.request(t, "GET", "/", owner, "", nil).want(t, 200)
	h.request(t, "GET", "/api/me", nil, "", nil).want(t, 401)
	var me struct{ Entitled bool }
	h.request(t, "GET", "/api/me", owner, "", nil).want(t, 200).decode(t, &me)
	if !me.Entitled {
		t.Fatal("smoke account's grant not visible")
	}
	job := h.uploadFixture(t, owner, smokePDF, 1)
	path := "/api/jobs/" + job.ID
	assertJPEG(t, h.request(t, "GET", path+"/preview/1?thumbnail=true", owner, "", nil))
	h.start(t, owner, job.ID, `{"pages":"all"}`).want(t, 202)
	workerDone := startSmokeProcess(t, filepath.Join(dir, "worker"),
		"OMR_DATABASE_URL="+s.dsn, "OMR_STORAGE_PATH="+s.storage,
		"OMR_SESSION_KEY="+s.secret, "OMR_MODEL_PATH="+model)
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(500 * time.Millisecond) {
		requireRunning(t, "worker", workerDone)
		h.request(t, "GET", path, owner, "", nil).want(t, 200).decode(t, &job)
		switch job.Status {
		case "done":
		case "queued", "running":
			if time.Now().Before(deadline) {
				continue
			}
			t.Fatalf("recognition timed out with status %q", job.Status)
		default:
			t.Fatalf("recognition status %q: %s", job.Status, job.Error)
		}
		break
	}
	if len(job.Exports) == 0 || job.Exports[0].ID <= 0 || job.Exports[0].Kind != "score" || !strings.HasSuffix(job.Exports[0].Name, ".musicxml") {
		t.Fatalf("missing MusicXML export: %+v", job.Exports)
	}
	download := h.request(t, "GET", path+"/download/0", owner, "", nil).want(t, 200)
	var score struct {
		XMLName xml.Name `xml:"score-partwise"`
		Parts   []struct {
			Measures []struct {
				Notes []struct{} `xml:"note"`
			} `xml:"measure"`
		} `xml:"part"`
	}
	if err := xml.Unmarshal(download.body, &score); err != nil {
		t.Fatalf("invalid MusicXML: %v", err)
	}
	notes := 0
	for _, p := range score.Parts {
		for _, m := range p.Measures {
			notes += len(m.Notes)
		}
	}
	if notes == 0 {
		t.Fatal("recognized MusicXML contains no notes")
	}
	file := h.request(t, "GET", fmt.Sprintf("%s/files/%d", path, job.Exports[0].ID), owner, "", nil).want(t, 200)
	if !bytes.Equal(download.body, file.body) {
		t.Fatal("download and files endpoints returned different exports")
	}
	unmetered := h.request(t, "GET", path+"/nometer/musicxml", owner, "", nil).want(t, 200)
	if !bytes.Contains(unmetered.body, []byte(`print-object="no"><beats>`)) ||
		!bytes.Contains(unmetered.body, []byte(`<bar-style>none</bar-style>`)) {
		t.Fatal("expected hidden meters and barlines in the recognized score download")
	}
	unmeteredPath := filepath.Join(dir, "nometer.musicxml")
	if err := os.WriteFile(unmeteredPath, unmetered.body, 0600); err != nil {
		t.Fatal(err)
	}
	unmeteredSVG, err := exec.Command("verovio", unmeteredPath, "-o", "-").Output()
	if err != nil || !bytes.Contains(unmeteredSVG, []byte(`class="note"`)) {
		t.Fatalf("Verovio did not render the no-meter score: %v", err)
	}
	h.request(t, "GET", path+"/download/0", other, "", nil).want(t, 404)
	h.request(t, "GET", path+"/download/99", owner, "", nil).want(t, 404)
	svg := h.request(t, "GET", path+"/review/export:0/1.svg", owner, "", nil).want(t, 200)
	if svg.header.Get("Content-Type") != "image/svg+xml" || !bytes.Contains(svg.body, []byte(`class="note"`)) {
		t.Fatal("expected rendered score SVG with notes, not a placeholder")
	}
	t.Logf("recognized %d notes; JPEG, MusicXML and Verovio SVG verified", notes)
}

func startSmokeProcess(t *testing.T, path string, overrides ...string) <-chan struct{} {
	t.Helper()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), overrides...)
	// The API currently logs part of its DSN at startup; do not pass subprocess logs to CI.
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", filepath.Base(path), err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})
	return done
}

func requireRunning(t *testing.T, name string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
		t.Fatalf("%s exited unexpectedly", name)
	default:
	}
}
