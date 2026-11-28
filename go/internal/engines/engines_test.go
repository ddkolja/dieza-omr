package engines

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	t.Setenv("OMR_ENGINE_PY_OLD_CMD", "engine --in {input} --out {output}")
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

const engineHelperEnv = "OMR_TEST_ENGINE_HELPER"

// TestEngineHelperProcess — не тест, а исполняемый помощник: он же играет роль
// внешнего движка в TestRunWritesOutput, поэтому фикстура не требует POSIX-shell.
func TestEngineHelperProcess(t *testing.T) {
	mode := os.Getenv(engineHelperEnv)
	if mode == "" {
		t.Skip("helper process for TestRunWritesOutput")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) < 2 {
		t.Fatalf("helper wants <input> <output>, got %q", args)
	}
	if mode == "write" {
		if err := os.WriteFile(args[1], []byte("<score-partwise/>"), 0o644); err != nil {
			t.Fatalf("write output: %v", err)
		}
	}
}

func TestRunWritesOutput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(exe, " 	") {
		t.Skipf("helper binary path contains spaces: %q", exe)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out.musicxml")
	t.Setenv(engineHelperEnv, "write")
	t.Setenv("OMR_ENGINE_MUSVIT_CMD", exe+" -test.run=TestEngineHelperProcess -- {input} {output}")
	if err := Run(context.Background(), "musvit", filepath.Join(dir, "in.pdf"), out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "<score-partwise/>" {
		t.Fatalf("got %q", b)
	}
	_ = os.Remove(out)
	// Тот же helper, но в режиме «движок ничего не записал».
	t.Setenv(engineHelperEnv, "nowrite")
	if err := Run(context.Background(), "musvit", filepath.Join(dir, "in.pdf"), out); err == nil {
		t.Fatal("engine that writes nothing must fail")
	}
}
