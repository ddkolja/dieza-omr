# AGENTS.md — Проект по распознованию нот Dieza OMR
Для поиска по коду и понимания структуры сначала вызывай codegraph_*. grep только если CodeGraph вернул пусто

## Документация (on-demand, не в постоянный context)
`README.md` - ссылка на Dieza OMR с общим описанием программы

| Файл | Содержание |
|---|---|
| `docs/ARCHITECTURE.md` | Единый источник правды: надо актуализировать |
| `docs/MIGRATIONS-PLAN.md` | Переход миграций БД на Atlas: параметры, фазы, риски |
| `docs/GOBATIS-MIGRATION.md` | План миграции слоя БД на gobatis: волны, детальные задания, решения D1–D7 |
| `.env.example` / `config.yaml` | Шаблон окружения / несекретные параметры |

## Размещение md-файлов (конвенция)

- **Проектные доки** ( относится: ARCHITECTURE, TESTING, UI, qa, format) — в `docs/`, коммитятся.
- **Личные/рабочие md** (планы фаз, заметки, черновики, fix-plan и т.п.) — в `.hermes/plans/` (не коммитятся; каталог скилла plan).

## Структура: где лежит Go-код

Go-модуль (`go.mod`, `go.sum`) находится в `go/` — это корень всех go-команд.
Из корня репозитория работают только обёртки `make build` / `make test` (они делают `cd go`).
`tests/` в корне — shell-скрипты `deploy.sh` / `migrate.sh`, а не Go-тесты (`migrate.sh` проверяет Atlas на одноразовом PostgreSQL).

## Ключевые пакеты (пути от корня репозитория)

```
go/cmd/api         # HTTP API сервер
go/cmd/worker      # обработка очереди распознавания
go/cmd/evaluate    # сравнение MusicXML (метрики качества)
go/cmd/train       # проверка данных обучения (не обучение)
go/cmd/omr-*       # диагностика и эксперименты (bars, check, col, cover, debug, prof)
go/cmd/dieza-*     # импорт/дамп данных Dieza
go/internal/api    # HTTP handlers, роутинг, аутентификация
go/internal/db     # PostgreSQL: подключение и запросы
go/internal/config # конфигурация из переменных окружения
go/internal/engines # внешние OMR-движки (OMR_ENGINE_*_CMD)
go/internal/omr    # OMR-примитивы
go/internal/ml     # данные, аугментация, синтез для обучения
go/internal/dieza  # SSO dieza.net
go/internal/worker # логика воркера
go/internal/filestore # раскладка источников и домиграция имён
go/internal/probe  # диагностические пробы
go/internal/evaluate
go/internal/testutil # кроссплатформенные помощники тестов
go/internal/dbtest  # одноразовая схема в dieza_omr_test для интеграционных тестов
```

## Язык и стиль

- Документация — на русском; код, имена переменных, функций, типов — на английском.

## Go-требования

- Go 1.27.4+; `gofmt` / `goimports` перед коммитом; `go vet ./...` — ноль предупреждений.
- Standard project layout: `go/cmd/` — исполняемые команды, `go/internal/` — библиотечный код; один пакет — одна ответственность; нет циклических зависимостей.

## Concurrency & Safety (ОБЯЗАТЕЛЬНО)

- Shared state: `sync.Mutex` / `sync.RWMutex` или каналы.
- Каждая долгоживущая горутина принимает `context.Context`, соблюдает `ctx.Done()`.
- Graceful shutdown: SIGINT/SIGTERM → cancel context → drain channels → close resources → flush logs.
- Goroutine leaks: каждый `go` statement имеет ясный путь выхода.
- Channel discipline: отправитель закрывает канал; буферизация обоснована; только `select`.

## Обработка ошибок

- Никаких `panic()` в production-коде.
- Каждая ошибка: `fmt.Errorf("context: %w", err)`.
- Сетевые вызовы: `context.WithTimeout`; exponential backoff при реконнектах.
- Логирование: `log/slog` (structured logging); `_ = err` — только с комментарием.

## Миграции БД (Atlas)

- Схема PostgreSQL ведётся через Atlas CLI; переход с самописного `deploy/migrate.sh` описан в `docs/MIGRATIONS-PLAN.md`.
- URL целевой и dev-базы — только в `.env` (`OMR_ATLAS_DATABASE_URL`, `OMR_ATLAS_DEV_URL`); несекретные настройки — в `config.yaml` (`OMR_ATLAS_DIALECT`, `OMR_ATLAS_SCHEMA`, `OMR_ATLAS_MIGRATIONS_DIR`, `OMR_ATLAS_DEV_DATABASE`).
- Применять схему только через `atlas migrate apply` (обёртка `make migrate`); SQL-файлы вручную не запускать, применённые миграции не править.
- Новый DDL: `atlas migrate diff <name>` либо новый файл + `atlas migrate hash`, затем `atlas migrate lint`.
- До завершения фазы 3 плана действует текущий runner, и `004`/`005` через него не применяются (P0-8 в `docs/tarable.md`).

## Тестирование

- Каждый пакет имеет `<name>_test.go`; покрытие минимум 90% для `go/internal/`.
- Моки через ручные stub'ы или gomock; table-driven tests для чистых функций.
- Интеграционные тесты: `*_integration_test.go` с билд-тегом `//go:build integration`.
- E2E-тесты (запуск полного приложения) — билд-тег `//go:build e2e`. Их запускает ТОЛЬКО главный планировщик один раз за фазу; исполнители/суб-агенты их не запускают. Команда: `go test -tags e2e ./...`.

## Зависимости и Git

- Точные версии в `go.mod`; `go mod tidy` перед коммитом.
- main — стабильная ветка; feat/<name> — фичи; Conventional commits.
- Pre-commit из `go/`: `go fmt ./... && go vet ./... && go test ./...` (из корня — `make test`; полный гейт — `make check`).
