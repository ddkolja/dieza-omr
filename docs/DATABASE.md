# База данных Dieza OMR: схема и миграции

> Вынесено из [ARCHITECTURE.md](ARCHITECTURE.md). Источник правды по DDL —
> файлы `migrations/*.sql`; код, который их использует, — `go/internal/db` и
> прямые запросы в `go/internal/api`. Файлы применяются только через
> `deploy/migrate.sh`.

> **Состояние на main:** файлов миграций пять — `001_initial.sql`,
> `002_support_promo.sql`, `003_edit_table.sql`, `004_score_passport.sql`,
> `005_run_engine.sql`. Ниже подробно разобраны `001`–`003` (это состояние
> исходной ветки); `004` добавила паспорт партитуры, `005` — поля запуска.
> Рекомендация «добавить `004_stripe_appstore.sql`» устарела: следующий
> свободный номер — `006`. Отдельная проблема: `deploy/migrate.sh` до сих пор
> перечисляет только `001`–`003`, поэтому `004`/`005` не применяются runner'ом
> и требуют согласованного обновления manifest (см. `migrations/AGENTS.md`).

## 1. Общее

- PostgreSQL (совместим с 16), одна база на весь продукт; единственная схема
  приложения — `public` (проверяется при выкладке, `deploy/runtime-check.sh:12-13`).
- Пользователи живут в едином входе dieza.net; здесь хранится только
  `account.dieza_uid` и локальный профиль.
- Файлы (исходники, результаты, правки, модели) в базе **не хранятся** —
  только пути в `OMR_STORAGE_PATH`. Content-addressing: одинаковые исходники не
  дублируются (`score.source_sha256`).
- Соединения: `pgxpool`, `MaxConns=20`, `MinConns=2` (`go/internal/db/db.go:22-25`).

## 2. Механика миграций (`deploy/migrate.sh`)

> **Решение от 28.11.2026: переходим на Atlas CLI.** План и параметры
> подключения — в [MIGRATIONS-PLAN.md](MIGRATIONS-PLAN.md). Раздел ниже
> описывает действующий до завершения перехода самописный runner.

Скрипт — единственный поддерживаемый способ менять схему. Режимы:

| Режим | Что делает |
|---|---|
| `status` | READ ONLY, печатает `applied` / `pending` / `untracked` по каждому файлу |
| `check` | READ ONLY, падает, если есть `pending`/`untracked` или дрейф (используется `make check` и `runtime-check.sh`) |
| `apply` | применяет отсутствующие миграции в транзакции (`pg_advisory_xact_lock`), записывает в ledger |
| `baseline 001\|002\|003` | помечает миграции как применённые **без выполнения** (для существующей базы) |

Ledger — таблица `public.omr_schema_migrations(filename, checksum, fingerprint,
recorded_at)`, создаётся самим скриптом, в файлах `migrations/` её нет.

Проверки, которые скрипт выполняет на каждом запуске:

1. **Manifest закрыт.** Исполняемый список файлов и их «отпечаток таблиц» зашит в
   скрипт (`migrate.sh:16-19`). Запись в ledger с незнакомым именем →
   `unrecognized migration in ledger`.
2. **Непрерывность.** Применение файла при наличии в ledger более позднего →
   `non-contiguous migration ledger`.
3. **Никаких «чужих» объектов.** Если таблицы из footprint уже существуют, а
   файл не отмечен в ledger → `refusing existing tables; review schema before
   explicit baseline` (защита от применения поверх ручных изменений).
4. **Checksum.** sha256 файла фиксируется при применении.
5. **Fingerprint схемы.** md5 от объединённого описания колонок, constraints и
   индексов всех таблиц файла (`pg_attribute`, `pg_constraint`, `pg_index`).
   Расхождение с записанным → `migration verification failed`. То есть
   ручная правка колонки/индекса в обход миграции ломает `check` и выкладку.
   Важно: fingerprint строится **только по таблицам из manifest** — посторонние
   таблицы и колонки в других таблицах он не видит и не отвергает.

Следствия, важные для разработки:

- Новая миграция — это **файл + правка manifest в `migrate.sh`** (иначе он не
  применится и будет отвергнут как неизвестный).
- `baseline` допускает только `001`, `002`, `003`; для новых наборов его надо
  расширять осознанно.
- `release.sh` доставляет каталог `migrations` в релиз, но исполняет только
  manifest — забыть внести файл в скрипт и «потерять» миграцию реально.

## 3. DDL по файлам

### 3.1. `001_initial.sql` — ядро

**Доступ и оплата**

