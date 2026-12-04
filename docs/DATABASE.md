# База данных Dieza OMR: схема и миграции

> Вынесено из [ARCHITECTURE.md](ARCHITECTURE.md). Источник правды по DDL —
> декларативный `schema.hcl`; `schema.sql` — тот же DDL в plain SQL для
> `dbtest` и ревью. Код, который использует схему, — только `go/internal/db`
> (описание слоя доступа — раздел 10). На проде схема приводится к `schema.hcl`
> командой `atlas schema apply` (обёртка `deploy/atlas-schema.sh`).

> **Состояние на main:** каталог `migrations/` удалён 04.12.2026 — после того, как
> прод дошёл до ревизии `009` (`data_migration`). История DDL `001`–`009` остаётся
> в git; новых файлов там больше нет: схема меняется в `schema.hcl`, данные —
> файлами `data/*.sql`. Ниже сохранён разбор исходных `001`–`003` и последующих
> шагов (`004` паспорт партитуры, `005` поля запуска, `006` оплата, `007`/`008`
> `account_identity`, `009` учёт data-миграций).

## 1. Общее

- PostgreSQL 19 (и на локальной машине, и на сервере; проверено на 19.0), одна база на весь продукт; единственная схема
  приложения — `public` (проверяется при выкладке, `deploy/runtime-check.sh:12-13`).
- Пользователи входят через dieza.net, Telegram, Apple (и почту); в базе хранится
  локальный профиль `account` и ключи входа `account_identity` — пара
  `(provider, subject)`, уникальная для каждого способа входа. `account.dieza_uid`
  остаётся ключом единого входа dieza.net и равен NULL для остальных провайдеров.
  Миграция `008` перенесла существующие аккаунты в `provider='telegram'` (решение
  владельца: регистрация была через Telegram) и очистила `dieza_uid`; чтение
  `account.dieza_uid` в запросах оборачивается в `coalesce(..., 0)`, чтобы NULL не
  терялся в Go-структуре (`int64`).
- Файлы (исходники, результаты, правки, модели) в базе **не хранятся** —
  только пути в `OMR_STORAGE_PATH`. Content-addressing: одинаковые исходники не
  дублируются (`score.source_sha256`).
- Соединения: пул `database/sql` (juice поверх pgx/stdlib), `MaxOpenConns=20`, `MaxIdleConns=2`
  (`go/internal/db/engine_juice.go`, `openJuice`).

## 2. Механика схемы (декларативный Atlas)

> **Решение от 04.12.2026:** схема `public` ведётся декларативно. Источник
> истины — `schema.hcl`; `schema.sql` — сгенерированный plain DDL (для `dbtest`,
> ревью и пустой БД). Каталог `migrations/` удалён после выкладки `009`; история
> DDL — в git. Самописный `deploy/migrate.sh`, ledger `omr_schema_migrations`,
> обёртки `deploy/atlas-migrate.sh` и `deploy/ci/migration-lint.sh` — исторические;
> в репозитории их больше нет.

Схема меняется правкой `schema.hcl`: на проде `atlas schema apply` сравнивает
целевую БД с файлом и приводит её к нему (в автовыкладке — `deploy/ci/ci-deploy.sh`,
вручную — `deploy/atlas-schema.sh`). Режимы обёртки:

| Команда | Что делает |
|---|---|
| `make schema-diff` | READ ONLY: `atlas schema diff` целевой БД с `schema.hcl`, печатает план |
| `make schema-apply` | `atlas schema apply`; нужен `OMR_ATLAS_TARGET=dev\|prod`, для `dev` — `OMR_ATLAS_TARGET_URL`, `OMR_ATLAS_AUTO_APPROVE=1` |
| `make schema-verify` | READ ONLY: `schema.sql` ≡ `schema.hcl` |
| `make schema-sql` | DDL из пустой БД по `schema.hcl` (нужен `OMR_ATLAS_EMPTY_URL`) |
| `make data-apply` | применяет `data/*.sql` (нужен `OMR_DATABASE_URL`) |
| `make psql` / `make sql f=…` | произвольный SQL: интерактивный `psql`, `make psql q="select 1"` или файл |

