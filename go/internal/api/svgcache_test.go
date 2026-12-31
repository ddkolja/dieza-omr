package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSVGCacheReadWrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "score.musicxml")
	cache := src + ".svg"
	if err := os.WriteFile(src, []byte("<score-partwise/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	if err := writeSVGCacheAtomic(cache, []byte("<svg>ok</svg>")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := readSVGCache(cache, info.ModTime())
	if !ok || string(got) != "<svg>ok</svg>" {
		t.Fatalf("cache hit = %q, %v", got, ok)
	}
	// На час вперёд: у части дисков время файла округляется, и «сейчас» совпало бы со временем кэша.
	newer := time.Now().Add(time.Hour)
	if err := os.Chtimes(src, newer, newer); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(src)
	if _, ok := readSVGCache(cache, info.ModTime()); ok {
		t.Fatal("stale cache must be rejected when source is newer")
	}
}

func TestRenderMusicXMLUsesCacheBeforeVerovio(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "score.musicxml")
	if err := os.WriteFile(src, []byte("<score-partwise/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSVGCacheAtomic(src+".svg", []byte("<svg>cached</svg>")); err != nil {
		t.Fatal(err)
	}
	got, err := renderMusicXMLToSVG(src, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got != "<svg>cached</svg>" {
		t.Fatalf("got %q, want cached svg", got)
	}
}

func TestWriteSVGCacheAtomicLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "score.musicxml.svg")
	if err := writeSVGCacheAtomic(cache, []byte("<svg>ok</svg>")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(cache) {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("dir entries = %v, want only %s", names, filepath.Base(cache))
	}
	info, err := os.Stat(cache)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("cache perm = %o, want 644", perm)
	}
}

func TestReadSVGCacheRejectsEmptyAndMissing(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)

	if _, ok := readSVGCache(filepath.Join(dir, "absent.musicxml.svg"), old); ok {
		t.Fatal("missing cache must not hit")
	}

	empty := filepath.Join(dir, "empty.musicxml.svg")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSVGCache(empty, old); ok {
		t.Fatal("empty cache must not hit")
	}
}
