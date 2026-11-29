# Миграция слоя БД Dieza OMR на gobatis — план и детальные задания

> **For Hermes:** план для исполнения по subagent-driven-development (LEAN: 1 fast-Worker на волну, гейт оркестратором после каждой волны, один Verifier в конце).

**Goal:** заменить прямую работу с PostgreSQL (pgx/pgxpool, ~90 точек SQL-вызовов) на движок github.com/gobatis/gobatis во всём коде и заодно вынести SQL из HTTP-хендлеров в репозиторий-слой `internal/db`.

**Architecture:** gobatis становится единственным движком доступа: `batis.Open(postgres.Open(dsn))`, нативный SQL с параметрами `#{name}`, сканирование в структуры, транзакции через `db.Begin()`. SQL пересматривается: размазанный по `internal/api` SQL переезжает в методы репозитория `internal/db`, антипаттерны (игнор ошибок, тихий skip scan-ошибок) устраняются. DDL остаётся в Atlas-миграциях — авто-миграцию gobatis (`db.Migrate`) не используем.

**Tech Stack:** Go 1.27.4, gobatis (v0.0.0-20241217015933, MIT), его драйвер `gobatis/driver/postgres` (на базе pgx/v5), PostgreSQL 19 (локально и на сервере), Atlas для DDL.

---

## 0. Контекст (проверено в коде, 2026-11-28)

### 0.1. Текущее устройство доступа к БД

- Ядро: `go/internal/db/db.go` — обёртка над `pgxpool.Pool` (`db.Connect`, `db.Pool()`), 8 методов с SQL:
  `GetAccountByDiezaUID`, `GetAccountByID`, `CreateAccount`, `ListScores`, `EnqueueRun`,
  `GetRunOverrides`, `DequeueRun`, `CompleteRun` (db.go:64-226).
- Дополнительно: `go/internal/db/access.go` — `Entitled`, `RedeemPromo` (транзакция из 4 стейтментов),
  `AddSupportMessage`, `SetAdmin`.
- **SQL размазан по хендлерам**: `internal/api` вызывает `s.db.Pool().Query/QueryRow/Exec/Begin` напрямую:
  `admin.go` (7 вызовов), `auth.go` (3), `billing.go` (12), `download.go` (3), `edits.go` (14, включая
  транзакцию edits.go:285), `nometer.go` (1), `passport.go` (6), `runs.go` (~26 — крупнейший файл),
  `upload.go` (4). Итого ~76 вызовов в api.
- `internal/worker`: `worker.go` (6 вызовов), `external.go` (1), `score_header.go` (2) — тоже через `w.db.Pool()`.
- `internal/filestore/filestore.go:140-159` — собственный минимальный интерфейс `execer`
  (`Exec(...) (pgconn.CommandTag, error)`) для тестируемости без БД.
- Утилиты: `cmd/dataset-build/main.go` (2 вызова), `cmd/dieza-migrate-sources/main.go` (1).
- Тест-инфраструктура: `internal/dbtest/dbtest.go` (создание одноразовой схемы + применение миграций
  через `Pool()`), `internal/api/server_test.go` (своя копия того же + SQL-фикстуры), `worker_test.go`,
  `nometer_test.go`, `db_test.go` — тоже используют `Pool()` и сырой SQL.
- Схема: 5 файлов `migrations/*.sql`, таблицы `account, entitlement, promo_code, promo_redemption,
  api_token, support_message, piece, sample, dataset, model, model_set, eval_result, score, run,
  run_page, export, correction, audit_log` (docs/DATABASE.md).
- **Состояние Atlas-перехода (28.11.2026, ветка `fix/pickup-ghost-note-lyrics-lang`, 11 коммитов,
  в main ещё НЕ влита):** переход уже исполнен в коде — `atlas.hcl` (env `local`/`prod`, URL только
  из `OMR_ATLAS_DATABASE_URL`/`OMR_ATLAS_DEV_URL`), `migrations/atlas.sum`, обёртка
  `deploy/atlas-migrate.sh` (`status|check|apply|baseline NNN`, маскирование URL, drift-проверка),
  `make migrate`; самописный `deploy/migrate.sh` **удалён**; production baseline зафиксирован
  (quality-log), база переведена на PostgreSQL 19; `atlas migrate lint` Pro-only в Atlas ≥0.38 —
  check = status + drift. **Приоритет перед любыми задачами плана: слить ветку в main** —
  задачи 1.3 и 8.4 ниже исходят из этого состояния.

### 0.2. pgx-специфика, которую нужно воспроизвести на gobatis

