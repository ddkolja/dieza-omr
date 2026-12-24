# AGENTS.md — Проект по распознаванию нот Dieza OMR

Единственный свод правил проекта. Перед работой прочитать: этот файл, `docs/trouble.md` (реестр проблем) и `docs/CICD.md`.
Для поиска по коду и понимания структуры сначала вызывай codegraph_*. grep только если CodeGraph вернул пусто

## Документация (on-demand, не в постоянный context)
`README.md` - ссылка на Dieza OMR с общим описанием программы

| Файл | Содержание |
|---|---|
| `docs/ARCHITECTURE.md` | Единый источник правды: надо актуализировать |
| `docs/DATABASE.md` | Слой данных: juice, XML-мапперы по модулям, сервисный слой, правила SQL, миграции Atlas |
| `docs/trouble.md` | **Единственный реестр проблем и багов** (сводка, открытые, закрытые, статусы, проверка на проде), включая архитектурные пункты бывшего `tarable.md` (раздел «Архитектура и безопасность»). Любой новый баг — сюда сразу |
| `docs/CICD.md` | CI/CD: GitHub Actions → прод, безопасность доступа, откат, миграции, секреты, ручные операции |
| `docs/AUTH_AND_DEPLOY.md` | Единая схема авторизации (`auth.dieza.net` / `goauth`, OMR, WordPress `dn-oidc.php`, `games.dieza.net`) и деплоя всех сервисов |
| `docs/trouble-archive.md` | Архив исправленных и подтверждённых на проде проблем (из `trouble.md`); новые проблемы сюда не пишутся |
| `docs/worklog.md` | **Журнал хода работ**: что сделано, коммиты, выкладки, запуски. Проблемы туда не писать |
| `docs/quality-log.md` | Журнал качества; раздел «Базовая линия на проде» — что нельзя ломать |
| `.env.example` / `config.yaml` | Шаблон окружения / несекретные параметры |

## Правила работы

- Продуктовый OMR и обучение моделей пишутся на Go; модель проекта собственная. Не добавлять чужие предобученные веса в продукт.
- Не исправлять ноты вручную в выводе движка. Для оценки — независимый проверенный эталон и `go/cmd/evaluate`; результаты — в `docs/quality-log.md`.
- Не удалять пользовательские данные без явного согласия владельца.
- Перед изменением API сверять маршруты `go/internal/api/server.go` с вызовами `app/static/ui.js`.
- Перед изменением движка искать реальный путь вызова: worker собирает партитуру через `dieza.RunPages`; соседние пакеты и диагностические команды не обязательно участвуют в продукте.
- Не добавлять всё через `git add -A`: в рабочем каталоге бывают чужие незакоммиченные файлы. Данные, веса экспериментов и рабочие планы держать вне Git (планы — `.hermes/plans/`).
- Утверждения о production имеют дату проверки: без доступа к серверу статус проверять заново, а не выводить из старой записи.

## Логотипы сервисов DIEZA.NET

- В шапке каждого сервиса (OMR, Main Access, Games, Store, Tabs, Notes): **маленькая ссылка-лого «♯ DIEZA.NET» на главный сайт** (`https://dieza.net/`) и **крупный собственный логотип сервиса** со ссылкой на его главную. В OMR: `app/static/omr-logo.svg`, классы `.home-link` / `.svc-logo` (`ui.css`, `paid.css`).

## Размещение md-файлов (конвенция)

- **Проектные доки** (ARCHITECTURE, TESTING, UI, qa, format, CICD) — в `docs/`, коммитятся.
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

## Схема БД (декларативный Atlas)

- Схема PostgreSQL описана декларативно: **источник истины — `schema.hcl`**, `schema.sql` — тот же DDL для `dbtest`/ревью; правила — `docs/DATABASE.md`, раздел 2.
- URL целевой и dev-базы — только в `.env` (`OMR_ATLAS_DATABASE_URL`, `OMR_ATLAS_DEV_URL`); `config.yaml` их не содержит. Мёртвые `OMR_ATLAS_DIALECT/SCHEMA/MIGRATIONS_DIR/DEV_DATABASE` удалены.
- Применять схему только через `atlas schema apply` (обёртка `deploy/atlas-schema.sh`, `make schema-apply`); SQL-файлы вручную не запускать.
- Новый DDL — правка `schema.hcl` + `schema.sql`; каталог `migrations/` удалён после выкладки `009`, `migrate apply` на проде не используется.
- Правки данных — только `data/NNN_*.sql` через `deploy/ci/data-migrate.sh` (один раз, checksum); `DELETE`/`TRUNCATE` в data-файлах — осознанное действие владельца.
- Разрушающие изменения схемы (`DROP`, `RENAME`, смена типа, `SET NOT NULL`) блокирует `deploy/ci/schema-lint.sh`; исключение — непустой `deploy/atlas/ALLOW_DESTRUCTIVE` с причиной в первой строке, в том же изменении.
- На проде схему применяет автовыкладка (`deploy/ci/ci-deploy.sh`: `schema diff` → `schema-lint` → `schema apply` → `data-migrate.sh`); вручную — `deploy/prod-deploy.sh --migrated`.