Параметры: `OMR_ATLAS_DATABASE_URL` — целевая БД, `OMR_ATLAS_DEV_URL` — пустая
БД той же major-версии для нормализации (Atlas пишет туда только временные
объекты). Всегда передаётся `--exclude atlas_schema_revisions`, иначе Atlas
предложил бы удалить старый реестр ревизий.

Важно:

- Реестр `atlas_schema_revisions` заморожен: `schema apply` его не обновляет,
  `migrate apply` на проде больше не используется. Смешивать оба режима на
  одной БД нельзя.
- Разрушающие операции (`DROP TABLE/COLUMN`, `RENAME`, смена типа,
  `SET NOT NULL`, `TRUNCATE`, `DELETE FROM`) блокирует
  `deploy/ci/schema-lint.sh`: CI читает план `schema diff` до применения схемы.
  Исключение — непустой `deploy/atlas/ALLOW_DESTRUCTIVE` с причиной в первой
  строке, добавленный в том же изменении.
- Откат кода схему не откатывает: изменения обязаны быть обратно совместимыми
  (expand/contract).
- `schema apply` не умеет `CREATE INDEX CONCURRENTLY`: большие индексы
  создаются вручную в окно низкой нагрузки, затем `schema apply` видит готовый
  индекс.
- Правки данных декларативно не выражаются: `data/NNN_name.sql` + строка в
  `data_migration` (`deploy/ci/data-migrate.sh`), файл применяется один раз, в
  одной транзакции с записью; повторная сумма контролируется.
- Каталог `migrations/` и `atlas.sum` удалены 04.12.2026 после выкладки `009`:
  история DDL — в git, реестр на проде остался на версии `009`, `schema apply`
  его не трогает. Восстанавливать каталог не нужно.
- Произвольные запросы: `make psql` (интерактивно), `make psql q="select 1"`,
  `make sql f=query.sql` — обёртка `deploy/psql.sh`, URL из `OMR_DATABASE_URL`.
  На проде: `sh /opt/dieza-omr/deploy/psql.sh -c "…"` под `ubuntu` либо
  `sudo -u postgres /usr/lib/postgresql/19/bin/psql -p 5433 -d dieza_omr`.
- `release.sh` (аварийный путь) доставляет `schema.hcl`, `schema.sql`, `data/`,
  `atlas.hcl` и `atlas-schema.sh`; бинарь `atlas` на сервере —
  `/opt/dieza-omr/bin/atlas`.

## 3. DDL по файлам (исторические, удалены из репозитория)

> Раздел сохранён как описание эволюции схемы; сами файлы удалены 04.12.2026,
> их содержимое — в git-истории (`git log -- migrations/001_initial.sql`).

### 3.1. `001_initial.sql` — ядро

**Доступ и оплата**

| Таблица | Назначение | Ключевое |
|---|---|---|
| `account` | локальный аккаунт | `id bigserial`, `dieza_uid bigint UNIQUE NULL` (NULL для Apple/Telegram/почты), `display_name`, `is_admin`, `created_at`, `deleted_at` |
| `account_identity` | ключ входа по провайдеру (007) | `provider` (`dieza`/`telegram`/`apple`/`email`), `subject` (dieza/telegram — десятичный id, apple — `sub`, email — адрес), `email` + `email_verified` для склейки по подтверждённой почте, `last_login`; `PRIMARY KEY(provider, subject)`, `UNIQUE(account_id, provider)` |
| `entitlement` | любое право на распознавание | `source in (stripe,appstore,grant,promo)`, `external_id`, `valid_from/valid_until`, `UNIQUE(source, external_id, account_id)` |
| `promo_code` | промокод | `code` PK, `days`, `max_uses NULL=без лимита`, `used`, `active` |
| `api_token` | токены приложений | `token_hash bytea` PK, `account_id`, `last_used` |

**Обучение** (создано раньше `run`, т.к. на `model_set` есть FK):

`piece` (произведение, `doc_type`, `origin`, `license`, `truth_level in
gold|silver|pseudo|none`, `split in train|val|test`), `sample` (`piece_id`,
`kind`, `image_path`, `truth jsonb`, `render jsonb`, `sha256 UNIQUE`),
`dataset` (`name, version UNIQUE`, `manifest_sha256`, `n_samples`),
`model` (`name, version UNIQUE`, `file_path`, `sha256`, `git_commit`,
`dataset_id`, `config jsonb`, `status in candidate|production|retired`),
`model_set` (`models bigint[]`, `deployed_at`), `eval_result`
(`model_set_id`, `benchmark`, `metric`, `value`, `n`; PK по трём первым).

