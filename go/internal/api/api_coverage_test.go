package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"github.com/go-chi/chi/v5"
)

func withAccountAndParams(r *http.Request, acc *db.Account, params map[string]string) *http.Request {
	ctx := r.Context()
	if acc != nil {
		ctx = context.WithValue(ctx, ctxKeyAccount, acc)
	}
	if len(params) > 0 {
		rctx := chi.NewRouteContext()
		for k, v := range params {
			rctx.URLParams.Add(k, v)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	}
	return r.WithContext(ctx)
}

func TestNotePitchValidAndKeyAccidental(t *testing.T) {
	validCases := []notePitch{
		{Step: "C", Alter: 0, Octave: 4},
		{Step: "A", Alter: -2, Octave: 0},
		{Step: "G", Alter: 2, Octave: 9},
	}
	for _, p := range validCases {
		if !p.valid() {
			t.Errorf("expected %+v to be valid", p)
		}
	}
	invalidCases := []notePitch{
		{Step: "H", Alter: 0, Octave: 4},
		{Step: "", Alter: 0, Octave: 4},
		{Step: "CC", Alter: 0, Octave: 4},
		{Step: "C", Alter: 3, Octave: 4},
		{Step: "C", Alter: -3, Octave: 4},
		{Step: "C", Alter: 0, Octave: -1},
		{Step: "C", Alter: 0, Octave: 10},
	}
	for _, p := range invalidCases {
		if p.valid() {
			t.Errorf("expected %+v to be invalid", p)
		}
	}

	if got := keyAccidental(2, "F"); got != 1 {
		t.Errorf("keyAccidental(2, F) = %v, want 1", got)
	}
	if got := keyAccidental(2, "C"); got != 1 {
		t.Errorf("keyAccidental(2, C) = %v, want 1", got)
	}
	if got := keyAccidental(2, "G"); got != 0 {
		t.Errorf("keyAccidental(2, G) = %v, want 0", got)
	}
	if got := keyAccidental(-3, "B"); got != -1 {
		t.Errorf("keyAccidental(-3, B) = %v, want -1", got)
	}
	if got := keyAccidental(-3, "A"); got != -1 {
		t.Errorf("keyAccidental(-3, A) = %v, want -1", got)
	}
	if got := keyAccidental(-3, "D"); got != 0 {
		t.Errorf("keyAccidental(-3, D) = %v, want 0", got)
	}
}

func TestEditNotePitchSuccessAndErrors(t *testing.T) {
	baseXML := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">
<score-partwise version="3.1">
  <part id="P1">
    <measure number="1">
      <attributes><key><fifths>1</fifths></key></attributes>
      <note><rest/><duration>4</duration></note>
      <note id="n2"><grace/><pitch><step>F</step><alter>1</alter><octave>4</octave></pitch><stem>up</stem></note>
      <note><pitch><step>F</step><alter>1</alter><octave>4</octave></pitch><duration>4</duration><staff>1</staff></note>
      <backup><duration>4</duration></backup>
      <forward><duration>4</duration></forward>
      <note id="target"><pitch><step>G</step><octave>4</octave></pitch><duration>4</duration><accidental>natural</accidental><stem>up</stem></note>
      <note><chord/><pitch><step>B</step><octave>4</octave></pitch><duration>4</duration></note>
    </measure>
  </part>
</score-partwise>`

	t.Run("edits target note and emits accidental when different from key/context", func(t *testing.T) {
		out, err := editNotePitch([]byte(baseXML), "target", notePitch{Step: "F", Alter: 0, Octave: 4})
		if err != nil {
			t.Fatalf("editNotePitch: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, "<!DOCTYPE score-partwise") {
			t.Error("DOCTYPE was stripped")
		}
		if !strings.Contains(s, `<note id="target"><pitch><step>F</step><octave>4</octave></pitch><duration>4</duration><accidental>natural</accidental><stem>up</stem></note>`) {
			t.Errorf("unexpected edited XML:\n%s", s)
		}
	})

	t.Run("edits dz generated ID and adds alter", func(t *testing.T) {
		// Note 1 (rest) -> dz1, Note 2 (id=n2), Note 3 (F#4) -> dz2
		out, err := editNotePitch([]byte(baseXML), "dz2", notePitch{Step: "C", Alter: 1, Octave: 5})
		if err != nil {
			t.Fatalf("editNotePitch dz2: %v", err)
		}
		s := string(out)
		if !strings.Contains(s, `<pitch><step>C</step><alter>1</alter><octave>5</octave></pitch><duration>4</duration><accidental>sharp</accidental><staff>1</staff>`) {
			t.Errorf("unexpected dz2 XML:\n%s", s)
		}
	})

	errCases := []struct {
		name string
		xml  string
		id   string
		p    notePitch
		sub  string
	}{
		{"malformed xml", `<score-partwise><broken`, "n1", notePitch{Step: "C", Octave: 4}, ""},
		{"missing root", `<?xml version="1.0"?>`, "n1", notePitch{Step: "C", Octave: 4}, "missing score-partwise root"},
		{"wrong root", `<other/>`, "n1", notePitch{Step: "C", Octave: 4}, "expected one score-partwise"},
		{"text outside score", `oops<score-partwise/>`, "n1", notePitch{Step: "C", Octave: 4}, "text outside score"},
		{"unexpected directive", `<!DOCTYPE evil><score-partwise/>`, "n1", notePitch{Step: "C", Octave: 4}, "unexpected XML directive"},
		{"duplicate note id", `<score-partwise><part><measure><note id="a"><rest/></note><note id="a"><rest/></note></measure></part></score-partwise>`, "a", notePitch{Step: "C", Octave: 4}, "duplicate note ID"},
		{"rest not editable", `<score-partwise><part><measure><note id="r1"><rest/></note></measure></part></score-partwise>`, "r1", notePitch{Step: "C", Octave: 4}, "no editable pitch"},
		{"multiple pitches", `<score-partwise><part><measure><note id="n1"><pitch><step>C</step><octave>4</octave></pitch><pitch><step>D</step><octave>4</octave></pitch></note></measure></part></score-partwise>`, "n1", notePitch{Step: "E", Octave: 4}, "multiple pitches"},
		{"invalid source pitch", `<score-partwise><part><measure><note id="n1"><pitch><step>Z</step><octave>4</octave></pitch></note></measure></part></score-partwise>`, "n1", notePitch{Step: "E", Octave: 4}, "invalid source pitch"},
		{"multiple accidentals", `<score-partwise><part><measure><note id="n1"><pitch><step>C</step><octave>4</octave></pitch><accidental>sharp</accidental><accidental>flat</accidental></note></measure></part></score-partwise>`, "n1", notePitch{Step: "E", Octave: 4}, "multiple accidentals"},
		{"invalid element order", `<score-partwise><part><measure><note id="n1"><accidental>sharp</accidental><pitch><step>C</step><octave>4</octave></pitch></note></measure></part></score-partwise>`, "n1", notePitch{Step: "E", Octave: 4}, "invalid note element order"},
		{"unchanged pitch", `<score-partwise><part><measure><note id="n1"><pitch><step>C</step><octave>4</octave></pitch></note></measure></part></score-partwise>`, "n1", notePitch{Step: "C", Octave: 4}, "pitch is unchanged"},
		{"not found", `<score-partwise><part><measure><note id="n1"><pitch><step>C</step><octave>4</octave></pitch></note></measure></part></score-partwise>`, "missing", notePitch{Step: "D", Octave: 4}, "not found"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := editNotePitch([]byte(tc.xml), tc.id, tc.p)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tc.sub != "" && !strings.Contains(err.Error(), tc.sub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.sub)
			}
		})
	}
}

func TestNoMeterHideAndPackMXL(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?>
<score-partwise version="3.1">
  <part id="P1">
    <measure number="1">
      <attributes><time print-object="yes"><beats>4</beats><beat-type>4</beat-type></time></attributes>
      <barline location="left"><bar-style>heavy-light</bar-style></barline>
      <barline location="right"><bar-style>regular</bar-style></barline>
    </measure>
    <measure number="2">
      <barline location="right"><repeat direction="backward"/></barline>
    </measure>
    <measure number="3">
      <barline location="right"/>
    </measure>
    <measure number="4"/>
  </part>
</score-partwise>`

	stripped, err := hideMeterNotation([]byte(src))
	if err != nil {
		t.Fatalf("hideMeterNotation: %v", err)
	}
	out := string(stripped)
	if !strings.Contains(out, `<time print-object="no">`) {
		t.Errorf("expected print-object=\"no\" on time:\n%s", out)
	}
	if !strings.Contains(out, `<barline location="left"><bar-style>heavy-light</bar-style></barline>`) {
		t.Errorf("left barline must remain untouched:\n%s", out)
	}
	if !strings.Contains(out, `<barline location="right"><bar-style>none</bar-style></barline>`) {
		t.Errorf("regular barline should become none:\n%s", out)
	}
	if !strings.Contains(out, `<repeat direction="backward"/>`) {
		t.Errorf("repeat barline must remain untouched:\n%s", out)
	}
	if !strings.Contains(out, `<measure number="4"><barline location="right"><bar-style>light-heavy</bar-style></barline></measure>`) {
		t.Errorf("final self-closing measure should get light-heavy barline:\n%s", out)
	}

	mxl, err := packMXL(stripped)
	if err != nil {
		t.Fatalf("packMXL: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(mxl), int64(len(mxl)))
	if err != nil {
		t.Fatalf("open packed MXL zip: %v", err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("zip entries = %d, want 3", len(zr.File))
	}
	if zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Errorf("first zip entry = (%q, method=%d), want (mimetype, Store)", zr.File[0].Name, zr.File[0].Method)
	}
	rc, err := zr.File[2].Open()
	if err != nil {
		t.Fatal(err)
	}
	gotScore, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(gotScore, stripped) {
		t.Error("score.musicxml content mismatch inside MXL")
	}

	for _, bad := range []string{``, `<other/>`, `bad<score-partwise/>`} {
		if _, err := hideMeterNotation([]byte(bad)); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestPassportOCRHelpersAndSaveValidation(t *testing.T) {
	tw := tempoWords()
	if len(tw) == 0 {
		t.Fatal("tempoWords returned empty list")
	}
	for i := 1; i < len(tw); i++ {
		if len(tw[i]) > len(tw[i-1]) {
			t.Fatalf("tempoWords not sorted longest-first at %d: %q > %q", i, tw[i], tw[i-1])
		}
	}

	ocr := strings.Join([]string{
		strings.Repeat("x", 121),
		"Andante espressivo",
		"Текст М. Лермонтов Музыка С. Танеев",
		"Слова А. Пушкина",
	}, "\n")
	comp, lyr, tempo := parseHeaderOCR(ocr)
	if comp != "С. Танеев" || lyr != "М. Лермонтов" || tempo != "Andante espressivo" {
		t.Fatalf("parseHeaderOCR = (%q, %q, %q)", comp, lyr, tempo)
	}
	if got := afterKeyword("Музыка: ", []string{"Музыка"}); got != "Музыка: " {
		t.Errorf("afterKeyword trailing = %q", got)
	}
	if got := afterKeyword("Без ключа", []string{"Музыка"}); got != "Без ключа" {
		t.Errorf("afterKeyword missing = %q", got)
	}

	srv := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/api/jobs/1/passport", strings.NewReader("{bad"))
	req = withAccountAndParams(req, &db.Account{ID: 1}, map[string]string{"id": "1"})
	rec := httptest.NewRecorder()
	srv.handlePassportSave(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("handlePassportSave bad json = %d, want 400", rec.Code)
	}
}

func TestAdminForbiddenWithoutDB(t *testing.T) {
	srv := &Server{}
	nonAdmin := &db.Account{ID: 5, IsAdmin: false}
	for _, tc := range []struct {
		name string
		h    http.HandlerFunc
	}{
		{"access", srv.handleAdminAccess},
		{"grant", srv.handleAdminGrant},
		{"promo", srv.handleAdminPromo},
		{"promoToggle", srv.handleAdminPromoToggle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := withAccountAndParams(httptest.NewRequest(http.MethodPost, "/admin/access", nil), nonAdmin, nil)
			rec := httptest.NewRecorder()
			tc.h(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
		})
	}
}

func TestHandlersValidationWithoutDB(t *testing.T) {
	srv := &Server{cfg: &config.Config{SessionKey: strings.Repeat("k", 32)}}
	acc := &db.Account{ID: 7, IsAdmin: true}

	t.Run("handleMe", func(t *testing.T) {
		name := "Иван"
		a := &db.Account{ID: 42, DisplayName: &name, IsAdmin: true}
		req := withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/v1/me", nil), a, nil)
		rec := httptest.NewRecorder()
		srv.handleMe(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_admin":true`) {
			t.Fatalf("handleMe = %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("download validation", func(t *testing.T) {
		req := withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/v1/runs/x/exports/1", nil), acc, map[string]string{"id": "bad", "exportId": "1"})
		rec := httptest.NewRecorder()
		srv.handleDownloadExport(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad run id = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/v1/runs/1/exports/x", nil), acc, map[string]string{"id": "1", "exportId": "bad"})
		rec = httptest.NewRecorder()
		srv.handleDownloadExport(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad export id = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/download/abc", nil), acc, map[string]string{"id": "1", "index": "abc"})
		rec = httptest.NewRecorder()
		srv.handleDownload(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad index = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/nometer/pdf", nil), acc, map[string]string{"id": "1", "format": "pdf"})
		rec = httptest.NewRecorder()
		srv.handleNoMeterDownload(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad nometer format = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/review/export:0/0.svg", nil), acc, map[string]string{"id": "1", "key": "export:0", "page": "0.svg"})
		rec = httptest.NewRecorder()
		srv.handleReviewSVG(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad review page = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/files/bad", nil), acc, map[string]string{"id": "1", "fileId": "bad"})
		rec = httptest.NewRecorder()
		srv.handleFileDownload(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad fileId = %d, want 400", rec.Code)
		}

		req = withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/edits/e1/download/pdf", nil), acc, map[string]string{"id": "1", "editId": "e1", "format": "pdf"})
		rec = httptest.NewRecorder()
		srv.handleEditDownload(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad edit download format = %d, want 400", rec.Code)
		}

		tmpXML := filepath.Join(t.TempDir(), "s.musicxml")
		_ = os.WriteFile(tmpXML, []byte("<score-partwise/>"), 0o644)
		svg, err := renderMusicXMLToSVG(tmpXML, 2)
		if err != nil || !strings.Contains(svg, "<svg") {
			t.Errorf("renderMusicXMLToSVG = (%q, %v)", svg, err)
		}
		if _, err := renderMusicXMLToSVG(filepath.Join(t.TempDir(), "missing.musicxml"), 1); err == nil {
			t.Error("expected error for missing musicxml file")
		}
	})

	t.Run("support and promo validation", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.handleSupportPost(rec, httptest.NewRequest(http.MethodPost, "/api/support", strings.NewReader(`{"contact":"ab","message":"hi"}`)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("short contact = %d, want 400", rec.Code)
		}

		rec = httptest.NewRecorder()
		srv.handlePromo(rec, httptest.NewRequest(http.MethodGet, "/promo?msg=Hello", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Hello") {
			t.Errorf("handlePromo = %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("edits validation", func(t *testing.T) {
		if got := mustJSON(map[string]int{"a": 1}); got != `{"a":1}` {
			t.Errorf("mustJSON = %q", got)
		}
		badBodies := []string{
			`{bad`,
			`{"source":"export:0","sha256":"zz","note_id":"n1","pitch":{"step":"C","octave":4}}`,
			fmt.Sprintf(`{"source":"export:0","sha256":"%s","note_id":"","pitch":{"step":"C","octave":4}}`, strings.Repeat("00", 32)),
			fmt.Sprintf(`{"source":"export:0","sha256":"%s","note_id":"n1","pitch":{"step":"H","octave":4}}`, strings.Repeat("00", 32)),
			fmt.Sprintf(`{"source":"badsrc","sha256":"%s","note_id":"n1","pitch":{"step":"C","octave":4}}`, strings.Repeat("00", 32)),
		}
		for _, body := range badBodies {
			req := withAccountAndParams(httptest.NewRequest(http.MethodPost, "/api/jobs/1/edits", strings.NewReader(body)), acc, map[string]string{"id": "1"})
			rec := httptest.NewRecorder()
			srv.handleSaveEdit(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("handleSaveEdit(%s) = %d, want 400", body, rec.Code)
			}
		}

		req := withAccountAndParams(httptest.NewRequest(http.MethodGet, "/api/jobs/1/score?source=bad", nil), acc, map[string]string{"id": "1"})
		rec := httptest.NewRecorder()
		srv.handleReadScore(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("handleReadScore bad source = %d, want 400", rec.Code)
		}
	})

	t.Run("runs helpers and engines without DB", func(t *testing.T) {
		sVal := "hello"
		if got := strPtr(nil); got != nil {
			t.Errorf("strPtr(nil) = %v, want nil", got)
		}
		if got := strPtr(&sVal); got != "hello" {
			t.Errorf("strPtr = %v, want hello", got)
		}
		if got := stringPtr(nil); got != "" {
			t.Errorf("stringPtr(nil) = %q", got)
		}
		if got := stringPtr(&sVal); got != "hello" {
			t.Errorf("stringPtr = %q", got)
		}
		if got := floatPtrTime(nil); got != 0 {
			t.Errorf("floatPtrTime(nil) = %v", got)
		}
		tm := time.Unix(1700000000, 0)
		if got := floatPtrTime(&tm); got != 1700000000 {
			t.Errorf("floatPtrTime = %v", got)
		}

		rec := httptest.NewRecorder()
		srv.handleEngines(rec, httptest.NewRequest(http.MethodGet, "/api/engines", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"engines"`) {
			t.Errorf("handleEngines = %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("auth helpers", func(t *testing.T) {
		s2 := &Server{cfg: &config.Config{BaseURL: "https://omr.example.com:8443/sub"}}
		if host := s2.baseURLHost(); host != "omr.example.com:8443" {
			t.Errorf("baseURLHost = %q", host)
		}
		rec := httptest.NewRecorder()
		called := false
		s2.withAuthPage(func(w http.ResponseWriter, r *http.Request) { called = true })(rec, httptest.NewRequest(http.MethodGet, "/promo", nil))
		if called || rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "dieza.net/login") {
			t.Errorf("withAuthPage legacy redirect failed: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
		}
	})

	t.Run("noCache and getAccountFromRequest", func(t *testing.T) {
		called := false
		h := noCache(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/x.js", nil))
		if !called || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("noCache failed: called=%v header=%q", called, rec.Header().Get("Cache-Control"))
		}

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: CookieName, Value: srv.cookieValue(99)})
		if id, err := srv.getAccountFromRequest(req); err != nil || id != 99 {
			t.Errorf("getAccountFromRequest = (%d, %v), want (99, nil)", id, err)
		}
		if _, err := srv.getAccountFromRequest(httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
			t.Error("expected error when no cookies present")
		}
	})
}

func TestAPICoverageIntegration(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	ctx := context.Background()

	// /health
	h.request(t, http.MethodGet, "/health", nil, "", nil).want(t, http.StatusOK)

	// Admin flow
	adminAcc := s.account(t, 501)
	s.exec(t, `UPDATE account SET is_admin = true WHERE id = #{id}`, db.P("id", adminAcc.ID))
	adminCookie := s.cookie(adminAcc)
	userAcc := s.account(t, 502)
	userCookie := s.cookie(userAcc)

	form := url.Values{"uid": {itoa(userAcc.ID)}, "days": {"10"}, "note": {"tester"}}
	h.request(t, http.MethodPost, "/admin/access/grant", adminCookie, "application/x-www-form-urlencoded", strings.NewReader(form.Encode())).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/admin/access?q=OMR", adminCookie, "", nil).want(t, http.StatusOK)
	promoForm := url.Values{"code": {"COV10"}, "days": {"14"}, "max_uses": {"2"}, "note": {"cov"}}
	h.request(t, http.MethodPost, "/admin/access/promo", adminCookie, "application/x-www-form-urlencoded", strings.NewReader(promoForm.Encode())).want(t, http.StatusOK)
	toggleForm := url.Values{"code": {"COV10"}, "active": {"false"}}
	h.request(t, http.MethodPost, "/admin/access/promo-toggle", adminCookie, "application/x-www-form-urlencoded", strings.NewReader(toggleForm.Encode())).want(t, http.StatusOK)
	revokeForm := url.Values{"uid": {itoa(userAcc.ID)}, "days": {"0"}}
	h.request(t, http.MethodPost, "/admin/access/grant", adminCookie, "application/x-www-form-urlencoded", strings.NewReader(revokeForm.Encode())).want(t, http.StatusOK)

	// Support & Promo & Subscribe
	h.request(t, http.MethodPost, "/api/support", nil, "application/json", strings.NewReader(`{"contact":"a@b.c","message":"help"}`)).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/subscribe", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodPost, "/promo", userCookie, "application/x-www-form-urlencoded", strings.NewReader("code=UNKNOWN")).want(t, http.StatusOK)

	// Score, exports, download, nometer, passport, edits
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?><score-partwise version="3.1"><part id="P1"><measure number="1"><attributes><time><beats>4</beats><beat-type>4</beat-type></time></attributes><note id="n1"><pitch><step>C</step><octave>4</octave></pitch><duration>4</duration></note></measure></part></score-partwise>`
	exportPath := filepath.Join(s.storage, "cov_export.musicxml")
	if err := os.WriteFile(exportPath, []byte(xmlDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	sc, err := s.database.CreateScore(ctx, db.NewScore{AccountID: userAcc.ID, Title: "CovScore", SourcePath: exportPath, SHA256Hex: "00", PageCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.database.EnqueueRun(ctx, sc.ID, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	s.exec(t, `UPDATE run SET status = 'done', finished_at = now() WHERE id = #{id}`, db.P("id", run.ID))
	sum := sha256.Sum256([]byte(xmlDoc))
	if err := s.database.AddExport(ctx, run.ID, "musicxml", exportPath, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}

	h.request(t, http.MethodGet, "/api/jobs", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/v1/scores", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/v1/scores/"+sc.ID, userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/v1/scores/missing", userCookie, "", nil).want(t, http.StatusNotFound)

	h.request(t, http.MethodPost, "/api/jobs/"+sc.ID+"/passport", userCookie, "application/json", strings.NewReader(`{"title":"New","composer":"Comp"}`)).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/download/0", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/download/9", userCookie, "", nil).want(t, http.StatusNotFound)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/nometer/musicxml", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/nometer/mxl", userCookie, "", nil).want(t, http.StatusOK)

	// Read score & save edit
	var readResp struct {
		MusicXML string `json:"musicxml"`
		SHA256   string `json:"sha256"`
	}
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/score?source=export:0", userCookie, "", nil).want(t, http.StatusOK).decode(t, &readResp)
	editBody := fmt.Sprintf(`{"source":"export:0","sha256":%q,"note_id":"n1","pitch":{"step":"D","alter":0,"octave":4}}`, readResp.SHA256)
	h.request(t, http.MethodPost, "/api/jobs/"+sc.ID+"/edits", userCookie, "application/json", strings.NewReader(editBody)).want(t, http.StatusOK)
	// Stale SHA returns 409
	staleBody := fmt.Sprintf(`{"source":"export:0","sha256":%q,"note_id":"n1","pitch":{"step":"E","alter":0,"octave":4}}`, strings.Repeat("aa", 32))
	h.request(t, http.MethodPost, "/api/jobs/"+sc.ID+"/edits", userCookie, "application/json", strings.NewReader(staleBody)).want(t, http.StatusConflict)

	// Edits list, download, review, review SVG, file download, saved flow, delete result & score
	var edits []struct {
		ID string `json:"id"`
	}
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/edits", userCookie, "", nil).want(t, http.StatusOK).decode(t, &edits)
	if len(edits) == 1 {
		h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/edits/"+edits[0].ID+"/download/musicxml", userCookie, "", nil).want(t, http.StatusOK)
		h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/edits/"+edits[0].ID+"/download/mxl", userCookie, "", nil).want(t, http.StatusOK)
		h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/edits/"+edits[0].ID+"/review?page=1", userCookie, "", nil).want(t, http.StatusOK)
	}
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/review/export:0/1.svg", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/v1/runs/"+itoa(run.ID), userCookie, "", nil).want(t, http.StatusNotFound) // expects score UUID
	h.request(t, http.MethodGet, "/api/v1/runs/"+sc.ID, userCookie, "", nil).want(t, http.StatusOK)
	exportID := scalar[int64](t, s, `SELECT id AS v FROM export WHERE run_id = #{r} LIMIT 1`, db.P("r", run.ID))
	h.request(t, http.MethodGet, fmt.Sprintf("/api/v1/runs/%d/exports/%d", run.ID, exportID), userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, fmt.Sprintf("/api/jobs/%s/files/%d", sc.ID, exportID), userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodPost, "/api/jobs/"+sc.ID+"/start", userCookie, "application/json", strings.NewReader(`{}`)).want(t, http.StatusForbidden)
	h.request(t, http.MethodPost, "/api/jobs/"+sc.ID+"/save", userCookie, "application/json", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/saved", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/saved/download/musicxml", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodGet, "/api/jobs/"+sc.ID+"/saved/review?page=1", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodDelete, "/api/jobs/"+sc.ID+"/saved", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodDelete, "/api/jobs/"+sc.ID+"/result", userCookie, "", nil).want(t, http.StatusOK)
	h.request(t, http.MethodDelete, "/api/jobs/"+sc.ID, userCookie, "", nil).want(t, http.StatusOK)
}