## Тестирование

- Каждый пакет имеет `<name>_test.go`; покрытие минимум 90% для `go/internal/`.
- Моки через ручные stub'ы или gomock; table-driven tests для чистых функций.
- Интеграционные тесты: `*_integration_test.go` с билд-тегом `//go:build integration`.
- E2E-тесты (запуск полного приложения) — билд-тег `//go:build e2e`. Их запускает ТОЛЬКО главный планировщик один раз за фазу; исполнители/суб-агенты их не запускают. Команда: `go test -tags e2e ./...`.
- Локальный `make check`: нужен ONNX Runtime (`brew install onnxruntime`, `ORT_SHARED_LIBRARY_PATH=/opt/homebrew/lib/libonnxruntime.dylib`); подробности и фикстуры (`three-pages.pdf` пустая, для смоука — `smoke-score.pdf`) — `docs/TESTING.md`.

## Зависимости и Git

- Точные версии в `go.mod`; `go mod tidy` перед коммитом.
- main — стабильная ветка; feat/<name> — фичи; Conventional commits.
- Pre-commit из `go/`: `go fmt ./... && go vet ./... && go test ./...` (из корня — `make test`; полный гейт — `make check`).

## Базовая линия и прод (не ломать сделанное)

- **Проблемы и ход работ — два разных файла, не смешивать.** `docs/trouble.md` — реестр: по каждой проблеме или багу записано, **в чём проблема, как решаем и статус** (ОТКРЫТО/ЧАСТИЧНО/ИСПРАВЛЕНО); сюда же архитектурные пункты реестра Эрика (бывший `docs/tarable.md`, слит в `trouble.md`). Исправленные и подтверждённые на проде баги **переносятся целиком в `docs/trouble-archive.md`** (ID, статус и коммит сохраняются); в `trouble.md` остаются открытые и частичные, сводка и чек-лист; сводку обновлять в том же коммите. `docs/worklog.md` — только ход работ: что сделано, коммиты, выкладки на прод, запуски, бэкапы. Отдельные файлы-планы под баг не создавать, в `docs/quality-log.md` — только замеры.
- **Эталоны (`reference/`):** `sosna-reference.musicxml` («Сосна») и `viskov-heruvimskaya-pesn.musicxml` («Херувимская песнь», А. Висков, от владельца). Не удалять и не менять без слова владельца; новый эталон — коммитить в `reference/` и описать в `docs/trouble.md`.
- **«Сосна» (движок `go`) на `omr.dieza.net` распознаётся идеально** — подтверждено владельцем 2026-11-29 (повторно; больше не переспрашивать) (`docs/quality-log.md`). Любое изменение движка, просмотрщика (`app/static/score.js`) или слоя БД не должно ухудшить «Сосну». Результаты не на проде не считаются результатами: проверять на проде.
- Перед правкой просмотрщика: `go test ./test/viewer_check` (Chrome headless; `VIEWER_XML=путь.musicxml go run ./test/viewer_check` — на выводе движка с прода). Не упрощать правила `breakWordsOverRests`, `dashChains`, единый размер шапки (`pageHead`) без замера на фикстурах «Сосна» и «Ныне отпущаеши».
- **БД:** SQL только в `go/internal/db/queries/mappers/*.xml` (juice), HTTP-слой — через `go/internal/service`; правила — `docs/DATABASE.md`, раздел 10. После любых правок слоя данных — `go test ./internal/db/`.
- **Открытый доступ (`OMR_OPEN_ACCESS`):** выключен на проде 2026-12-19 по решению владельца (`T-access` в архиве); проверка прав `access.entitled` работает штатно. При необходимости временно включить снова — добавить `OMR_OPEN_ACCESS=1` в `/opt/dieza-omr/.env` и выполнить `systemctl restart dieza-omr-api`.
- Подписывать cookie сессии боевым секретом и действовать от имени реальных аккаунтов нельзя; проверки на проде — в браузере владельца или по логам и БД (чтение).
- **Прод-сервер** (ssh-алиас `sniper`, PostgreSQL 19 на `:5433`, база `dieza_omr`). Бинарники — `/opt/dieza-omr/bin/{api,worker}`, статика — `/home/ubuntu/dieza-omr/app/static`, сервисы `dieza-omr-api`, `dieza-omr-worker` (systemd, пользователь `ubuntu`). Перед записью в боевую БД — `pg_dump` (`/usr/lib/postgresql/19/bin/pg_dump`; в PATH по умолчанию стоит 17) в `/var/backups/dieza-omr/`. Ручной дамп: `sudo -u postgres /usr/lib/postgresql/19/bin/pg_dump -p 5433 -Fc dieza_omr | sudo tee /var/backups/dieza-omr/dieza_omr-pre-<метка>.dump >/dev/null` (`pg_dump -f` от `postgres` в этот каталог падает с Permission denied), проверка — `pg_restore -l`. Автовыкладка делает дамп сама перед миграциями (`predeploy-*.dump`, последние 30). `deploy/deploy.sh` (предсобранные бинарники, root) не используется — только автовыкладка, аварийно `deploy/prod-deploy.sh`.

