# AGENTS.md — Проект по распознованию нот Dieza OMR
Для поиска по коду и понимания структуры сначала вызывай codegraph_*. grep только если CodeGraph вернул пусто

## Документация (on-demand, не в постоянный context)
`README.md` - ссылка на Dieza OMR с общим описанием программы

| Файл | Содержание |
|---|---|
| `docs/ARCHITECTURE.md` | Единый источник правды: надо актуализировать |
| `docs/DATABASE.md` | Слой данных: juice, XML-мапперы по модулям, сервисный слой, правила SQL, миграции Atlas |
| `docs/trouble.md` | **Единственный реестр проблем и багов**: открытые и закрытые, причины, статус, проверка на проде. Любой новый баг/замечание — сюда сразу, отдельные «планы исправления» не заводить |
| `docs/quality-log.md` | Журнал качества; раздел «Базовая линия на проде» — что нельзя ломать |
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
go/cmd/probev36    # воркер-путь без БД: сравнение моделей v3/v6 на одних и тех же PNG (probev36 out.musicxml page1.png ...)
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

- Схема PostgreSQL ведётся через Atlas CLI; правила — `docs/DATABASE.md`, раздел 2.
- URL целевой и dev-базы — только в `.env` (`OMR_ATLAS_DATABASE_URL`, `OMR_ATLAS_DEV_URL`); несекретные настройки — в `config.yaml` (`OMR_ATLAS_DIALECT`, `OMR_ATLAS_SCHEMA`, `OMR_ATLAS_MIGRATIONS_DIR`, `OMR_ATLAS_DEV_DATABASE`).
- Применять схему только через `atlas migrate apply` (обёртка `make migrate`); SQL-файлы вручную не запускать, применённые миграции не править.
- Новый DDL: `atlas migrate diff <name>` либо новый файл + `atlas migrate hash`, затем `atlas migrate lint`.
- Atlas — единственный runner: на проде baseline и миграции до `006` применены через `atlas-migrate.sh` (самописный `migrate.sh` удалён).

## Тестирование

- Каждый пакет имеет `<name>_test.go`; покрытие минимум 90% для `go/internal/`.
- Моки через ручные stub'ы или gomock; table-driven tests для чистых функций.
- Интеграционные тесты: `*_integration_test.go` с билд-тегом `//go:build integration`.
- E2E-тесты (запуск полного приложения) — билд-тег `//go:build e2e`. Их запускает ТОЛЬКО главный планировщик один раз за фазу; исполнители/суб-агенты их не запускают. Команда: `go test -tags e2e ./...`.

## Зависимости и Git

- Точные версии в `go.mod`; `go mod tidy` перед коммитом.
- main — стабильная ветка; feat/<name> — фичи; Conventional commits.
- Pre-commit из `go/`: `go fmt ./... && go vet ./... && go test ./...` (из корня — `make test`; полный гейт — `make check`).

## Базовая линия и прод (не ломать сделанное)

- **Баги и проблемы — только в `docs/trouble.md`.** Любое замечание владельца, найденный дефект или «не сделано» записывать туда сразу (до правки), статус обновлять в том же коммите, что и код; закрытое переносить в «Закрыто». Отдельные файлы-планы под конкретный баг не создавать, в `docs/quality-log.md` — только замеры и выкладки.
- **«Сосна» (движок `go`) на `omr.dieza.net` распознаётся идеально** — подтверждено владельцем 2026-11-29 (повторно; больше не переспрашивать) (`docs/quality-log.md`). Любое изменение движка, просмотрщика (`app/static/score.js`) или слоя БД не должно ухудшить «Сосну». Результаты не на проде не считаются результатами: проверять на проде.
- Перед правкой просмотрщика: `go test ./test/viewer_check` (Chrome headless; `VIEWER_XML=путь.musicxml go run ./test/viewer_check` — на выводе движка с прода). Не упрощать правила `breakWordsOverRests`, `dashChains`, единый размер шапки (`pageHead`) без замера на фикстурах «Сосна» и «Ныне отпущаеши».
- **БД:** SQL только в `go/internal/db/queries/mappers/*.xml` (juice), HTTP-слой — через `go/internal/service`; правила — `docs/DATABASE.md`, раздел 10. После любых правок слоя данных — `go test ./internal/db/`.
- **Прод-сервер** (ssh-алиас `sniper`, PostgreSQL 19 на `:5433`, база `dieza_omr`): выкладка ручная, `deploy/deploy.sh` не используется. Бинарники — `/opt/dieza-omr/bin/{api,worker}` (собирать на сервере: `GOTOOLCHAIN=auto CGO_ENABLED=1 go build -trimpath ./cmd/api ./cmd/worker` из `git archive HEAD go`), перед заменой копировать в `*.pre-<метка>`; статика — `/home/ubuntu/dieza-omr/app/static` (при смене `score.js` увеличивать `?v=` в `index.html`). Сервисы `dieza-omr-api`, `dieza-omr-worker` (systemd, пользователь `ubuntu`). Перед записью в боевую БД — `pg_dump` (бинарник `/usr/lib/postgresql/19/bin/pg_dump`, по умолчанию стоит 17) в `/var/backups/dieza-omr/`. Откат: вернуть `api.pre-gobatis`/`worker.pre-gobatis`.
- **Миграции на проде** (проверено 2026-11-29, схема на версии 006): `OMR_ATLAS_DATABASE_URL` в `/opt/dieza-omr/.env` нет — берётся из `OMR_DATABASE_URL`. Файлы миграций копировать в `/opt/dieza-omr/db/migrations/` (вместе с `atlas.sum`), затем: `sudo sh -c 'set -a; . /opt/dieza-omr/.env; export PATH=/opt/dieza-omr/bin:$PATH; export OMR_ATLAS_DATABASE_URL=$OMR_DATABASE_URL; /opt/dieza-omr/db/atlas-migrate.sh status|apply'`.
- **Бэкап на проде:** `pg_dump -f` в `/var/backups/dieza-omr/` падает с Permission denied (пишет пользователь postgres). Рабочий вариант: `sudo -u postgres /usr/lib/postgresql/19/bin/pg_dump -p 5433 -Fc dieza_omr | sudo tee /var/backups/dieza-omr/dieza_omr-pre-<метка>.dump >/dev/null`, проверка — `pg_restore -l`.
- **Открытый доступ (временно):** `OMR_OPEN_ACCESS=1` в `/opt/dieza-omr/.env` делает `Entitled` истинным для любого аккаунта (права в БД не меняются). Включён на проде 2026-11-29 по просьбе владельца «пока доводим до ума». **Закрыть:** убрать строку из `.env` (есть `.env.pre-openaccess`) и `systemctl restart dieza-omr-api`.
- **Перед перезапуском воркера** проверить, что нет активных запусков (`run.status` в `queued`/`running`).
- **Локальный `make check`:** нужен ONNX Runtime (`brew install onnxruntime`, `ORT_SHARED_LIBRARY_PATH=/opt/homebrew/lib/libonnxruntime.dylib`), см. `docs/TESTING.md`. Фикстура `three-pages.pdf` пустая (для смоука — `smoke-score.pdf`).
- Подписывать cookie сессии боевым секретом и действовать от имени реальных аккаунтов нельзя; проверки на проде — в браузере владельца или по логам и БД (чтение).