**Проекты и распознавание**

| Таблица | Назначение | Ключевое |
|---|---|---|
| `score` | загруженная партитура | `id uuid DEFAULT gen_random_uuid()`, `account_id`, `source_path`, `source_sha256`, `page_count`, `train_consent`, `deleted_at` (soft delete) |
| `run` | один запуск | `status in (queued,running,confirm,done,error,canceled)`, `pages int[]`, `engine_version`, `model_set_id`, `passport/passport_confirmed jsonb`, `progress`, `error`, `locked_by/locked_at` (очередь), `queued_at/started_at/finished_at` |
| `run_page` | постраничная статистика | PK `(run_id, page)`, `status`, `measures`, `bad_measures`, `notes`, `seconds`, `warnings jsonb` |
| `export` | готовый файл | `run_id`, `kind`, `path`, `sha256` |
| `correction` | правка пользователя (задумано как обучающие данные) | `run_id`, `account_id`, координаты, `before/after jsonb` |

**Журнал:** `audit_log` (`account_id`, `action`, `target_type`, `target_id`,
`details jsonb`, `created_at`).

Индексы, задающие поведение:

- `run_queue ON run (queued_at) WHERE status = 'queued'` — под
  `SELECT ... FOR UPDATE SKIP LOCKED` (`db.DequeueRun`);
- `run (score_id, id DESC)` — «последний запуск скора»;
- `entitlement (account_id, valid_until)` — проверка доступа;
- `score (account_id, created_at DESC)`, `score (source_sha256)` — список и
  дедупликация;
- `piece (doc_type, split)`, `piece (truth_level)`, `sample (piece_id)`,
  `sample (kind)`, `model (status)`, `export (run_id)`,
  `correction (run_id, account_id)`, `audit_log (account_id, created_at DESC)`,
  `audit_log (action)`.

### 3.2. `002_support_promo.sql`

- `support_message(id, contact, message, created_at)` — форма `/api/support`
  (`db.AddSupportMessage`).
- `promo_redemption(code, account_id, at; PK (code, account_id))` — защита от
  повторного использования кода одним аккаунтом (`db.RedeemPromo`).

### 3.3. `003_edit_table.sql`

- `edit(id text PK, run_id, source, source_sha256, sha256, path, change,
  note_id, pitch, number, created_at, finished_at)` — редакции результата:
  каждая правка высоты создаёт новый MusicXML и новую строку; `number`
  присваивается под `SELECT ... FOR NO KEY UPDATE` по `run`
  (`api/edits.go:285-308`). `source` — идентификатор исходной редакции
  (`export:N`, `edit:<id>`, `saved`).
- `saved_result(score_id uuid PK, export_id, saved_at, finished_at)` — выбор
  пользователя «этот результат сохранить»; PK по счёту, значит один сохранённый
  результат на партитуру.

## 4. Соответствие таблиц коду

| Таблица | Кто использует | Статус |
|---|---|---|
| `account` | `db.GetAccountBy*`, `CreateAccount`, `SetAdmin`; `sso.go`; `admin.go`; `billing.go` | используется |
| `account_identity` | `db.GetAccountByIdentity`, `CreateAccountWithIdentity`; `service.AccountByIdentity`; вход dieza/telegram/apple (P0-2) | используется |
| `entitlement` | `db.Entitled`, `RedeemPromo`, `admin.go`, `billing.go` | используется |
| `promo_code` | `db.RedeemPromo`, `admin.go` | используется |
| `promo_redemption` | `db.RedeemPromo` | используется |
| `support_message` | `db.AddSupportMessage` | используется |
| `api_token` | `verifyToken` (`auth.go:86`) — только SELECT | читается; **никто не пишет** |
| `score` | `upload.go`, `runs.go`, `edits.go`, `download.go` | используется |
| `run` | `db.EnqueueRun/DequeueRun/CompleteRun`, `runs.go`, `edits.go` | используется |
| `run_page` | `worker.savePageStatus` | используется (`bad_measures` всегда 0) |
| `export` | worker, `download.go`, `runs.go`, `nometer.go` | используется |
| `edit` | `edits.go`, `runs.go` | используется |
| `saved_result` | `runs.go` (save/delete/list/review) | используется |
| `audit_log` | `upload.go` (`upload`) | пишется в одном месте |
| `correction` | — | **не используется** |
| `piece` | — | **не используется** |
| `sample` | — | **не используется** |
| `dataset` | — | **не используется** |
| `model` | — | **не используется** |
| `model_set` | только FK `run.model_set_id` (никто не заполняет) | **не используется** |
| `eval_result` | — | **не используется** |
| `stripe_subscription` | `billing.go` | миграция `006_billing.sql` |
| `appstore_receipt` | `billing.go` | миграция `006_billing.sql` |
| `data_migration` | `deploy/ci/data-migrate.sh`, `make data-apply` | учёт одноразовых data-миграций (`data/*.sql`) |
| `atlas_schema_revisions.atlas_schema_revisions` | заморожен на версии `009` | исторический реестр Atlas; `schema apply` его не обновляет |