## CI/CD и выкладка на прод (ОБЯЗАТЕЛЬНЫЙ процесс: GitHub Actions → сервер)

Подробности — `docs/CICD.md`. Прод получает только то, что лежит в `origin/main` и прошло проверки в GitHub Actions. Сервер к репозиторию доступа не имеет.

1. **Рабочий цикл ИИ после правки:** `make check` локально (с `OMR_TEST_DATABASE_URL`, тестовая БД, не боевая) → коммит → `git push origin main` → **дождаться результата Actions и проверить прод** (`gh run watch`, `gh run list`; затем прогон на проде по `docs/trouble.md`). Считать задачу сделанной можно только когда job `deploy` зелёный и проверка на проде выполнена.
2. Пайплайн `.github/workflows/ci-cd.yml`: shellcheck, проверка схемы (`schema-lint`, `schema.hcl` ≡ `schema.sql`), gofmt изменённых файлов, `go build/vet/test` на одноразовом PostgreSQL, smoke (реальные API+worker+модель), сборка linux/amd64, выкладка, health-check, **автоматический откат при неудаче**, уведомление в Telegram. PR и ветки кроме `main` на прод не выкладываются.
3. **Прод руками не менять и бинарники руками не копировать.** Исключение — авария при недоступном GitHub Actions: `deploy/prod-deploy.sh [--dry-run] [--no-check] [--migrated] api|worker|all|static` (требует `HEAD == origin/main`, чистое дерево), и затем записать причину в `docs/worklog.md`. Перед перезапуском воркера вручную — проверить, что нет активных запусков (`run.status` в `queued`/`running`); автовыкладка это проверяет сама (ждёт до 10 минут).
4. Одна выкладка за раз: `concurrency: omr-production-deploy` в Actions и `flock` на сервере. Не запускать выкладку, пока идёт другая; не перезапускать упавший deploy вслепую — сначала прочитать лог.
5. **Схема** — только вперёд и **обратно совместимая** с предыдущей версией кода (expand/contract): не удалять/переименовывать/менять тип/`SET NOT NULL` за одну выкладку (`deploy/ci/schema-lint.sh` блокирует такой план `schema diff`; исключение — непустой `deploy/atlas/ALLOW_DESTRUCTIVE` с причиной в первой строке). Каталог `migrations/` удалён, новые DDL — только в `schema.hcl`. Перед применением сервер сам делает `pg_dump` (`/var/backups/dieza-omr/predeploy-*.dump`); восстановление БД из дампа — только по решению владельца.
6. **Откат:** автоматический при провале health-check; вручную — Actions → `rollback` или `ssh omr-deploy@СЕРВЕР rollback`. Схему БД откат не меняет.
7. **Секреты** (`DEPLOY_*`, `TELEGRAM_*`, ключи, `.env`) — только в GitHub Secrets/на сервере; не читать их в вывод, не коммитить и не писать в чат — в репозиторий, логи и коммиты они не попадают. Ключ деплоя — отдельный пользователь `omr-deploy` с ограниченной командой; не расширять его права.
8. **Сервер общий:** на нём работают чужие проекты (sellbuy, cheki, avito, WordPress-сайты, docker, MariaDB, второй PostgreSQL). Выкладка трогает только `dieza-omr-{api,worker}`, `/opt/dieza-omr`, `app/static` OMR и БД `dieza_omr`. Не останавливать другие сервисы, не менять nginx/systemd/`.env` без отдельного решения владельца и аудита.
9. **SSH на сервер:** не делать серию неудачных попыток входа — `fail2ban` блокирует IP (ban ≈ 10 минут, блокируется и владелец). Команды с опциями ssh в zsh собирать массивом или запускать через `bash -c`.
10. **Результат считается только по проду** (`omr.dieza.net`): после выкладки поставить в очередь запуск того же скора, дождаться `done`, сверить с печатью и «Сосной»; итог записать в `docs/trouble.md`, ход работ — в `docs/worklog.md`.
11. Изменение самого процесса — одним коммитом: `.github/workflows/*`, `deploy/ci/*`, `docs/CICD.md` и этот раздел. Серверные скрипты `deploy/ci/*.sh` обновляются на сервере администратором (`setup-server.sh`), автодеплой их не перезаписывает.
12. **Откат/Health-check — что считается провалом:** `/health` не 200, сервис не `active`, `panic`/`fatal error` в журнале. Провал — это красный deploy; сообщить владельцу (Telegram уже уведомит), записать в `docs/trouble.md` причину.
