package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/db"
)

const meteredScore = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 3.1 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">
<score-partwise version="3.1"><movement-title>Complete score</movement-title>
<part-list><score-part id="P1"><part-name>Voice</part-name></score-part></part-list>
<part id="P1">
<measure number="0" implicit="yes"><attributes><divisions>4</divisions><key><fifths>1</fifths></key><time symbol="common"><beats>4</beats><beat-type>4</beat-type></time></attributes>
<note><pitch><step>C</step><octave>4</octave></pitch><duration>4</duration><voice>1</voice><type>quarter</type><lyric><text>A &amp; B</text></lyric></note></measure>
<measure number="1"><attributes><time number="1"><beats>3</beats><beat-type>4</beat-type></time></attributes>
<direction><direction-type><metronome><beat-unit>quarter</beat-unit><per-minute>90</per-minute></metronome></direction-type></direction>
<note><rest/><duration>12</duration></note><barline><bar-style>regular</bar-style></barline></measure>
<measure number="2"><barline location="left"><bar-style>heavy-light</bar-style><repeat direction="forward"/></barline>
<note><rest/><duration>12</duration></note><barline location="right"><bar-style>light-heavy</bar-style><repeat direction="backward"/></barline></measure>
<measure number="3"><note><rest/><duration>12</duration></note><barline><bar-style>light-light</bar-style></barline></measure>
<measure number="4"><note><rest/><duration>12</duration></note><barline location="left"/><barline><ending number="1" type="stop"/></barline></measure>
</part></score-partwise>`

func TestNoMeterDownload(t *testing.T) {
	s := newTestStack(t)
	h := s.serve(t)
	owner := s.cookie(s.account(t, 1))
	other := s.cookie(s.account(t, 2))
	job := h.uploadPDF(t, owner)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	newRun := func(done bool) int64 {
		run, err := s.database.EnqueueRun(ctx, job.ID, []int{1}, "test-fixture", "go", nil)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if err := s.database.CompleteRun(ctx, run.ID, "done", nil); err != nil {
				t.Fatal(err)
			}
		}
		return run.ID
	}
	insert := func(runID int64, kind, name, contents string) int64 {
		file := filepath.Join(s.storage, name)
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte(contents))
		return scalar[int64](t, s, `INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode(#{sha}, 'hex')) RETURNING id AS v`,
			db.P("run", runID), db.P("kind", kind), db.P("path", file), db.P("sha", hex.EncodeToString(digest[:])))
	}
	base := "/api/jobs/" + job.ID
	assertCard := func(want bool) {
		t.Helper()
		var card struct{ Unmetered *bool }
		h.request(t, "GET", base, owner, "", nil).want(t, 200).decode(t, &card)
		if card.Unmetered == nil || *card.Unmetered != want {
			t.Errorf("job card unmetered: %v; want %t", card.Unmetered != nil && *card.Unmetered, want)
		}
	}
	assertCard(false) // No run.
	old, latest := newRun(true), newRun(true)
	insert(latest, "mxl", "score.mxl", "Compressed sibling")
	insert(latest, "page", "page-1.musicxml", "Per-page export")
	assertCard(false) // No combined MusicXML in the latest run.
	originalID := insert(latest, "musicxml", "score.musicxml", meteredScore)
	assertCard(true)
	t.Run("hide_notation", func(t *testing.T) {
		r := h.request(t, "GET", base+"/nometer/musicxml", owner, "", nil).want(t, 200)
		assertNoMeterScore(t, r.body)
	})
	insert(old, "musicxml", "older.musicxml", "Older run, higher export ID")
	insert(newRun(false), "musicxml", "unfinished.musicxml", "Unfinished run")
	assertCard(false) // The card represents the unfinished latest run.

	var transformed []byte
	t.Run("musicxml", func(t *testing.T) {
		r := h.request(t, "GET", base+"/nometer/musicxml", owner, "", nil).want(t, 200)
		transformed = r.body
		assertNoMeterScore(t, transformed)
		assertNoMeterAttachment(t, r, "application/vnd.recordare.musicxml+xml", "score-nometer.musicxml")
	})
	t.Run("mxl", func(t *testing.T) {
		r := h.request(t, "GET", base+"/nometer/mxl", owner, "", nil).want(t, 200)
		z, err := zip.NewReader(bytes.NewReader(r.body), int64(len(r.body)))
		if err != nil {
			t.Fatal(err)
		}
		const mxlType = "application/vnd.recordare.musicxml"
		if len(z.File) == 0 || z.File[0].Name != "mimetype" || z.File[0].Method != zip.Store || len(z.File[0].Extra) != 0 {
			t.Fatal("mxl does not begin with an uncompressed mimetype entry")
		}
		readEntry := func(name string) []byte {
			f, err := z.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if got := string(readEntry("mimetype")); got != mxlType {
			t.Fatalf("unexpected mimetype: %q", got)
		}
		var container struct {
			XMLName xml.Name `xml:"container"`
			Root    struct {
				Path      string `xml:"full-path,attr"`
				MediaType string `xml:"media-type,attr"`
			} `xml:"rootfiles>rootfile"`
		}
		if err := xml.Unmarshal(readEntry("META-INF/container.xml"), &container); err != nil {
			t.Fatal(err)
		}
		if container.Root.MediaType != "application/vnd.recordare.musicxml+xml" {
			t.Fatalf("wrong rootfile media type: %q", container.Root.MediaType)
		}
		b := readEntry(container.Root.Path)
		assertNoMeterScore(t, b)
		if transformed != nil && !bytes.Equal(b, transformed) {
			t.Fatal("MXL rootfile differs from the transformed XML download")
		}
		assertNoMeterAttachment(t, r, mxlType, "score-nometer.mxl")
	})
	t.Run("original", func(t *testing.T) {
		r := h.request(t, "GET", base+"/files/"+strconv.FormatInt(originalID, 10), owner, "", nil).want(t, 200)
		if string(r.body) != meteredScore {
			t.Fatal("original export changed")
		}
	})
	t.Run("ownership", func(t *testing.T) {
		for _, format := range []string{"musicxml", "mxl"} {
			h.request(t, "GET", base+"/nometer/"+format, other, "", nil).want(t, 404)
			h.request(t, "GET", base+"/nometer/"+format, nil, "", nil).want(t, 401)
		}
	})
	t.Run("bad_format", func(t *testing.T) {
		h.request(t, "GET", base+"/nometer/pdf", owner, "", nil).want(t, 400)
	})
}

