package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestFormatWorkerIDDistinct(t *testing.T) {
	a := formatWorkerID("node-1", 100)
	b := formatWorkerID("node-2", 100)
	c := formatWorkerID("node-1", 101)
	if a == b {
		t.Fatalf("different hosts produced identical workerID %q", a)
	}
	if a == c {
		t.Fatalf("different PIDs produced identical workerID %q", a)
	}
	if a != "node-1-100" {
		t.Fatalf("formatWorkerID = %q, want node-1-100", a)
	}
	if got := formatWorkerID("  ", 42); got != "unknown-42" {
		t.Fatalf("empty host fallback = %q, want unknown-42", got)
	}
}

func TestBuildWorkerID(t *testing.T) {
	id := buildWorkerID()
	if id == "" || id == "worker-1" {
		t.Fatalf("buildWorkerID must not be empty or hardcoded worker-1, got %q", id)
	}
	suffix := "-" + strconv.Itoa(os.Getpid())
	if !strings.HasSuffix(id, suffix) {
		t.Fatalf("buildWorkerID = %q, want suffix %q", id, suffix)
	}
}
