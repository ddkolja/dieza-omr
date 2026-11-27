package worker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInputWithExtension(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "6b760ce4951d")
	if err := os.WriteFile(src, []byte("%PDF-1.7\n..."), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := inputWithExtension(src, dir)
	if err != nil || filepath.Ext(got) != ".pdf" {
		t.Fatalf("%q %v", got, err)
	}
	if b, _ := os.ReadFile(got); string(b[:4]) != "%PDF" {
		t.Fatal("link must point to the source")
	}
	bad := filepath.Join(dir, "x")
	os.WriteFile(bad, []byte("hello"), 0o644)
	if _, err := inputWithExtension(bad, dir); err == nil {
		t.Fatal("unknown format must fail")
	}
}
