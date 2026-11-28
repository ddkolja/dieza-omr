package main

import (
	"path/filepath"
	"strings"
	"testing"
)

var (
	staticDir = filepath.Join("..", "..", "..", "app", "static")
	fixture   = filepath.Join("..", "sosna_eval", "testdata", "sosna-engine.musicxml")
)

func skipWithoutChrome(t *testing.T) {
	t.Helper()
	if chromePath() == "" {
		t.Skip("Chrome не найден (задайте CHROME)")
	}
}

// Просмотрщик на записанном выводе «Сосны» проходит все проверки.
func TestViewerPasses(t *testing.T) {
	skipWithoutChrome(t)
	res, err := run(staticDir, fixture, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bad := failed(check(res)); len(bad) > 0 {
		t.Fatalf("не прошли: %v (результат %+v)", bad, res)
	}
}

// Проверка действительно ловит дефект: отключаем исправление висящих тире в score.js — должна упасть
// именно проверка про линии тире.
func TestCheckCatchesDanglingDashes(t *testing.T) {
	skipWithoutChrome(t)
	off := func(s string) string {
		if !strings.Contains(s, "v === 'begin'") {
			t.Fatal("в score.js нет ожидаемого кода displayDoc: тест надо обновить")
		}
		return strings.Replace(s, "v === 'begin'", "v === '__off__'", 1)
	}
	res, err := run(staticDir, fixture, off)
	if err != nil {
		t.Fatal(err)
	}
	bad := failed(check(res))
	if len(bad) != 1 || bad[0] != "нет линий тире через пустые такты" {
		t.Fatalf("ожидалось падение ровно проверки про тире, упали: %v (результат %+v)", bad, res)
	}
}
