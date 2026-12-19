// Package engines — реестр движков распознавания, которые пользователь выбирает перед запуском.
//
// Встроенные движки (go, seq) работают внутри worker. Внешние (py-old, scanscore, audiveris, musvit, legato2) запускаются
// отдельным процессом по команде из окружения OMR_ENGINE_<ID>_CMD; без команды движок считается недоступным
// и в списке показывается отключённым.
package engines

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Info — описание движка для интерфейса.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Available   bool   `json:"available"`
	External    bool   `json:"external"`
}

type def struct {
	id, name, desc string
	external       bool
}

var registry = []def{
	{"go", "Dieza Go (основной)", "Собственный движок на Go: U-Net + сборка нот.", false},
	{"py-old", "Dieza Python (старый)", "Прежний рабочий движок на Python. Для сравнения.", true},
	{"scanscore", "ScanScore (Audiveris)", "ScanScore на Java, форк Audiveris. Для сравнения.", true},
	{"audiveris", "Audiveris", "Audiveris на Java (распознавание нот, эталон для сравнения).", true},
	{"musvit", "MuSViT", "MuSViT на Python (PRAIG). Для сравнения.", true},
	{"legato2", "Legato 2 (NeurIPS 2026)", "Legato 2: страница целиком, ABC → MusicXML, Python на CPU. Медленный, подтекст не читает.", true},
}

// Default — движок по умолчанию.
const Default = "go"

// Normalize приводит пустой идентификатор к Default.
func Normalize(id string) string {
	if id == "" {
		return Default
	}
	return id
}

// Valid — известен ли такой движок.
func Valid(id string) bool {
	id = Normalize(id)
	for _, d := range registry {
		if d.id == id {
			return true
		}
	}
	return false
}

// IsExternal — запускается ли движок отдельным процессом.
func IsExternal(id string) bool {
	for _, d := range registry {
		if d.id == id {
			return d.external
		}
	}
	return false
}

// EnvName — имя переменной окружения с командой внешнего движка.
func EnvName(id string) string {
	return "OMR_ENGINE_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_")) + "_CMD"
}

// Command — шаблон команды внешнего движка ("" если не настроен).
func Command(id string) string {
	return strings.TrimSpace(os.Getenv(EnvName(id)))
}

// Available — можно ли сейчас запустить движок.
func Available(id string) bool {
	id = Normalize(id)
	switch id {
	case "go":
		return true
	}
	return IsExternal(id) && Command(id) != ""
}

// List — все движки с признаком доступности.
func List() []Info {
	out := make([]Info, 0, len(registry))
	for _, d := range registry {
		out = append(out, Info{ID: d.id, Name: d.name, Description: d.desc, Available: Available(d.id), External: d.external})
	}
	return out
}

// BuildArgs разбирает шаблон команды без оболочки: слова делятся по пробелам,
// двойные и одинарные кавычки группируют слово (пути с пробелами), затем в
// каждом слове подставляются {input} и {output}.
func BuildArgs(template, input, output string) ([]string, error) {
	words, err := splitWords(template)
	if err != nil {
		return nil, err
	}
	if len(words) == 0 {
		return nil, fmt.Errorf("пустая команда")
	}
	r := strings.NewReplacer("{input}", input, "{output}", output)
	args := make([]string, len(words))
	for i, w := range words {
		args[i] = r.Replace(w)
	}
	return args, nil
}

// splitWords делит строку на слова с учётом кавычек. Внутри кавычек пробелы
// сохраняются, сами кавычки в слово не попадают.
func splitWords(s string) ([]string, error) {
	var (
		words []string
		cur   strings.Builder
		quote rune
		open  bool
	)
	flush := func() {
		if open {
			words = append(words, cur.String())
			cur.Reset()
			open = false
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			open = true
		case r == '"' || r == '\'':
			quote = r
			open = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			open = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("незакрытая кавычка в команде")
	}
	flush()
	return words, nil
}

// Timeout — предельное время внешнего движка (OMR_ENGINE_TIMEOUT, например "45m"; по умолчанию 30 минут).
func Timeout() time.Duration {
	if v := os.Getenv("OMR_ENGINE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 30 * time.Minute
}

// Run запускает внешний движок: он читает input и обязан записать MusicXML в output.
func Run(ctx context.Context, id, input, output string) error {
	tmpl := Command(id)
	if tmpl == "" {
		return fmt.Errorf("движок %q не настроен (%s)", id, EnvName(id))
	}
	args, err := BuildArgs(tmpl, input, output)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		tail := stderr.String()
		if len(tail) > 600 {
			tail = tail[len(tail)-600:]
		}
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("движок %s не уложился в %s", id, Timeout())
		}
		return fmt.Errorf("движок %s завершился с ошибкой: %v: %s", id, err, strings.TrimSpace(tail))
	}
	st, err := os.Stat(output)
	if err != nil || st.Size() == 0 {
		return fmt.Errorf("движок %s не записал MusicXML в %s", id, output)
	}
	return nil
}
