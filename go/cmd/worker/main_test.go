package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestDefaultWorkerIDIsHostnameAndPID(t *testing.T) {
	id := defaultWorkerID()
	if id == "" {
		t.Fatal("worker id must not be empty")
	}
	if id == "worker-1" {
		t.Fatal("worker id must not be the hardcoded \"worker-1\"")
	}
	pidSuffix := fmt.Sprintf("-%d", os.Getpid())
	if !strings.HasSuffix(id, pidSuffix) {
		t.Fatalf("worker id %q must end with %q", id, pidSuffix)
	}

	host, err := os.Hostname()
	if err != nil || host == "" {
		if want := fmt.Sprintf("worker-%d", os.Getpid()); id != want {
			t.Fatalf("worker id = %q, want %q without hostname", id, want)
		}
		return
	}
	if want := fmt.Sprintf("%s-%d", host, os.Getpid()); id != want {
		t.Fatalf("worker id = %q, want %q", id, want)
	}
}
