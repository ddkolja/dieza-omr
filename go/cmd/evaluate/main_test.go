package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"dieza-omr/internal/testutil"
)

func TestEvaluateCLI(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "evaluate"+testutil.ExeSuffix())
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const ref = `<?xml version="1.0"?><score-partwise version="4.0"><part-list><score-part id="P1"><part-name>Piano</part-name></score-part></part-list><part id="P1"><measure number="1"><attributes><divisions>1</divisions></attributes><note><pitch><step>C</step><octave>4</octave></pitch><duration>1</duration></note></measure><measure number="2"><note><pitch><step>D</step><octave>4</octave></pitch><duration>1</duration></note></measure></part></score-partwise>`
	actual := write("actual.musicxml", strings.Replace(ref, "<step>D", "<step>E", 1))
	reference := write("reference.musicxml", ref)
	// A diagnostic can contain 0/0 as part of the input path, not a score.
	broken := write(filepath.Join("0", "0", "invalid.musicxml"), "<broken")
	write("testsets/choir/scores/01.pdf", "fixture")
	write("testsets/choir/ground_truth/01.musicxml", ref)
	write("testsets/piano/scores/02.pdf", "fixture without reference")
	write("testsets/piano/ground_truth/03.musicxml", ref)
	if err := os.MkdirAll(filepath.Join(dir, "testsets", "guitar", "scores"), 0700); err != nil {
		t.Fatal(err)
	}
	metricLine := regexp.MustCompile(`(?m)^(?:Ноты|Такты): [0-9]+/[0-9]+$`)
	for _, tc := range []struct {
		name     string
		args     []string
		fail     bool
		contains []string
	}{
		{"pair", []string{actual, reference}, false, nil},
		{"broken", []string{broken, reference}, true, []string{"parse actual"}},
		{"set with pair", []string{"-set", "choir"}, true, []string{"actual", "verified reference"}},
		{"set without pairs", []string{"-set", "piano"}, true, []string{"no score/reference pairs"}},
		{"empty scores", []string{"-set", "guitar"}, true, []string{"no score/reference pairs"}},
		{"missing scores", []string{"-set", "scan"}, true, []string{"no score/reference pairs"}},
		{"all", []string{"-all"}, true, []string{"choir", "scan"}},
		{"mixed modes", []string{"-set", "choir", actual, reference}, true, []string{"Использование"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binary, tc.args...)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected exit: %v\n%s", err, out)
			}
			text := string(out)
			for _, s := range tc.contains {
				if !strings.Contains(text, s) {
					t.Errorf("missing %q in %q", s, text)
				}
			}
			metrics := strings.Join(metricLine.FindAllString(text, -1), "\n")
			wantMetrics := ""
			if !tc.fail {
				wantMetrics = "Ноты: 1/2\nТакты: 1/2"
			}
			if metrics != wantMetrics {
				t.Errorf("metrics = %q, want %q; output: %q", metrics, wantMetrics, text)
			}
		})
	}
}