| Механика | Где | Риск при переносе |
|---|---|---|
| `pgx.ErrNoRows` | edits.go:346, upload.go:103 и др. | нужен эквивалент в gobatis (страница error-handling не открылась — проверить в тестах библиотеки) |
| `pgconn.CommandTag` / `RowsAffected()` | access.go:47-51 (`ON CONFLICT DO NOTHING`), filestore `execer`, runs.go:889 | у gobatis свой Result API — проверить наличие RowsAffected |
| `int4[]` → `[]int` (run.pages) | db.go:177, 212 | через `database/sql`-совместимый слой сканирование массивов почти наверняка не работает «из коробки» — нужны кастомные типы (`Scanner/Valuer`, docs/tutorials/customize-data-type) или `::text`-касты |
| `jsonb` (passport, passport_confirmed) | db.go:169-177, 185-200; worker.go:282 | то же — кастомный тип или скан `[]byte` |
| `bytea` (source_sha256, token_hash) | db.go, api/auth.go | проверить скан `[]byte` |
| `uuid` → `string` (score.id) | повсеместно | pgx конвертирует uuid в string нативно; совместимый слой — вероятно нет; проверять, при необходимости `::text` в SELECT |
| `RETURNING` | почти все INSERT/UPDATE | gobatis поддерживает (`batis.Returning`) + в нативном SQL |
| `FOR UPDATE SKIP LOCKED` + подзапрос | db.go DequeueRun | нативный SQL через `db.Query` — должно работать, проверить в интеграционном тесте |
| `tx.Begin/Rollback/Commit` | access.go:29-67, edits.go:285 | `db.Begin()` + WrapTx; проверить поведение `defer tx.Rollback` |
| DSN + `search_path` в query-параметре | dbtest, server_test (изоляция схем) | проверить, что драйвер gobatis пропускает search_path |

### 0.3. Факты о gobatis (собрано с сайта/репозитория, 2026-11-28)

- Версия: `v0.0.0-20241217015933-f416b124896e` — **ни одного тегированного релиза**, последний коммит 2024-12. В go.mod фиксировать точный псевдо-коммит.
- Зависимости включают `jackc/pgx/v5 v5.4.3` (у проекта 5.7.2 — MVS поднимет до 5.7.2, проверить сборку), `antlr4-go` (парсер dynamic SQL — заметный вес дерева зависимостей), `go-sql-driver/mysql` и prometheus-метрики (транзитивно тянутся даже для postgres-проекта).
- API: `batis.Open(postgres.Open(dsn))`; `db.Query/Exec/Insert/Update/Delete/Run`; параметры `#{name}` + `batis.Param`; опции `batis.OnConflict`, `batis.Returning`, `batis.Where`; `db.Run(batis.Paging{...})` для пагинации; транзакции `db.Begin()`/`WrapTx(ctx, tx)` + `db.WithContext(ctx)`; hooks; Debug/DryRun/Loose modes; свой логгер; `db.Migrate(&Model{})` — **не использовать** (Atlas — единственный источник DDL).
- Драйвер `gobatis/driver/postgres` — внутри на pgx/v5; **не проверено**: нативный pgx или `database/sql`-stdlib, поддержка пулов (docs/tutorials/conn-pool), контекстный cancel, ErrNoRows, RowsAffected, uuid/массивы/jsonb. Всё это — Wave 0 (spike).

### 0.4. Пересмотр логики запросов (что меняется помимо движка)

Выявленные антипаттерны, устраняемые в этом же рефакторинге:

1. **SQL в HTTP-хендлерах** — ~76 вызовов в `internal/api` вне `internal/db`. Перенос: каждый хендлер получает метод репозитория, SQL живёт в `internal/db`.
2. **Игнор ошибок БД**: `_, _ = s.db.Pool().Exec(...)` — admin.go:197,200,257; auth.go:104; auth_handlers.go:203; billing.go:143,167,174,182,202,291,303; edits.go:111; passport.go:128; runs.go:306,912,917. Решение: ошибки логируются через `slog` (audit-пути — осознанные исключения с комментарием по правилам проекта).
3. **Тихий пропуск scan-ошибок**: `rows, _ := ...Query` и `if rows.Scan(...) == nil` — admin.go:25,48,70; runs.go:71,105,626. Решение: явная обработка/логирование, ошибки скана не глотаются.
4. **Ручной positional Scan в структуры** — заменяется сканированием gobatis в структуры (единый маппинг колонок, DRY).
5. **Дубли `latest`-подзапроса и похожих CTE** внутри runs.go/edits.go — при переносе вынести повторно используемые фрагменты SQL в константы пакета db.
6. **filestore `execer`** — интерфейс с `pgconn.CommandTag` привязан к pgx; адаптировать к типу результата gobatis (см. решение D4).

---

## 1. Общий план (волны и гейты)