| Таблица | Назначение | Ключевое |
|---|---|---|
| `account` | локальный аккаунт | `id bigserial`, `dieza_uid bigint UNIQUE NOT NULL`, `display_name`, `is_admin`, `created_at`, `deleted_at` |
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
| `stripe_subscription` | `billing.go` | **нет в миграциях** |
| `appstore_receipt` | `billing.go` | **нет в миграциях** |
| `omr_schema_migrations` | `deploy/migrate.sh` | создаётся скриптом |

## 5. Реальные переходы статусов `run`

```
queued ──DequeueRun──► running ──worker──► done
  │                        │                error
  │                        └──cancel/start/delete──► canceled
  └──cancel──► canceled
```

- `confirm` объявлен в CHECK, читается API/UI, но **ни один код его не
  выставляет** — этап «паспорт» не реализован (см. [tarable.md](tarable.md), P1-4).
- `error` и `canceled` допускают повторную постановку: `handleRecognize` ставит
  новый `run`, старые незавершённые переводит в `canceled`
  (`api/runs.go:279-283`); `handleResume` возвращает `error/canceled` в `queued`
  без нового `run` (`api/edits.go:25-70`).
- Reclaim зависших `running` отсутствует: `locked_at` нигде не проверяется
  (см. [tarable.md](tarable.md), P0-5).

## 6. Расхождения схемы и кода (критично)

Код обращается к объектам, которых нет в `migrations/*.sql`:

| Объект | Где используется | Последствие |
|---|---|---|
| `stripe_subscription(account_id PK, stripe_subscription_id, status, current_period_end, updated_at)` | `billing.go:143-151`, `157-170`, `202-204` | на чистой базе подписка Stripe не активируется; webhook отвечает 200, ошибки подавлены |
| `appstore_receipt(account_id, original_transaction_id)` | `billing.go:295-298`, `363-366` | покупки App Store не привязываются |
| `account.email` | `admin.go:71-74` (поиск пользователя) | админка не находит пользователей по почте (ошибка запроса не показывается) |

Одновременно `migrate.sh check` требует точного совпадения fingerprint с файлами,
но fingerprint считается **только по таблицам из manifest**, поэтому лишние
объекты проверкой не обнаруживаются: расхождение проявляется на чистой базе
(или при чтении кода), а не при `check`. Пока эти объекты не описаны отдельной
миграцией, окружение не воспроизводимо.

Рекомендация: добавить `004_stripe_appstore.sql` с идемпотентным
`CREATE TABLE IF NOT EXISTS` для трёх объектов, добавить файл в manifest
`migrate.sh` и в `runtime-check`; либо удалить соответствующий код до появления
миграций.

## 7. Как добавить миграцию

1. `make migration name=004_short_name` — создаёт `migrations/004_short_name.sql`.
2. Написать DDL вперёд-совместимо: `CREATE TABLE IF NOT EXISTS`, индексы
   `CREATE INDEX IF NOT EXISTS`; не удалять/не переименовывать существующее без
   отдельного плана (fingerprint ломается намеренно — это защита).
3. Добавить файл в manifest `deploy/migrate.sh:13-19`: sha256-переменную,
   аргумент `имя checksum 'таблица1,таблица2'` (полный footprint таблиц файла).
4. Расширить допустимые `baseline:N` в проверке режима, если нужен baseline для
   существующей базы.
5. Прогнать `sh deploy/migrate.sh status` на тестовой БД, затем `check`, затем
   `apply`; `check` на базе приложения — обязательный шаг перед выкладкой
   (`make check`).

## 8. Диагностические запросы

- Очередь и зависшие задачи:
  - `SELECT id, status, locked_by, locked_at, queued_at, started_at FROM run
    WHERE status IN ('queued','running') ORDER BY queued_at;`
- Дрейф: `sh deploy/migrate.sh check` (всегда предпочтительнее ручного SQL).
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

- Драйвер уже есть — `jackc/pgx/v5` через `pgxpool`
  (`go/internal/db/db.go:16-42`), менять код не требуется: достаточно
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

1. `OMR_DATABASE_URL=<строка> sh deploy/migrate.sh status` — на новой базе все
   три миграции будут `pending`.
2. `... apply` — применит `001`–`003` и создаст ledger `omr_schema_migrations`.
3. `... check` — должен пройти без `pending`/`untracked`.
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
- Расхождения схемы (P0-1 в [tarable.md](tarable.md)) нужно закрыть миграцией
  `004` **до** первого развёртывания на чистой базе Neon — иначе `/billing` и
  админка упадут.
- Лимиты и стоимость (compute, storage, branches) определяются тарифом Neon;
  перед созданием ресурсов нужно подтверждение владельца проекта.
