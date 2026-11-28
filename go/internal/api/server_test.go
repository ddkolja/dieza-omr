package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

const repoRoot = "../../.."
const scorePDF = "testsets/fixtures/three-pages.pdf"
const selectPages = `{"pages":[1,3],"language":"auto","layout":"original"}`

type testStack struct {
	database             *db.DB
	dsn, storage, secret string
}

func newTestStack(t *testing.T) testStack {
	t.Helper()
	raw := os.Getenv("OMR_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set OMR_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Path != "/dieza_omr_test" || u.Query().Has("dbname") || u.Query().Has("service") {
		t.Fatal("OMR_TEST_DATABASE_URL must be a PostgreSQL URL for dieza_omr_test")
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil || cfg.ConnConfig.Database != "dieza_omr_test" {
		t.Fatal("invalid test database configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := db.Connect(raw)
	if err != nil {
		t.Fatal("cannot connect to dieza_omr_test (check URL, role and server)")
	}
	t.Cleanup(admin.Close)
	var name string
	if err := admin.Pool().QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil || name != "dieza_omr_test" {
		t.Fatal("refusing to migrate outside dieza_omr_test")
	}
	// The generated identifier is lowercase ASCII plus hex; never use a caller-supplied schema.
	schema := fmt.Sprintf("omr_check_%x", randomBytes(t, 16))
	if _, err := admin.Pool().Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Pool().Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("clean test schema: %v", err)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	d, err := db.Connect(u.String())
	if err != nil {
		t.Fatal("cannot connect to isolated test schema")
	}
	t.Cleanup(d.Close)
	var activeSchema, activeDB string
	if err := d.Pool().QueryRow(ctx, `SELECT current_schema(), current_database()`).Scan(&activeSchema, &activeDB); err != nil || activeSchema != schema || activeDB != name {
		t.Fatal("refusing to migrate outside the disposable test schema")
	}
	files, err := filepath.Glob(filepath.Join(repoRoot, "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("find migrations: %v", err)
	}
	for _, path := range files {
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", path, err)
		}
	}
	secret := hex.EncodeToString(randomBytes(t, 32))
	return testStack{d, u.String(), t.TempDir(), secret}
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (s testStack) account(t *testing.T, uid int64) *db.Account {
	t.Helper()
	a, err := s.database.CreateAccount(context.Background(), uid, "OMR test")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (s testStack) grant(t *testing.T, a *db.Account) {
	t.Helper()
	if _, err := s.database.Pool().Exec(context.Background(), `INSERT INTO entitlement (account_id, source, valid_until) VALUES ($1, 'grant', now() + interval '1 hour')`, a.ID); err != nil {
		t.Fatal(err)
	}
}

func (s testStack) cookie(a *db.Account) *http.Cookie {
	body := fmt.Sprintf("%d.%d", a.ID, time.Now().Add(time.Hour).Unix())
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(body))
	return &http.Cookie{Name: CookieName, Value: fmt.Sprintf("%s.%x", body, mac.Sum(nil))}
}

func (s testStack) serve(t *testing.T) testHTTP {
	t.Helper()
	t.Setenv("OMR_SECRET", s.secret)
	ts := httptest.NewServer(New(&config.Config{StoragePath: s.storage}, s.database))
	t.Cleanup(ts.Close)
	client := ts.Client()
	client.Timeout = 15 * time.Second
	return testHTTP{ts.URL, client}
}

type testHTTP struct {
	base   string
	client *http.Client
}

type testResponse struct {
	status int
	header http.Header
	body   []byte
}

func (h testHTTP) request(t *testing.T, method, path string, cookie *http.Cookie, contentType string, body io.Reader) testResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, h.base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return testResponse{resp.StatusCode, resp.Header, data}
}

func (r testResponse) want(t *testing.T, status int) testResponse {
	t.Helper()
	if r.status != status {
		t.Fatalf("HTTP %d, want %d: %.512s", r.status, status, r.body)
	}
	return r
}

func (r testResponse) decode(t *testing.T, into any) {
	t.Helper()
	if !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON, got %q", r.header.Get("Content-Type"))
	}
	if err := json.Unmarshal(r.body, into); err != nil {
		t.Fatal(err)
	}
}

func (h testHTTP) upload(t *testing.T, cookie *http.Cookie, name string, data []byte) testResponse {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return h.request(t, "POST", "/api/jobs", cookie, form.FormDataContentType(), &buf)
}

type jobCard struct {
	ID        string
	Name      string
	Status    string
	PageCount int `json:"page_count"`
	Pages     []int
	Error     string
	Exports   []struct {
		ID         int64
		Kind, Name string
	}
}

func (h testHTTP) uploadPDF(t *testing.T, cookie *http.Cookie) jobCard {
	t.Helper()
	pdf, err := os.ReadFile(filepath.Join(repoRoot, scorePDF))
	if err != nil {
		t.Fatal(err)
	}
	var job jobCard
	h.upload(t, cookie, scorePDF, pdf).want(t, 201).decode(t, &job)
	if job.ID == "" || job.Name != strings.TrimSuffix(filepath.Base(scorePDF), ".pdf") || job.PageCount != 3 || job.Status != "ready" || job.Exports == nil {
		t.Fatalf("unexpected upload card: %+v", job)
	}
	return job
}

func TestUploadStoresSourceWithExtension(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	cookie := s.cookie(s.account(t, 1))
	job := h.uploadPDF(t, cookie)

	var sourcePath string
	if err := s.database.Pool().QueryRow(context.Background(),
		`SELECT source_path FROM score WHERE id = $1`, job.ID).Scan(&sourcePath); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(sourcePath, ".pdf") {
		t.Fatalf("source_path = %q, must end with .pdf", sourcePath)
	}
	if _, err := os.Stat(sourcePath); err != nil {
		t.Fatalf("stored source missing: %v", err)
	}
}

func TestDuplicateUploadMigratesLegacySource(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	cookie := s.cookie(s.account(t, 1))
	job := h.uploadPDF(t, cookie)

	var stored string
	if err := s.database.Pool().QueryRow(context.Background(),
		`SELECT source_path FROM score WHERE id = $1`, job.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	// Сымитировать хранилище старого формата: <sha256> без расширения.
	legacy := strings.TrimSuffix(stored, ".pdf")
	if legacy == stored {
		t.Fatalf("uploaded source has no extension: %q", stored)
	}
	if err := os.Rename(stored, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.database.Pool().Exec(context.Background(),
		`UPDATE score SET source_path = $1 WHERE id = $2`, legacy, job.ID); err != nil {
		t.Fatal(err)
	}

	pdf, err := os.ReadFile(filepath.Join(repoRoot, scorePDF))
	if err != nil {
		t.Fatal(err)
	}
	h.upload(t, cookie, scorePDF, pdf).want(t, 200)

	var migrated string
	if err := s.database.Pool().QueryRow(context.Background(),
		`SELECT source_path FROM score WHERE id = $1`, job.ID).Scan(&migrated); err != nil {
		t.Fatal(err)
	}
	if migrated != stored {
		t.Fatalf("source_path = %q, want migrated %q", migrated, stored)
	}
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("migrated file missing: %v", err)
	}
}

func (h testHTTP) start(t *testing.T, cookie *http.Cookie, id, body string) testResponse {
	t.Helper()
	return h.request(t, "POST", "/api/jobs/"+id+"/start", cookie, "application/json", strings.NewReader(body))
}

func assertJPEG(t *testing.T, r testResponse) {
	t.Helper()
	r.want(t, 200)
	if r.header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected JPEG, got %q", r.header.Get("Content-Type"))
	}
	if _, err := jpeg.Decode(bytes.NewReader(r.body)); err != nil {
		t.Fatal(err)
	}
}

func TestUploadRequiresAuth(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	h.upload(t, nil, "test.pdf", nil).want(t, 401)
	cookie := s.cookie(s.account(t, 1))
	cookie.Value += "0"
	h.upload(t, cookie, "test.pdf", nil).want(t, 401)
}

func TestUploadAndOwnership(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	owner := s.cookie(s.account(t, 1))
	other := s.cookie(s.account(t, 2))
	h.upload(t, owner, "test.txt", []byte("rejected")).want(t, 400)
	var list []jobCard
	h.request(t, "GET", "/api/jobs", owner, "", nil).want(t, 200).decode(t, &list)
	if list == nil || len(list) != 0 {
		t.Fatalf("reject should not create a job: %+v", list)
	}
	job := h.uploadPDF(t, owner)
	path := "/api/jobs/" + job.ID
	h.request(t, "GET", path, owner, "", nil).want(t, 200)
	h.request(t, "GET", path, other, "", nil).want(t, 404)
	h.request(t, "GET", path+"/preview/2", other, "", nil).want(t, 404)
	assertJPEG(t, h.request(t, "GET", path+"/preview/2?thumbnail=true", owner, "", nil))
}

func TestEditRoundTrip(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	owner := s.cookie(s.account(t, 1))
	other := s.cookie(s.account(t, 2))
	job := h.uploadPDF(t, owner)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	run, err := s.database.EnqueueRun(ctx, job.ID, []int{1}, "test-fixture", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.CompleteRun(ctx, run.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	const first = `<note id="explicit"><pitch><step>C</step><alter>-1</alter><octave>4</octave></pitch><duration>1</duration><type>quarter</type><accidental>flat</accidental></note>`
	const rest = `<note><rest/><duration>1</duration><type>quarter</type></note>`
	const target = `<note><pitch><step>G</step><octave>4</octave></pitch><duration>1</duration><type>quarter</type><lyric><text>keep &amp; preserve</text></lyric></note>`
	const fixture = `<?xml version="1.0"?>
<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">
<score-partwise version="3.1"><part-list><score-part id="P1"><part-name>Test</part-name></score-part></part-list><part id="P1"><measure number="1"><attributes><divisions>1</divisions><key><fifths>1</fifths></key><time><beats>3</beats><beat-type>4</beat-type></time><clef><sign>G</sign><line>2</line></clef></attributes>` + first + rest + target + `</measure></part></score-partwise>`
	file := filepath.Join(s.storage, "fixture.musicxml")
	if err := os.WriteFile(file, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(fixture))
	if _, err := s.database.Pool().Exec(ctx, `INSERT INTO export (run_id, kind, path, sha256) VALUES ($1, 'musicxml', $2, $3)`, run.ID, file, digest[:]); err != nil {
		t.Fatal(err)
	}
	edits := "/api/jobs/" + job.ID + "/edits"
	for _, tc := range []struct {
		name, source, id, pitch, fileContent, extension string
		status                                          int
	}{
		{"stale", "export:0", "dz2", `{"step":"D","alter":0,"octave":4}`, fixture + "\n", ".musicxml", 409},
		{"unknown note", "export:0", "dz3", `{"step":"D","alter":0,"octave":4}`, fixture, ".musicxml", 422},
		{"rest", "export:0", "dz1", `{"step":"D","alter":0,"octave":4}`, fixture, ".musicxml", 422},
		{"step", "export:0", "dz2", `{"step":"H","alter":0,"octave":4}`, fixture, ".musicxml", 400},
		{"alter", "export:0", "dz2", `{"step":"B","alter":3,"octave":4}`, fixture, ".musicxml", 400},
		{"octave", "export:0", "dz2", `{"step":"B","alter":0,"octave":10}`, fixture, ".musicxml", 400},
		{"missing octave", "export:0", "dz2", `{"step":"B","alter":0}`, fixture, ".musicxml", 400},
		{"bad index", "export:no", "dz2", `{"step":"D","alter":0,"octave":4}`, fixture, ".musicxml", 400},
		{"unsupported", "export:0", "dz2", `{"step":"D","alter":0,"octave":4}`, fixture, ".pdf", 415},
		{"malformed suffix", "export:0", "dz2", `{"step":"D","alter":0,"octave":4}`, fixture + "<", ".musicxml", 422},
		{"duplicate ID", "export:0", "explicit", `{"step":"D","alter":0,"octave":4}`, strings.Replace(fixture, target, first, 1), ".musicxml", 422},
		{"missing", "export:0", "dz2", `{"step":"D","alter":0,"octave":4}`, "", ".musicxml", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "source"+tc.extension)
			if tc.fileContent != "" {
				if err := os.WriteFile(p, []byte(tc.fileContent), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.database.Pool().Exec(ctx, `UPDATE export SET path=$1 WHERE run_id=$2`, p, run.ID); err != nil {
				t.Fatal(err)
			}
			hash := sha256.Sum256([]byte(tc.fileContent))
			if tc.status == 409 {
				hash = digest
			}
			payload := fmt.Sprintf(`{"source":%q,"sha256":"%x","note_id":%q,"pitch":%s}`, tc.source, hash, tc.id, tc.pitch)
			h.request(t, "POST", edits, owner, "application/json", strings.NewReader(payload)).want(t, tc.status)
			var count int
			if err := s.database.Pool().QueryRow(ctx, `SELECT count(*) FROM edit WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("invalid edit persisted: %d, %v", count, err)
			}
			matches, err := filepath.Glob(filepath.Join(s.storage, "edits", "*", "*"))
			if err != nil || len(matches) != 0 {
				t.Fatalf("invalid edit left files: %v, %v", matches, err)
			}
		})
	}

	if _, err := s.database.Pool().Exec(ctx, `UPDATE export SET path=$1 WHERE run_id=$2`, file, run.ID); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"source":"export:0","sha256":"%x","note_id":"dz2","pitch":{"step":"F","alter":0,"octave":5}}`, digest)
	// A file where the derivative directory should be forces a storage failure.
	block := filepath.Join(s.storage, "edits", fmt.Sprintf("run_%d", run.ID))
	if err := os.MkdirAll(filepath.Dir(block), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(block, nil, 0600); err != nil {
		t.Fatal(err)
	}
	h.request(t, "POST", edits, owner, "application/json", strings.NewReader(payload)).want(t, 500)
	var count int
	if err := s.database.Pool().QueryRow(ctx, `SELECT count(*) FROM edit WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed write persisted %d edits: %v", count, err)
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	type editCard struct {
		ID               string
		Number           int
		SHA256           string  `json:"sha256"`
		SourceSHA256     string  `json:"source_sha256"`
		OriginFinishedAt float64 `json:"origin_finished_at"`
	}
	var saved struct {
		Edit editCard
		Job  struct {
			ID         string
			FinishedAt float64 `json:"finished_at"`
			Edits      []editCard
		}
	}
	h.request(t, "POST", edits, other, "application/json", strings.NewReader(payload)).want(t, 404)
	h.request(t, "POST", edits, owner, "application/json", strings.NewReader(payload)).want(t, 200).decode(t, &saved)
	if saved.Job.ID != job.ID || saved.Edit.ID == "" || saved.Edit.Number != 1 {
		t.Fatalf("unexpected edit response: %+v", saved)
	}
	path := edits + "/" + saved.Edit.ID + "/download/musicxml"
	h.request(t, "GET", path, other, "", nil).want(t, 404)
	download := h.request(t, "GET", path, owner, "", nil).want(t, 200)
	want := strings.Replace(fixture, target, `<note><pitch><step>F</step><octave>5</octave></pitch><duration>1</duration><type>quarter</type><accidental>natural</accidental><lyric><text>keep &amp; preserve</text></lyric></note>`, 1)
	if string(download.body) != want {
		t.Errorf("edit did not change exactly the intended pitch and accidental: %s", download.body)
	}
	if len(saved.Job.Edits) != 1 || saved.Job.Edits[0].OriginFinishedAt != saved.Job.FinishedAt {
		t.Errorf("UI cannot select latest edit: %+v", saved.Job)
	}
	var listed []editCard
	h.request(t, "GET", edits, owner, "", nil).want(t, 200).decode(t, &listed)
	if len(listed) != 1 || listed[0].ID != saved.Edit.ID || listed[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(download.body)) || listed[0].SourceSHA256 != fmt.Sprintf("%x", digest) {
		t.Errorf("edit hashes not persisted: %+v", listed)
	}
	jobURL := "/api/jobs/" + job.ID
	assertScore := func(source string, b []byte) {
		t.Helper()
		var score struct{ MusicXML, SHA256 string }
		url := jobURL + "/score?source=" + source
		h.request(t, "GET", url, other, "", nil).want(t, 404)
		h.request(t, "GET", url, owner, "", nil).want(t, 200).decode(t, &score)
		if score.MusicXML != string(b) || score.SHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) {
			t.Fatalf("wrong browser score for %s", source)
		}
	}
	assertScore("export:0", []byte(fixture))
	assertScore("edit:"+saved.Edit.ID, download.body)
	chain := fmt.Sprintf(`{"source":"edit:%s","sha256":"%x","note_id":"explicit","pitch":{"step":"D","alter":2,"octave":4}}`, saved.Edit.ID, sha256.Sum256(download.body))
	var second struct{ Edit editCard }
	h.request(t, "POST", edits, owner, "application/json", strings.NewReader(chain)).want(t, 200).decode(t, &second)
	if second.Edit.Number != 2 {
		t.Fatalf("invalid chain: %+v", second)
	}
	secondURL := edits + "/" + second.Edit.ID
	want2 := strings.Replace(want, first, `<note id="explicit"><pitch><step>D</step><alter>2</alter><octave>4</octave></pitch><duration>1</duration><type>quarter</type><accidental>double-sharp</accidental></note>`, 1)
	if r := h.request(t, "GET", secondURL+"/download/musicxml", owner, "", nil).want(t, 200); string(r.body) != want2 {
		t.Fatal("second edit did not preserve first edit")
	}
	mxl := h.request(t, "GET", secondURL+"/download/mxl", owner, "", nil).want(t, 200).body
	z, err := zip.NewReader(bytes.NewReader(mxl), int64(len(mxl)))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := fs.ReadFile(z, "score.musicxml"); err != nil || string(b) != want2 {
		t.Fatalf("wrong MXL score: %v", err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != fixture {
		t.Fatalf("original was modified: %v", err)
	}
	if _, err := exec.LookPath("verovio"); err == nil {
		r := h.request(t, "GET", secondURL+"/review", owner, "", nil).want(t, 200)
		if !bytes.Contains(r.body, []byte(`class="note"`)) || !bytes.Contains(r.body, []byte(`id="explicit"`)) {
			t.Fatal("Verovio did not render edited score")
		}
	}
}

func TestPitchEditUsesScoreTimeAndReservesExplicitIDs(t *testing.T) {
	const target = `<note><pitch><step>G</step><octave>4</octave></pitch><duration>1</duration></note>`
	const prior = `<note id="dz1"><pitch><step>F</step><alter>1</alter><octave>4</octave></pitch><duration>1</duration><accidental>sharp</accidental></note>`
	const score = `<score-partwise><part><measure><forward><duration>1</duration></forward>` + target + `<backup><duration>2</duration></backup>` + prior + `</measure></part></score-partwise>`
	want := strings.Replace(score, target, `<note><pitch><step>F</step><octave>4</octave></pitch><duration>1</duration><accidental>natural</accidental></note>`, 1)
	got, err := editNotePitch([]byte(score), "dz2", notePitch{"F", 0, 4})
	if err != nil || string(got) != want {
		t.Fatalf("wrong note or accidental: %s (%v)", got, err)
	}
}

func TestStartWithGrant(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	a := s.account(t, 1)
	owner := s.cookie(a)
	job := h.uploadPDF(t, owner)
	var denied struct{ Error, URL string }
	h.start(t, owner, job.ID, selectPages).want(t, 403).decode(t, &denied)
	if denied.Error != "no_access" || denied.URL != "/subscribe" {
		t.Fatalf("unexpected denial: %+v", denied)
	}
	var count int
	if err := s.database.Pool().QueryRow(context.Background(), `SELECT count(*) FROM run WHERE score_id=$1`, job.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("denied start queued %d runs, error: %v", count, err)
	}
	s.grant(t, a)
	var queued jobCard
	h.start(t, owner, job.ID, selectPages).want(t, 202).decode(t, &queued)
	if queued.ID != job.ID || queued.Status != "queued" || !slices.Equal(queued.Pages, []int{1, 3}) {
		t.Fatalf("unexpected queued card: %+v", queued)
	}
}
