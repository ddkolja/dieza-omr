package api

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"dieza-omr/internal/db"
)

func TestDownloadUsesLatestRunAndOptionalRunID(t *testing.T) {
	f := newFlow(t)

	writeExport := func(runID int64, name, kind, body string) {
		t.Helper()
		p := filepath.Join(f.storage, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode('00', 'hex'))`,
			db.P("run", runID), db.P("kind", kind), db.P("path", p))
	}

	// Первый запуск: 2 экспорта.
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	run1 := f.runID(t)
	f.setRun(t, run1, "done")
	writeExport(run1, "run1_0.musicxml", "musicxml", "<score id='run1-0'/>")
	writeExport(run1, "run1_1.mxl", "mxl", "run1-1-mxl")

	time.Sleep(5 * time.Millisecond)

	// Второй (последний) запуск: 1 экспорт.
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	run2 := f.runID(t)
	if run2 == run1 {
		t.Fatalf("expected new run id, still %d", run2)
	}
	f.setRun(t, run2, "done")
	writeExport(run2, "run2_0.musicxml", "musicxml", "<score id='run2-0'/>")

	// Без run_id скачивание отдаёт экспорт последнего запуска (run2), а не сквозной OFFSET по всем запускам.
	got := f.h.request(t, "GET", f.path+"/download/0", f.owner, "", nil).want(t, 200)
	if string(got.body) != "<score id='run2-0'/>" {
		t.Fatalf("download/0 = %q, want latest run export", got.body)
	}
	f.h.request(t, "GET", f.path+"/download/1", f.owner, "", nil).want(t, 404)
	f.h.request(t, "GET", f.path+"/download/-1", f.owner, "", nil).want(t, 404)

	// Явный ?run_id= позволяет скачать экспорты конкретного запуска.
	r1e0 := f.h.request(t, "GET", f.path+"/download/0?run_id="+strconv.FormatInt(run1, 10), f.owner, "", nil).want(t, 200)
	if string(r1e0.body) != "<score id='run1-0'/>" {
		t.Fatalf("download/0?run_id=run1 = %q, want run1 export 0", r1e0.body)
	}
	r1e1 := f.h.request(t, "GET", f.path+"/download/1?run_id="+strconv.FormatInt(run1, 10), f.owner, "", nil).want(t, 200)
	if string(r1e1.body) != "run1-1-mxl" {
		t.Fatalf("download/1?run_id=run1 = %q, want run1 export 1", r1e1.body)
	}
	f.h.request(t, "GET", f.path+"/download/0?run_id=bad", f.owner, "", nil).want(t, 400)
	f.h.request(t, "GET", f.path+"/download/0?run_id=0", f.owner, "", nil).want(t, 400)

	// Чужой аккаунт не получает доступ ни к последнему запуску, ни через ?run_id=.
	f.h.request(t, "GET", f.path+"/download/0", f.other, "", nil).want(t, 404)
	f.h.request(t, "GET", f.path+"/download/0?run_id="+strconv.FormatInt(run1, 10), f.other, "", nil).want(t, 404)
}