## 5. Реальные переходы статусов `run`

```
queued ──DequeueRun──► running ──worker──► done
  │                        │                error
  │                        └──cancel/start/delete──► canceled
  └──cancel──► canceled
```

- `confirm` объявлен в CHECK, читается API/UI, но **ни один код его не
  выставляет** — этап «паспорт» не реализован (см. [trouble.md](trouble.md), P1-4).
- `error` и `canceled` допускают повторную постановку: `handleRecognize` ставит
  новый `run`, старые незавершённые переводит в `canceled`
  (`api/runs.go:279-283`); `handleResume` возвращает `error/canceled` в `queued`
  без нового `run` (`api/edits.go:25-70`).
- Reclaim зависших `running` отсутствует: `locked_at` нигде не проверяется
  (см. [trouble.md](trouble.md), P0-5).

## 6. Расхождения схемы и кода (критично)

Код обращается к объектам, которых нет в `schema.hcl`/`schema.sql`:

| Объект | Где используется | Последствие |
|---|---|---|
| `account.email` | поиск пользователя в админке (`db.SearchAccounts`) | в `account` колонки нет; почта хранится в `account_identity.email` (007). Поиск в админке идёт по `dieza_uid` и имени; раньше запрос по почте падал, а страница админки при поиске паниковала |

Одновременно `make schema-diff` сверяет фактическую БД с `schema.hcl` и
сообщит о расхождении; код, обращающийся к объектам вне `schema.hcl`, проверкой
не обнаруживается: расхождение проявляется на чистой базе (или при чтении кода).
Пока такие объекты не описаны в `schema.hcl`/`schema.sql`, окружение не
воспроизводимо.

Добавлять пропущенное нужно правкой `schema.hcl` и `schema.sql` (и, при
необходимости, data-миграцией), а не ручным SQL в БД.

## 7. Как изменить схему

1. Правка `schema.hcl` — таблицы, колонки, ограничения, индексы, комментарии.
2. Обновить `schema.sql` тем же DDL (`OMR_ATLAS_EMPTY_URL=<пустая БД> make
   schema-sql` показывает расхождение; перенести DDL вручную) и проверить
   `make schema-verify` (`schema.sql` ≡ `schema.hcl`).
3. Каталог `migrations/` удалён: сверять больше нечего. Аудит истории — `git log`
   по удалённым файлам; текущее состояние описывают только `schema.hcl` и
   `schema.sql`.
4. Применить на dev-БД: `OMR_ATLAS_TARGET=dev OMR_ATLAS_TARGET_URL=<URL>
   make schema-apply`, затем `make schema-diff` (должно быть no-op).
5. На проде схему применяет автовыкладка (`schema diff` → `schema-lint` →
   `schema apply` → `data-migrate.sh`); вручную — `deploy/prod-deploy.sh
   --migrated` (аварийный путь) или `OMR_ATLAS_TARGET=prod make schema-apply`.
6. Правки данных — отдельный файл `data/NNN_name.sql`; он применяется один раз,
   в одной транзакции с записью в `data_migration`.

## 8. Диагностические запросы

- Очередь и зависшие задачи:
  - `SELECT id, status, locked_by, locked_at, queued_at, started_at FROM run
    WHERE status IN ('queued','running') ORDER BY queued_at;`
- Дрейф: `make schema-diff` (с `OMR_ATLAS_DEV_URL`) — всегда предпочтительнее ручного SQL.
- Хранилище vs база: `SELECT id, source_path FROM score WHERE deleted_at IS NULL;`
  — сверять с содержимым `OMR_STORAGE_PATH/sources`.