| Волна | Содержание | Гейт |
|---|---|---|
| W0 | Spike gobatis: сборка + изолированный эксперимент на всех pgx-механиках из 0.2 | таблица «механика → подтверждённый способ» в плане |
| W1 | Ядро `internal/db`: подключение gobatis, кастомные типы, служебный admin-коннект, dbtest | `go build ./...` + тесты `internal/dbtest` |
| W2 | Методы репозитория db.go + access.go на gobatis (SQL остаётся тем же семантически) | `go test ./internal/db/...` (с OMR_TEST_DATABASE_URL) |
| W3 | Перенос SQL из api: мелкие файлы (upload, auth, download, nometer, passport) | `go test ./internal/api/...` |
| W4 | Перенос SQL из api: runs.go | `go test ./internal/api/...` |
| W5 | Перенос SQL из api: edits.go (транзакция), billing.go, admin.go; удаление `db.Pool()` | `go test ./internal/api/...` |
| W6 | worker (worker.go, external.go, score_header.go) + filestore (execer) | `go test ./internal/worker/... ./internal/filestore/...` |
| W7 | Утилиты cmd/dataset-build, cmd/dieza-migrate-sources | `go build ./...` |
| W8 | Чистка: тесты на избыточность, pgx-импорты, go.mod tidy, единый полный прогон, доки | `go build/vet/test ./...` + `make check` |

Параллелизация: W3.1–W3.3 и W5-файлы непересекающиеся — можно батчами по 2-3 карточки; W4 и W5.W5 — строго после W3 (общие файлы api). Гейт после каждой волны — оркестратор сам (терминал).

**Правила исполнителей:** из `go/`: `go build ./...`, `go vet ./<pkg>/...`, `go test ./<pkg>/...`; интеграционные тесты требуют `OMR_TEST_DATABASE_URL` (без неё — честный Skip в отчёте, не «зелёно»). Полный прогон — только W8.

---

## 2. Детальные задания

### Wave 0 — Spike gobatis (верификация, ~1 исполнитель)

**Задача 0.1. Добавить gobatis в go.mod и собрать проект**
- Файлы: `go/go.mod`, `go/go.sum`.
- Шаги: `go get github.com/gobatis/gobatis@v0.0.0-20241217015933-f416b124896e`; `go mod tidy`; `go build ./...`; убедиться, что pgx не даунгрейдился (`go list -m github.com/jackc/pgx/v5` → 5.7.2) и vet чист.
- Критерий: сборка и vet зелёные, версия в go.mod зафиксирована.

**Задача 0.2. Spike-программа проверки механик (не в репозиторий, во временный каталог/отдельную ветку)**
- Шаги: маленькая Go-программа против локального `dieza_omr_test`, проверяющая по списку из 0.2: (1) `batis.Open(postgres.Open(dsn))` с `search_path` в DSN; (2) нативный SQL c `#{param}` и `RETURNING`; (3) скан в структуру; (4) `int4[]` → `[]int` (и запасной вариант `::text`+парсинг или кастомный Valuer); (5) `jsonb` → структура/`[]byte`; (6) `bytea` → `[]byte`; (7) `uuid` → `string` (и запасной `::text`); (8) ErrNoRows-эквивалент (пустой QueryRow); (9) RowsAffected после `ON CONFLICT DO NOTHING`; (10) транзакция: Begin/Rollback на ошибке, WrapTx; (11) `FOR UPDATE SKIP LOCKED`; (12) контекстный timeout/cancel; (13) пул/лимиты соединений (docs/tutorials/conn-pool) и prepared statement mode.
- Критерий: таблица результатов в этом плане (раздел «Результаты W0»), для каждой механики — подтверждённый способ или найденное ограничение. Если механика (4)-(7) не поддерживается — зафиксировать выбранную замену (кастомный тип vs SQL-каст) как решение D2b.

**Задача 0.3. Принять архитектурные решения D1–D6 (оркестратор + пользователь)**
- По итогам spike закрыть открытые вопросы из раздела 4 (см. ниже), зафиксировать решения в плане с номерами.

---

### Wave 1 — Ядро internal/db

**Задача 1.1. Переписать `db.Connect` на gobatis**
- Файлы: `go/internal/db/db.go`.
- Шаги: `DB` хранит gobatis-сессию (точный тип — по результату spike: `*batis.DB`/ConnPool); параметры пула (MaxConns=20, MinConns=2, lifetime/idle — db.go:22-26) переносятся в настройки gobatis/драйвера; Ping при старте сохранить; ошибки — `fmt.Errorf("...: %w", err)`; slog-логгер gobatis подключить к slog проекта.
- Критерий: `go build ./go/...` — все потребители компилируются (временно оставить `Pool()`-заглушку или править в той же волне — по решению D5).

**Задача 1.2. Кастомные типы PostgreSQL-специфики**
- Файлы: новый `go/internal/db/types.go`.
- Шаги: типы для `int4[]` (`[]int`), `jsonb` (враппер над `Overrides`/`map[string]any` с json-сериализацией), если spike показал необходимость — для `uuid`. Scanner/Valuer по канону gobatis (docs/tutorials/customize-data-type). Table-driven unit-тесты маппинга в обе стороны.
- Критерий: `go test ./internal/db/...` зелёный (юнит-часть).

