package main

import (
	"os"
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

// Регрессия: источник отдаёт композитору font-size 14, автору слов 10 (так на проде у «Сосны»), а в шапке
// они должны выйти одного размера.
func TestAuthorsSameSizeWhenSourceDiffers(t *testing.T) {
	skipWithoutChrome(t)
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	xml := strings.Replace(string(raw), `font-size="10">Музыка`, `font-size="14">Музыка`, 1)
	if xml == string(raw) {
		t.Fatal("в фикстуре нет строки композитора с font-size=10")
	}
	path := filepath.Join(t.TempDir(), "unequal-authors.musicxml")
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := run(staticDir, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sameAuthorSize(res.Heads) {
		t.Fatalf("авторы разного размера: %+v", res.Heads)
	}
}

// Регрессия: слово тянется через целые такты, где у партии есть ноты, но нет слога («Ныне отпущаеши»,
// партия 3: «го» в такте 18 и «свет» в такте 22). В оригинале там пусто, Verovio рисует цепочку тире.
func TestNoDashChainsOverMeasuresWithoutText(t *testing.T) {
	skipWithoutChrome(t)
	res, err := run(staticDir, filepath.Join("testdata", "nyne-engine.musicxml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Lone != 0 {
		t.Fatalf("цепочки тире без текста: %d дефисов без слога по обе стороны", res.Lone)
	}
}