- Права: `SELECT a.id, a.dieza_uid, e.source, e.valid_until FROM account a
  LEFT JOIN entitlement e ON e.account_id = a.id ORDER BY a.id;`

## 9. Облачный хостинг PostgreSQL: Neon

Доступ (идентификаторы проекта, не секреты):

| Параметр | Значение |
|---|---|
| Организация (`--org-id`) | `org-red-sunset-84551132` |
| Проект (`--project-id`) | `muddy-shadow-41686474` |
| Ветка (`--branch`) | `production` |
| Сервис (`--services`) | `postgres` |

### 9.1. Подготовка (Neon CLI, Node)

Репозиторий — Go-проект: `package.json`, `neon.ts` и `npm run build` здесь
отсутствуют, поэтому шаги ниже — про подготовку облачной БД, а не про сборку
приложения.

1. `npm i -g neon@latest` (при проблемах — `npx neon@latest` вместо `neon`).
   Если команда открывает браузерную авторизацию — завершить её в браузере;
   при таймауте выполнить `neon login` и повторить.
2. В корне репозитория:
   `neon init -y --org-id org-red-sunset-84551132 --project-id muddy-shadow-41686474 --branch production --services postgres`
   — создаст `neon.ts` (описание сервисов).
3. `neon deploy` — создаёт сервисы в ветке `production` и выгружает их переменные
   окружения в `.env.local` (или `.env`, если файл уже есть).
4. Из выгруженного файла нужна **одна** переменная — строка подключения
   PostgreSQL. Приложению она передаётся как `OMR_DATABASE_URL` (единственная
   переменная БД, которую читает `go/internal/config/config.go:21`); всё
   остальное приложение берёт из конфига/`env`.

### 9.2. Подключение Go-приложения

- Драйвер уже есть — juice поверх `jackc/pgx/v5/stdlib`
  (`go/internal/db/engine_juice.go`, `openJuice`), менять код не требуется: достаточно
  `OMR_DATABASE_URL`.
- Строка подключения должна содержать `sslmode=require` (Neon без TLS не
  принимает соединения).
- Если используется pooled endpoint (хост содержит `-pooler`; PgBouncer в режиме
  transaction), pgx с серверными prepared statements может падать на
  `prepared statement already exists`: добавьте параметр
  `default_query_exec_mode=simple_protocol` к строке подключения либо
  подключайтесь к прямому (не pooled) endpoint. Проверить на конкретном
  инстансе перед выкладкой.
- Секреты не коммитить: строка подключения хранится только в `ROOT/.env` на
  сервере (права `0600`, `deploy/release.sh:32-33`) и в локальном `.env`
  (он в `.gitignore`).

### 9.3. Применение схемы и проверка

1. `OMR_ATLAS_DATABASE_URL=<строка> OMR_ATLAS_DEV_URL=<пустая dev-БД>
   make schema-diff` — на пустой базе покажет весь DDL из `schema.hcl`.
2. `OMR_ATLAS_TARGET=prod make schema-apply` (или автовыкладка) — приведёт базу
   к `schema.hcl`.
3. `make schema-diff` — должно быть `Schemas are synced`.
4. Проверка приложением:
   - `make test` (unit, без БД) и `make check` (нужен
     `OMR_TEST_DATABASE_URL` — используйте отдельную тестовую базу Neon, не
     `production`);
   - либо `go build ./... && go vet ./...`, затем запуск `bin/api`/`bin/worker`
     с `OMR_DATABASE_URL`.

### 9.4. Ограничения и риски

- `neon init` создаёт `neon.ts` — Node-артефакт в Go-репозитории; решите,
  коммитить ли его (сейчас его нет в проекте).
- Neon — внешний хостинг БД: ветка `production` в Neon **не** означает, что
  приложение уже на неё переключено. Текущий код и миграции проверены против
  локального PostgreSQL; факт работы на Neon не подтверждён.
- Расхождения схемы (P0-1 в [trouble.md](trouble.md)) нужно закрыть миграцией
  `004` **до** первого развёртывания на чистой базе Neon — иначе `/billing` и
  админка упадут.