**Задача 1.3. Служебное admin-соединение для dbtest (решение D3) + применение миграций по Atlas**
- Файлы: `go/internal/db/db.go` (или `dbtest.go`), `go/internal/dbtest/dbtest.go`.
- Шаги: dbtest сейчас применяет `migrations/*.sql` сырым Exec (dbtest.go:76-88) — при действующем Atlas это обход реестра (`atlas_schema_revisions`). Перевести на `atlas migrate apply --env local` с URL одноразовой test-схемы (или зафиксировать явное исключение для disposable-схемы с комментарием в dbtest). Функции `CREATE SCHEMA`/`DROP SCHEMA` в dbtest.go переводятся с `Pool()` на gobatis-Exec (либо — по решению D3 — одно служебное pgx-соединение ТОЛЬКО в тест-хелпере; зафиксировать выбор). При check/drift исключать `atlas_schema_revisions`. Проверки-ограждения (`dieza_omr_test`, disposable schema, current_schema) сохраняются без изменений.
- Критерий: `OMR_TEST_DATABASE_URL=... go test ./internal/dbtest/...` — схема создаётся и удаляется, миграции применяются.

**Задача 1.4. Обновить общие тест-фикстуры**
- Файлы: `go/internal/dbtest/dbtest.go` (хелперы `Account`, `Score`), `go/internal/db/db_test.go`.
- Шаги: `Score` (INSERT ... RETURNING) — через gobatis-метод репозитория или Exec; прямые SELECT-ассерты тестов переводятся на методы репозитория из W2 (если метода ещё нет — сырой Exec через gobatis); включить `db_test.go` в общий стиль.
- Критерий: `go test ./internal/db/... ./internal/dbtest/...` с OMR_TEST_DATABASE_URL — зелёные; без переменной — честный Skip.

---

### Wave 2 — Методы репозитория (db.go + access.go)

**Задача 2.1. Перевести 8 методов db.go на gobatis**
- Файлы: `go/internal/db/db.go`.
- Шаги: `GetAccountByDiezaUID`, `GetAccountByID`, `CreateAccount` (INSERT+RETURNING), `ListScores` (лимит/офсет — рассмотреть `batis.Paging`, решение D6), `EnqueueRun`, `GetRunOverrides`, `DequeueRun` (SKIP LOCKED), `CompleteRun`. Семантика SQL не меняется — меняется только движок и скан в структуры. `pgx.ErrNoRows` → эквивалент gobatis (проверить контракты вызывающих: api возвращает 404 на no rows).
- Тесты: расширить `db_test.go` на все 8 методов (позитив + no-rows + очередь пуста).
- Критерий: `go test ./internal/db/...` с OMR_TEST_DATABASE_URL.

**Задача 2.2. Перевести access.go, включая транзакцию RedeemPromo**
- Файлы: `go/internal/db/access.go`.
- Шаги: `Entitled` (COALESCE/EXISTS — нативный SQL), `RedeemPromo` через `db.Begin()` + WrapTx, сохраняя порядок блокировок (FOR UPDATE → ON CONFLICT DO NOTHING → UPDATE used → INSERT entitlement), `RowsAffected`-проверку и 3 доменные ошибки (`ErrPromoUnknown/Used/Limit` — контракты api не меняются), `AddSupportMessage`, `SetAdmin`.
- Тесты: интеграционные на все 4 ветки RedeemPromo (успех, неизвестный код, лимит, повторное использование).
- Критерий: как 2.1.

**Задача 2.3. Новые репозиторий-методы для api-запросов мелких файлов (подготовка W3)**
- Файлы: `go/internal/db/` (новые методы по доменам: `db_score.go`, `db_account.go` — раскладку по файлам выбрать по DRY, без фантомных абстракций).
- Шаги: методы для upload (дедуп по sha256, INSERT score, удаление дубля), auth (создание аккаунта, last_used, привязка dieza_uid), download/nometer/passport (SELECT существования, пути, UPDATE passport-полей). Сигнатуры — по фактическим вызовам в хендлерах (edits/upload/runs читаются в задачах волны).
- Критерий: тесты пакета db зелёные; методы используются в W3.

---

### Wave 3 — api: мелкие файлы

**Задача 3.1. upload.go**
- Файлы: `go/internal/api/upload.go` (101-190), тесты `server_test.go` (фикстуры, затрагивающие эти пути).
- Шаги: 4 вызова → методы из 2.3; проверка `pgx.ErrNoRows` на дедупе — эквивалент gobatis; в хендлере не остаётся SQL.
- Критерий: `go test ./internal/api/...` зелёный.

**Задача 3.2. auth.go + auth_handlers.go**
- Файлы: `go/internal/api/auth.go` (92-107), `auth_handlers.go` (203).
- Шаги: 3 вызова → методы; игнор ошибки `_, _ = Exec` (логирование last_used — решение D1a).
- Критерий: как 3.1.

