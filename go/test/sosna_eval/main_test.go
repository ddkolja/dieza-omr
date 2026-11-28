package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	fixture   = "testdata/sosna-engine.musicxml"
	reference = "../../../reference/sosna-reference.musicxml"
)

func failedNames(fs []finding) []string {
	var out []string
	for _, f := range fs {
		if !f.OK {
			out = append(out, f.Name)
		}
	}
	return out
}

// Записанный вывод движка на «Сосне» (стр. 1–2, модель v6, тот же конвейер, что у worker, без
// ручной правки) проходит все проверки.
func TestRecordedEngineOutputPasses(t *testing.T) {
	fs, err := check(fixture, reference)
	if err != nil {
		t.Fatal(err)
	}
	if bad := failedNames(fs); len(bad) > 0 {
		t.Fatalf("не прошли: %v\n%+v", bad, fs)
	}
}

// Каждая проверка действительно ловит свой дефект: портим записанный вывод и ждём, что
// упадёт именно нужная проверка.
func TestChecksCatchRegressions(t *testing.T) {
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	tests := []struct {
		name    string
		mutate  func(string) string
		wantBad string
	}{
		{
			name:    "заглавная посреди предложения (старый баг регистра)",
			mutate:  func(s string) string { return strings.Replace(s, "<text>снит</text>", "<text>Снит</text>", 1) },
			wantBad: "текст: заглавные только в начале и после . ! ?",
		},
		{
			name: "потерянное начало лиги баса",
			mutate: func(s string) string {
				i := strings.Index(s, `<part id="P4"`) // начало лиги именно в партии баса
				return s[:i] + strings.Replace(s[i:], `<slur type="start" number="1" placement="below"/>`, ``, 1)
			},
			wantBad: "бас: лига с такта 13 на такт 14",
		},
		{
			name: "ложная динамика sf",
			mutate: func(s string) string {
				return strings.Replace(s, "</attributes>", "</attributes><direction><direction-type><dynamics><sf/></dynamics></direction-type></direction>", 1)
			},
			wantBad: "нет ложной динамики и вилок",
		},
		{
			name:    "затакт нумерован как обычный такт",
			mutate:  func(s string) string { return strings.Replace(s, `number="1" implicit="yes"`, `number="2"`, 1) },
			wantBad: "затакт: number=1 implicit=yes",
		},
		{
			name: "нет нумерации по системам",
			mutate: func(s string) string {
				return strings.Replace(s, "<measure-numbering>system", "<measure-numbering>none", 1)
			},
			wantBad: "нумерация тактов: measure-numbering=system",
		},
		{
			name:    "«ё» потеряна («тёт» → «тет»)",
			mutate:  func(s string) string { return strings.ReplaceAll(s, "<text>тёт.</text>", "<text>тет.</text>") },
			wantBad: "текст: «ё» сохранена (\u00abутёсе\u00bb, \u00abрастёт\u00bb, \u00abвсё\u00bb)",
		},
		{
			name: "нет метронома (знак темпа потерян)",
			mutate: func(s string) string {
				return strings.Replace(s, "<per-minute>63</per-minute>", "<per-minute>71</per-minute>", 1)
			},
			wantBad: "темп: метроном четверть = 63",
		},
		{
			name:    "темп из словаря вместо напечатанного",
			mutate:  func(s string) string { return strings.Replace(s, `<sound tempo="63"/>`, `<sound tempo="71"/>`, 1) },
			wantBad: "темп: sound tempo=63 (не словарное значение)",
		},
		{
			name: "авторы слишком крупные (прежние 17 пт)",
			mutate: func(s string) string {
				return strings.Replace(s, `justify="right" valign="top" font-size="10"`, `justify="right" valign="top" font-size="17"`, 1)
			},
			wantBad: "шапка: композитор и автор слов 9–11 пт",
		},
		{
			name: "сменили ритм сопрано (одиночная четверть растянута)",
			mutate: func(s string) string {
				return strings.Replace(s, "<duration>48</duration>", "<duration>96</duration>", 1)
			},
			wantBad: "P1: такты совпадают с эталоном",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.mutate(src)
			if out == src {
				t.Fatal("мутация не изменила файл — тест не проверяет ничего")
			}
			path := filepath.Join(t.TempDir(), "broken.musicxml")
			if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
				t.Fatal(err)
			}
			fs, err := check(path, reference)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, n := range failedNames(fs) {
				if n == tt.wantBad {
					found = true
				}
			}
			if !found {
				t.Fatalf("проверка %q не упала; упали: %v", tt.wantBad, failedNames(fs))
			}
		})
	}
}

// Нота выше A5 в сопрано (призрачная нота метронома E6) ловится проверкой диапазона.
func TestGhostMetronomeNoteCaught(t *testing.T) {
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	// первая нота сопрано превращается в E6
	i := strings.Index(src, "<pitch>")
	j := strings.Index(src[i:], "</pitch>") + i
	out := src[:i] + "<pitch><step>E</step><octave>6</octave>" + src[j:]
	path := filepath.Join(t.TempDir(), "ghost.musicxml")
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, err := check(path, reference)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range failedNames(fs) {
		if strings.HasPrefix(n, "сопрано: нет нот выше A5") {
			return
		}
	}
	t.Fatalf("E6 в сопрано не поймана; упали: %v", failedNames(fs))
}