- Лимиты и стоимость (compute, storage, branches) определяются тарифом Neon;
  перед созданием ресурсов нужно подтверждение владельца проекта.

## 10. Слой доступа к данным (juice)

Весь SQL живёт в `go/internal/db/queries/mappers/*.xml`; методы репозитория (`go/internal/db/*.go`) только
вызывают statement'ы по id. Хендлеры и воркер к SQL и к `pgx` не обращаются: HTTP-слой вызывает сервисы
`go/internal/service`, сервисы — репозиторий.

- **Движок.** `github.com/go-juicedev/juice` v1.27.2 (XML-мапперы в стиле MyBatis) поверх `database/sql`
  с драйвером `pgx/v5/stdlib`; транслятор PostgreSQL регистрируется под именем `pgx` в `engine_juice.go`.
  Конфиг — `queries/config.xml` (embed вместе с мапперами), строка подключения подставляется в память при
  открытии движка, в файлах репозитория секрета нет. Сторонних зависимостей у juice нет.
- **Мапперы.** Один файл на смысловой модуль: `account`, `access`, `billing`, `scores`, `runs`, `edits`,
  `dataset` (включает `audit_log`). В файле — только SQL и теги разметки (`<if>`, `<choose>`, `<foreach>`).
  Списки колонок пишутся в каждом запросе явно (без `<sql>`/`<include>`); `SELECT`/`FROM`/`WHERE` — с новой
  строки; символ `<` в сравнениях экранируется как `&lt;`.
- **Параметры.** Только `#{name}` (bind, превращается в `$n`). `${...}` допустим лишь для значений, которые
  не приходят извне программы; внешний ввод — только `#{}`.
- **Типы PostgreSQL.** `int4[]` передаётся строкой `IntArray(p).Literal()` с кастом `#{p}::int4[]`; `jsonb` —
  JSON-строкой с `#{p}::jsonb`; `bytea` — hex через `decode(#{p}, 'hex')`. Читаются типами `db.IntArray`,
  `db.Bytea`, `db.JSONText` (sql.Scanner); `uuid` — в `string`, `timestamptz` — в `time.Time`.
- **Сканирование.** Теги `column:"..."`; промах имени колонки не считается ошибкой (поле остаётся нулевым),
  поэтому каждый новый запрос покрывается тестом на заполнение полей.
- **Не найдено.** `db.ErrNotFound` — это `sql.ErrNoRows`: juice возвращает её, когда строк нет. Некорректный
  UUID в ключе (SQLSTATE 22P02) нормализуется middleware `notFoundNormalizer` (чтение → `sql.ErrNoRows`,
  запись → 0 строк), а не превращается в 500. Сервисы переводят `db.ErrNotFound` в `service.ErrNotFound`;
  хендлеры проверяют только доменные ошибки (`service.ErrNotFound`, `ErrForbidden`, `ErrConflict`, `ErrInvalid`).
- **Транзакции.** `db.InTx(ctx, func(tx *db.Tx) error)` на `juice.TxManager`: Commit при `nil`, иначе Rollback
  (в том числе при панике). Внутри `Tx` — те же `juice.QueryContext`/`ExecContext`.
- **RowsAffected.** `juice.ExecContext(...).RowsAffected()`; `ON CONFLICT DO NOTHING` → 0. Методы, где 0 строк
  означает «нет записи» (`PatchScore`, `DeleteScore`, `ResumeRun`, `SaveLatestResult`), возвращают `ErrNotFound`.
- **Сервисы.** `go/internal/service` по доменам: `account.go`, `scores.go`, `runs.go`, `edits.go`,
  `billing.go`, `admin.go`, `dataset.go`. Сценарии («найти или создать», права, оркестрация) — здесь;
  репозиторий остаётся источником данных.
- **Миграции.** DDL — только Atlas; в Go DDL нет. Тестовая одноразовая схема (`internal/dbtest`) применяет
  `schema.sql` напрямую, минуя Atlas, — осознанное исключение для disposable-схемы.
- **Тесты.** `OMR_TEST_DATABASE_URL` указывает на `dieza_omr_test`; без неё интеграционные тесты честно
  пропускаются. Хелперы — `internal/dbtest` (`Open`, `OpenDSN`, `Account`, `Score`); для фикстур используется
  raw-путь `db.Query`/`db.Scalar`/`db.Exec` (он не участвует в продуктовых запросах).