**Задача 3.3. download.go, nometer.go, passport.go**
- Файлы: `download.go` (33-87), `nometer.go` (38-45), `passport.go` (128-240).
- Шаги: 10 вызовов → методы (passport: 4 UPDATE'а паспортных полей одним методом или по одному — по DRY, решение фиксировать в отчёте задачи).
- Критерий: как 3.1.

---

### Wave 4 — api: runs.go

**Задача 4.1. Перенести SQL из runs.go (≈26 вызовов) в репозиторий**
- Файлы: `go/internal/api/runs.go`, `go/internal/db/` (новые методы), `server_test.go`.
- Шаги: группами: (а) чтение score+run+exports+edits для карточки (32-125); (б) существование/права доступа (247-260, 379-381, 462-502, 564-603); (в) список правок с джойном (626-656); (г) saved_result (746-870, 810 DELETE); (д) UPDATE'ы/DELETE (306, 790, 889 с tag.RowsAffected, 912-917). Повторяющийся `latest`-подзапрос — общая константа пакета db. Тихие `Scan()==nil` и `rows, _` — устранить (D1b). `tag.RowsAffected` из runs.go:889 — через gobatis-результат.
- Критерий: `go test ./internal/api/...`; в runs.go нет импорта pgx и вызовов Pool().

---

### Wave 5 — api: edits/billing/admin + демонтаж Pool()

**Задача 5.1. edits.go — включая транзакцию**
- Файлы: `go/internal/api/edits.go` (49-176, 285-346, 393-396), `server_test.go`.
- Шаги: 12 вызовов → методы; транзакция edits.go:285 (`FOR NO KEY UPDATE` + INSERT edit) — gobatis-транзакция с сохранением порядка блокировки; ветка `pgx.ErrNoRows` (346) — эквивалент; `mustJSON` остаётся.
- Критерий: `go test ./internal/api/...`.

**Задача 5.2. billing.go (12 вызовов Stripe-апсертиков)**
- Файлы: `go/internal/api/billing.go`, `internal/db/` (методы subscription/invoice/entitlement).
- Шаги: перенести с сохранением точной семантики upsert'ов; игнорируемые ошибки `_, _ =` — логировать (вебхук Stripe не должен падать из-за лог-записи, решение зафиксировать); транзакционность, если была, сохранить.
- Критерий: как 5.1.

**Задача 5.3. admin.go (7 вызовов) + пагинация/поиск**
- Файлы: `go/internal/api/admin.go`, `internal/db/`.
- Шаги: 3 списка (entitlements+promo+поиск) и 4 exec → методы; `rows, _ :=` — устранить; для списков рассмотреть `batis.Paging` (D6); «поле поиска q» — параметризованный LIKE.
- Критерий: как 5.1.

**Задача 5.4. Демонтаж `db.Pool()`**
- Файлы: `go/internal/db/db.go`, все оставшиеся потребители (grep-аудит по `Pool()`).
- Шаги: удалить метод `Pool()` и импорты pgx из internal/*; проверить, что ни один тест/хелпер не остался на Pool().
- Критерий: `go build ./...`; `go vet ./...`; поиск `pgx` в internal/ даёт только транзитивные следы go.sum.

---

### Wave 6 — worker и filestore

**Задача 6.1. worker.go, external.go, score_header.go**
- Файлы: `go/internal/worker/worker.go` (82-84, 282, 290, 341-349, 490-507), `external.go` (52), `score_header.go` (31-48).
- Шаги: 9 вызовов → методы репозитория (UPDATE passport/progress/exports — в db-методы `SetRunPassport`, `SetRunProgress`, `AddExport` и т.п.); `worker_test.go` — фиксстуры через репозиторий.
- Критерий: `go test ./internal/worker/...` (с OMR_TEST_DATABASE_URL; без — Skip честно).

**Задача 6.2. filestore `execer` на gobatis (решение D4)**
- Файлы: `go/internal/filestore/filestore.go` (140-159), `filestore_test.go`.
- Шаги: интерфейс `execer` перевести на тип результата gobatis (или узкий собственный тип `ExecResult{RowsAffected int64}` в filestore — вариант B, развязывает от движка); вызов из worker/пути домиграции адаптировать; юнит-тесты без PostgreSQL сохранить.
- Критерий: `go test ./internal/filestore/...` зелёный без БД.

---

### Wave 7 — Утилиты cmd

**Задача 7.1. dataset-build и dieza-migrate-sources**
- Файлы: `go/cmd/dataset-build/main.go` (47-103), `go/cmd/dieza-migrate-sources/main.go` (42-49).
- Шаги: `db.Connect` + методы/Exec через gobatis; `SELECT DISTINCT source_path` — Query+скан в структуру или []string.
- Критерий: `go build ./...`; smoke одной утилиты на test-БД при доступности.

---

### Wave 8 — Финал: чистка, полный прогон, доки

**Задача 8.1. Аудит тестов на избыточность (Rule 9)**
- Шаги: пройтись по тестам затронутых пакетов: удалить ассерты «константа сама на себя», дубли фикстур (server_test.go дублирует dbtest.Open — рассмотреть унификацию, DRY), закрыть дыры покрытия новых db-методов (границы: no-rows, пустые списки, отменённый ctx, конкурентный DequeueRun).
- Критерий: список удалённых/добавленных тестов в отчёте; защищённые классы (regression/integration/race) не тронуты.

**Задача 8.2. Зависимости**
- Файлы: `go/go.mod`, `go/go.sum`.
- Шаги: `go mod tidy`; проверить, что прямой зависимости на pgx у проекта не осталось (остаётся транзитивной через gobatis); зафиксировать псевдо-версию gobatis комментом в plan/доке.
- Критерий: `go mod tidy` без диффа; `go build ./...`.

**Задача 8.3. Единый полный прогон (единственный в плане)**
- Команды: из `go/`: `go build ./... && go vet ./... && go test ./...`; из корня: `make check` (с `OMR_TEST_DATABASE_URL`).
- Критерий: всё зелёное; если постгресовые тесты пропущены — явно указать в отчёте.

**Задача 8.4. Обновление доков**
- Файлы: `docs/DATABASE.md`, `docs/ARCHITECTURE.md`, `go/AGENTS.md` (проверить упоминания pgx).
- Шаги: в ветке Atlas DATABASE.md/ARCHITECTURE.md уже переписаны под Atlas — не откатывать их, а обновить ТОЛЬКО разделы о слое доступа к БД: описать gobatis-слой, кастомные типы, правило «SQL только в internal/db», запрет `db.Migrate()` gobatis (Atlas — источник DDL), актуальную версию PostgreSQL 19.
- Критерий: упоминания pgxpool в доках либо удалены, либо помечены как история; Atlas-состояние доков сохранено.

---

## 3. Результаты Wave 0 (выполнено 2026-11-28, PostgreSQL 19.0, :5433, схема-однодневка в dieza_omr_test)

Драйвер `gobatis/driver/postgres` — это `database/sql` + `pgx/v5/stdlib` (не нативный pgx). pgx в go.mod остался на 5.7.2, сборка и vet зелёные.

> **Исправление первоначального вывода (2026-11-29): upstream-gobatis уязвим к SQL-инъекции.** Исполнитель вызывает `xsql.Parse(d.logger.Explain, ...)`, из-за чего каждый `#{param}` подставляется клиентом в текст SQL, а строки экранируются как `\'` (MySQL-стиль) — в PostgreSQL это закрывает литерал. Воспроизведено на тестовой схеме: значение `x\', chr(77)); INSERT INTO victim (v) VALUES (chr(80)); --` выполнило постороннюю вставку. Решение D8: патч-форк `go/third_party/gobatis` (`replace` в go.mod), в `executor.go` `xsql.Parse(nil, ...)` включает штатный режим связывания (`$n` + аргументы драйвера). Описание правки — `go/third_party/gobatis/PATCHES.md`, регрессия — `go/internal/db/inject_test.go` (падает на непропатченной библиотеке). Строки ниже про `bytea`/`jsonb`/`int4[]` измерены на upstream; в режиме связывания они сохраняются (все параметры-срезы по-прежнему разворачиваются в список, поэтому массивы и bytea передаются строкой с кастом); нетипизированный `nil` в параметре падает — `db.P` превращает его в nil-указатель.

| Механика | Статус | Подтверждённый способ / ограничение |
|---|---|---|
| Open + `search_path` в DSN | OK | `batis.Open(postgres.Open(dsn))`, `current_schema()` = заданная схема |
| Нативный SQL, `#{param}`, `RETURNING` | OK | `db.Query(sql, batis.Param(...)).Scan(&dest).Error` |
| Скан в структуру | OK, **тег `db:"col"`** (не `batis`) | без тега — snake_case имени поля; при промахе имени значение молча пустое, ошибки нет → в тестах проверять заполнение полей |
| `uuid` → `string` | OK | поле `string`, каст `::text` не нужен |
| `timestamptz` → `time.Time` | OK как поле структуры | голый `time.Time` как приёмник — нулевое значение (трактуется как структура) |
| `int4[]` → `[]int` | OK через custom-тип | тип со `Scan(string)` (`IntArray`); параметр — **строка** `"{1,2}"` + `#{p}::int4[]`; `[]int` как параметр разворачивается в список `(1,2)` (годится только для `IN #{ids}`), nil/пустой срез → синтаксическая ошибка `()` |
| `jsonb` | OK как `string` | поле `string` или custom-тип; в `[]byte`, `json.RawMessage`, `map` — ошибка скана; параметр — строка + `#{p}::jsonb` |
| `bytea` | OK как `string`/custom-тип | в `[]byte` напрямую — ошибка «unsupport reflect type string to []uint8»; параметр `[]byte`/Valuer **портится** (сохраняется `<binary>`/разворачивается в список) → передавать hex-строкой `decode(#{h}, 'hex')`, читать `encode(h,'hex')` либо через custom-тип со `Scan(string)` |
| ErrNoRows-эквивалент | **нет** | `Scan(&struct)` на 0 строк даёт nil-ошибку и нулевую структуру; `Affect(1)` 0 строк не ловит. Не-найдено определять сканом в срез и `len==0`; в `internal/db` вводим `db.ErrNotFound` |
| `RowsAffected` | OK для `db.Exec` | настоящий `sql.Result` (`ON CONFLICT DO NOTHING` → 0, UPDATE → n). Для `Query` — число отсканированных строк (UPDATE без RETURNING → 0) |
| Транзакции | **ловушка** | `tx.Exec(...)` внутри `db.Begin()` сам делает Commit (withTx) → не атомарно. В транзакции писать только через `tx.Query(...).Scan(...)` (+`RETURNING`); Rollback после упавшего стейтмента работает; без Commit/Rollback соединение не освобождается — всегда `defer` |
| `FOR UPDATE SKIP LOCKED` | OK | одним `Query ... RETURNING` и в транзакции (`select ... for update`) |
| ctx timeout/cancel | OK | `db.WithContext(ctx)`, отмена через 201 мс при таймауте 200 мс |
| Пул | OK | `db.DB()` возвращает `*sql.DB`: `SetMaxOpenConns(20)`, `SetMaxIdleConns(2)`, `SetConnMaxLifetime`; MinConns в `database/sql` нет (заменяем MaxIdle); 250 запросов (в т.ч. 50 с ошибкой) → open=1, утечек нет |

Следствия для плана: SQL остаётся чистым, но все bytea/jsonb/int4[]-параметры идут строками с кастами; чтение — через типы `IntArray`/`Bytea`/`JSONText` в `db/types.go`; ошибка «не найдено» — собственная.

## 4. Решения D1–D7 (приняты 2026-11-28 по рекомендациям плана)

- **D1a. Игнорируемые `_, _ = Exec`** — логировать через slog везде, кроме обоснованных audit-записей (комментарий по правилам проекта).
- **D1b. Тихие scan-ошибки** (`rows, _`, `Scan()==nil`) — устраняются, ошибки возвращаются/логируются.
- **D2b. Кастомные типы** `IntArray`, `Bytea`, `JSONText` в `db/types.go`; параметры — строки с SQL-кастами (см. раздел 3, spike показал, что Valuer для срезов не работает).
- **D3. Служебные запросы тест-хелпера** (CREATE/DROP SCHEMA) — через gobatis-Exec.
- **D4. filestore `execer`** — собственный узкий тип результата, развязка от движка.
- **D5. `Pool()`** — держать до конца W5, удалить в 5.4. На переходный период `DB` держит и pgxpool, и gobatis.
- **D6. Пагинация** — LIMIT/OFFSET как сейчас, `batis.Paging` не используем.
- **D8. Безопасность параметров (2026-11-29):** upstream-gobatis подставляет значения в SQL с неверным экранированием. Принят патч-форк с `replace` (вариант «Патч-форк», выбор пользователя); альтернативы — собственный formatter и отказ от gobatis — отклонены.
- **D7. Риск библиотеки**: принимается осознанно; commit зафиксирован в go.mod; движок изолирован в `internal/db`. Дополнительно из spike: нет ErrNoRows, ловушка Exec-в-транзакции, молчаливые промахи имён колонок — закрываются тестами и обёрткой в `internal/db`.

## 5. Риски

1. Механики pgx (массивы, jsonb, uuid, RowsAffected) могут не работать в gobatis без обходов — закрывается W0 до начала правок.
2. Совместимость pgx 5.7.2 (проект) и 5.4.3 (пин gobatis) в одном графе — проверяется задачей 0.1.
3. runs.go/edits.go — крупные файлы с ветвлением прав доступа; регрессия видна только в интеграционных тестах — прогон api-пакета обязателен с БД.
4. Изменение поведения при устранении тихих ошибок (D1a/D1b) — может вскрыть давние баги; фиксировать находки отдельно, не маскировать.
5. `make check` требует доступной test-БД; волны без неё — только build/vet + юнит-часть, полный прогон в 8.3.
6. Ветка `fix/pickup-ghost-note-lyrics-lang` (Atlas-переход, PostgreSQL 19) ещё не влита в main: любые задачи плана стартовать только после merge, иначе правки 1.3/8.4 лягут на устаревшее состояние (удалённый `deploy/migrate.sh`, README-описание pgxpool). База — PostgreSQL 19 (доки в main ещё говорят про 16): учитывать при spike W0.

## 6. Минимальный набор при дедлайне

W0 → W1 → W2 → W3–W6 последовательным одним исполнителем (без параллели) → 8.3 → 8.4; вырезать 8.1 и Paging (D6).

## 7. Итоги выполнения (2026-11-29)

Ветка `feat/gobatis` (от main с влитым Atlas-переходом). Тестовая БД: локальный PostgreSQL 19 (`:5433`), база `dieza_omr_test`, роль `omr_test` без суперправ. Production-БД не затрагивалась.

| Волна | Статус | Что сделано |
|---|---|---|
| W0 | выполнена | Spike (раздел 3); найдена и закрыта SQL-инъекция upstream (D8) |
| W1 | выполнена | `db.Connect` на gobatis, `types.go` (`IntArray`, `Bytea`, `JSONText`), `query.go` (`P`, `queryOne/queryAll`, `InTx`, `ErrNotFound`), `dbtest` на gobatis |
| W2 | выполнена | 8 методов `db.go` + `access.go` (`RedeemPromo` в `InTx`), тесты на все ветки |
| W3 | выполнена | upload, auth, auth_handlers, download, nometer, passport |
| W4 | выполнена | `runs.go` целиком (≈26 вызовов) |
| W5 | выполнена | edits (транзакция `AddPitchEdit`), billing, admin; api-тесты переведены на `dbtest.OpenDSN` и хелперы |
| W6 | выполнена | worker (`worker.go`, `external.go`, `score_header.go`), filestore (`SourceRepointer`) |
| W7 | выполнена | `cmd/dataset-build`, `cmd/dieza-migrate-sources` |
| W8 | выполнена | `Pool()` и pgxpool удалены, `go mod tidy` идемпотентен, доки обновлены, полный прогон |

Проверка: `go build ./... && go vet ./... && go test ./...` — зелёные (в пакетах с БД 90 PASS, 1 SKIP — `TestSmoke`, он включается только в `make check`).

### 7.1. Отклонения от плана

- **D8 (новое):** патч-форк gobatis с `replace` вместо чистой зависимости — иначе приложение уязвимо к SQL-инъекции (раздел 3).
- **5.4 выполнена после W7, а не после W5:** worker и `cmd/*` пользовались `Pool()` до своих волн.
- **D4 строже плана:** `filestore` получил доменный интерфейс `SourceRepointer.RepointScoreSource`, а не узкий тип результата; SQL ушёл в `internal/db`.
- **1.3:** одноразовая тестовая схема применяет `migrations/*.sql` напрямую (исключение с комментарием в `dbtest`); `atlas apply` на каждый тест слишком дорог, цепочку Atlas проверяет `tests/migrate.sh`.
- **D6:** `batis.Paging` не использован (LIMIT/OFFSET как раньше).
- Ошибка «не найдено»: `db.ErrNotFound`; SQLSTATE 22P02 (кривой UUID из URL) трактуется как «не найдено», чтобы 404 не превращался в 500.

### 7.2. Найденные по ходу дефекты (D1/«пересмотр логики»)

Исправлены в рамках миграции:

1. **SQL-инъекция в gobatis** (D8) — выше.
2. **`handleResume` не проверял владельца партитуры** (IDOR): любой авторизованный пользователь мог перезапустить чужой упавший запуск по id партитуры. Теперь `ResumeRun` проверяет аккаунт; операция атомарна; регрессия — `TestResumeRunChecksOwner…`, `TestRunLifecycleCancelResumeConfirm`.
3. **`admin.go`: reflected XSS** (`msg`, `q`, имена, заметки выводились без экранирования) — теперь `html.EscapeString`. Сообщения об ошибках админки больше не содержат текст ошибки БД.
4. **`admin.go`: паника при поиске пользователя** (`foundRows, _ := Query(...)` + запрос к несуществующей колонке `account.email`). Поиск теперь по `dieza_uid` и имени.
5. **`handleSaved`: поле `finished_at` всегда 0** (запрос читал несуществующую колонку `export.finished_at`, ошибка глоталась). Теперь берётся время завершения запуска, которому принадлежит экспорт.
6. **`getOrCreateAccount` / `auth.go` создавали аккаунт при любой ошибке БД**, а не только при «не найден»; **`processNext` воркера принимал любую ошибку очереди за «нет задач»**. Теперь различаются `ErrNotFound` и сбои.
7. **Хендлеры отвечали 404 на любой сбой БД** — теперь 500 для сбоев и 404 для «не найдено».
8. `handleCancel`/`handleConfirm`/`handleResume`: проверка статуса и обновление теперь атомарны (`WHERE status …`), двойное подтверждение паспорта даёт 409.
9. Игнорируемые ошибки БД (`_, _ = Exec`, `rows, _ :=`, `Scan()==nil`) заменены на проверку и логирование (D1a/D1b); ответы Stripe/Apple-вебхуков остаются 200 (решение по D1a для вебхуков).

Не исправлены (вне объёма миграции), требуют отдельного решения:

- **Переключатель промокода в админке:** форма шлёт `active=true/false`, код сравнивает с `"1"` — отключённый код нельзя включить обратно из UI.
- **Таблицы `stripe_subscription` и `appstore_receipt` отсутствуют в миграциях** (P0-1, `docs/tarable.md`): на чистой базе подписки не работают; теперь это хотя бы видно в логах.
- Вызовы `w.db.CompleteRun(...)` в воркере по-прежнему игнорируют возвращаемую ошибку (≈30 мест): при сбое БД запуск останется в `running`.
- `make check`: полный смоук (`TestSmoke`) упирается в отсутствие ONNX Runtime на этой машине (`ORT_SHARED_LIBRARY_PATH`); часть до ML-этапа (загрузка, очередь, воркер, карточка) через реальные процессы проходит.