func assertNoMeterAttachment(t *testing.T, r testResponse, mediaType, filename string) {
	t.Helper()
	if got := r.header.Get("Content-Type"); got != mediaType {
		t.Errorf("Content-Type = %q, want %q", got, mediaType)
	}
	disposition, params, err := mime.ParseMediaType(r.header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != filename {
		t.Errorf("unexpected Content-Disposition: %q", r.header.Get("Content-Disposition"))
	}
}

func assertNoMeterScore(t *testing.T, b []byte) {
	t.Helper()
	var score struct {
		XMLName  xml.Name `xml:"score-partwise"`
		Title    string   `xml:"movement-title"`
		Measures []struct {
			Times []struct {
				Beats    string `xml:"beats"`
				BeatType string `xml:"beat-type"`
				Visible  string `xml:"print-object,attr"`
				Staff    string `xml:"number,attr"`
			} `xml:"attributes>time"`
			Bars []struct {
				Style    string    `xml:"bar-style"`
				Location string    `xml:"location,attr"`
				Repeat   *struct{} `xml:"repeat"`
				Ending   *struct{} `xml:"ending"`
			} `xml:"barline"`
		} `xml:"part>measure"`
	}
	if err := xml.Unmarshal(b, &score); err != nil {
		t.Fatalf("invalid score XML: %v", err)
	}
	if score.Title != "Complete score" || len(score.Measures) != 5 {
		t.Fatalf("wrong score: %q, %d measures", score.Title, len(score.Measures))
	}
	for i, m := range score.Measures[:2] {
		if len(m.Times) != 1 || m.Times[0].Visible != "no" || m.Times[0].Beats != []string{"4", "3"}[i] || m.Times[0].BeatType != "4" {
			t.Errorf("time signature is visible or underlying meter changed: %+v", m.Times)
		}
		if len(m.Bars) != 1 || m.Bars[0].Style != "none" {
			t.Errorf("ordinary barline remains: %+v", m.Bars)
		}
	}
	if m := score.Measures[1]; len(m.Times) != 1 || m.Times[0].Staff != "1" {
		t.Error("staff-specific meter scope was lost")
	}
	if bars := score.Measures[2].Bars; len(bars) != 2 || bars[0].Repeat == nil || bars[1].Repeat == nil || bars[0].Style != "heavy-light" || bars[1].Style != "light-heavy" {
		t.Errorf("repeats changed: %+v", bars)
	}
	if bars := score.Measures[3].Bars; len(bars) != 1 || bars[0].Style != "light-light" {
		t.Errorf("double barline changed: %+v", bars)
	}
	if bars := score.Measures[4].Bars; len(bars) != 2 || bars[0].Location != "left" || bars[0].Style != "" || bars[1].Ending == nil || bars[1].Style != "" {
		// score.py:nometer — только barline location="right" без repeat/ending попадает под
		// правило; левый барлайн и правый с ending остаются нетронутыми (без bar-style).
		t.Errorf("left barline or ending barline was altered: %+v", bars)
	}
	for _, fragment := range []string{`<!DOCTYPE score-partwise`, `number="0" implicit="yes"`, `<key><fifths>1</fifths></key>`, `<note><pitch><step>C</step><octave>4</octave></pitch><duration>4</duration><voice>1</voice><type>quarter</type><lyric><text>A &amp; B</text></lyric></note>`, `<metronome><beat-unit>quarter</beat-unit><per-minute>90</per-minute></metronome>`} {
		if !strings.Contains(string(b), fragment) {
			t.Errorf("score content changed: missing %q", fragment)
		}
	}
}
