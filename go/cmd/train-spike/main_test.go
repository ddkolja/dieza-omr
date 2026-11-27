package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExactV3OneStep(t *testing.T) {
	ort := os.Getenv("ORT_SHARED_LIBRARY_PATH")
	if ort == "" {
		t.Skip("set ORT_SHARED_LIBRARY_PATH for the exact v3 integration test")
	}
	root := filepath.Join("..", "..", "..")
	r, err := run(filepath.Join(root, "models/dieza-unet-v3.onnx"), filepath.Join(root, ".local-data/synth-go-seed42"), ort, filepath.Join(t.TempDir(), "candidate.onnx"))
	if err != nil {
		t.Fatal(err)
	}
	if !(r.after < r.before) || r.changed == 0 || !(r.ortDelta > 0) {
		t.Fatalf("missing evidence of a useful update: %+v", r)
	}
}
