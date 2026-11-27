package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunTrainPreflight(t *testing.T) {
	dir := t.TempDir()
	for name, pixels := range map[string][]byte{"tile.png": {255, 0}, "tile_label.png": {0, 23}} {
		var b bytes.Buffer
		if err := png.Encode(&b, &image.Gray{Pix: pixels, Stride: 2, Rect: image.Rect(0, 0, 2, 1)}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name               string
		args               []string
		code               int
		output, diagnostic string
	}{
		{"check", []string{"-check-data", "-data", dir}, 0, "pairs=1 pixels=2 classes_present=2/24", ""},
		{"refuse training", []string{"-data", dir}, 1, "", "optimizer/backpropagation and ONNX export are not implemented"},
		{"no pairs", []string{"-check-data", "-data", t.TempDir()}, 1, "", "no PNG image/mask pairs"},
		{"invalid args", []string{"-out", "unused.onnx"}, 2, "", "flag provided but not defined"},
		{"explicit synth destination required", []string{"-synth-musicxml", "score.musicxml"}, 2, "", "requires an explicit -data directory"},
		{"mutually exclusive modes", []string{"-check-data", "-synth-musicxml", "score.musicxml", "-data", dir}, 2, "", "mutually exclusive"},
		{"bad synth page", []string{"-synth-musicxml", "score.musicxml", "-data", dir, "-page", "0"}, 1, "", "page must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			if code := run(tc.args, &out, &errs); code != tc.code {
				t.Fatalf("code=%d want %d; stdout=%q stderr=%q", code, tc.code, &out, &errs)
			}
			if !strings.Contains(out.String(), tc.output) || (tc.output == "" && out.Len() != 0) {
				t.Fatalf("stdout=%q, want %q", &out, tc.output)
			}
			if !strings.Contains(errs.String(), tc.diagnostic) || (tc.diagnostic == "" && errs.Len() != 0) {
				t.Fatalf("stderr=%q, want %q", &errs, tc.diagnostic)
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unexpected changes to dataset: %v (%v)", entries, err)
	}
}
