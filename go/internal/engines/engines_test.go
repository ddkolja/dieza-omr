package engines

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistry(t *testing.T) {
	for _, id := range []string{"go", "py-old", "scanscore", "audiveris", "musvit", ""} {
		if !Valid(id) {
			t.Errorf("%q must be valid", id)
		}
	}
	if Valid("nope") {
		t.Error("unknown engine must be invalid")
	}
	if Normalize("") != "go" || !Available("go") {
		t.Error("go is the always-available default")
	}
}

func TestExternalAvailability(t *testing.T) {
	t.Setenv("OMR_ENGINE_PY_OLD_CMD", "")
	if Available("py-old") {
		t.Error("external engine without command must be unavailable")
	}
	t.Setenv("OMR_ENGINE_PY_OLD_CMD", "/bin/true {input} {output}")
	if !Available("py-old") || EnvName("py-old") != "OMR_ENGINE_PY_OLD_CMD" {
		t.Error("configured external engine must be available")
	}
}

func TestBuildArgsKeepsSpaces(t *testing.T) {
	args, err := BuildArgs("run.sh --in {input} --out {output}", "/a b/c.pdf", "/o/score.musicxml")
	if err != nil || len(args) != 5 || args[2] != "/a b/c.pdf" || args[4] != "/o/score.musicxml" {
		t.Fatalf("%v %v", args, err)
	}
}

func TestRunWritesOutput(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "eng.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '<score-partwise/>' > \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMR_ENGINE_MUSVIT_CMD", script+" {input} {output}")
	out := filepath.Join(dir, "out.musicxml")
	if err := Run(context.Background(), "musvit", filepath.Join(dir, "in.pdf"), out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "<score-partwise/>" {
		t.Fatalf("got %q", b)
	}
	t.Setenv("OMR_ENGINE_MUSVIT_CMD", "/bin/true")
	os.Remove(out)
	if err := Run(context.Background(), "musvit", "in", out); err == nil {
		t.Fatal("engine that writes nothing must fail")
	}
}
