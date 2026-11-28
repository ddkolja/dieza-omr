# Переход миграций БД на Atlas

> Решение принято 28.11.2026: схема PostgreSQL ведётся через **Atlas CLI**, а
> самописный `deploy/migrate.sh` выводится из эксплуатации. План ниже —
> единственный источник правды по этому переходу; факты о текущей схеме — в
> [DATABASE.md](DATABASE.md), проблемы — в [tarable.md](tarable.md).

## 1. Зачем

Сейчас миграции обслуживает собственный runner `deploy/migrate.sh` (psql-скрипт):
ledger `omr_schema_migrations`, manifest с sha256, fingerprint по таблицам. Он
работает, но:

- manifest знает только `001`–`003`, поэтому `004_score_passport.sql` и
  `005_run_engine.sql` не применяются вовсе (P0-8 в tarable.md);
- fingerprint считается по таблицам, а `004`/`005` меняют `score` и `run`,
  входящие в footprint `001`, — после их применения `mode=check` всегда падает
  на «drift»;
- нет declarative-режима: чтобы получить diff между кодом и схемой, нужно
  вручную писать ALTER;
- нет lint-проверок (деструктивные изменения, блокировки, отсутствие
  `CONCURRENTLY`).

Atlas даёт версионированные миграции + `atlas migrate diff` из модели, `lint`,
`hash`, `apply` и корректный `baseline` для уже существующих баз.

## 2. Что переносим

| Сейчас | После Atlas |
|---|---|
| `deploy/migrate.sh` (status/check/apply/baseline) | `atlas migrate status/apply/lint/hash` |
| `migrations/001…005.sql` | те же файлы + `atlas.sum` |
| ledger `omr_schema_migrations` | ledger `atlas_schema_revisions` |
| manifest с sha256 в скрипте | `atlas.sum` (контрольные суммы всего каталога) |
| `make migrate mode=…` | `make migrate` обёртка над Atlas (совместимый интерфейс) |
| `tests/migrate.sh` на psql | тот же сценарий на Atlas + проверка `baseline` |

## 3. Параметры подключения

Секреты — только в окружении, несекретные значения — в `config.yaml`.

`config.yaml` (некоммитящиеся значения не добавлять):

```yaml
OMR_ATLAS_DIALECT: postgres
OMR_ATLAS_SCHEMA: public
OMR_ATLAS_MIGRATIONS_DIR: migrations
OMR_ATLAS_DEV_DATABASE: dieza_omr_dev   # имя dev-БД для diff, не URL
```

`.env` / `.env.example` (секреты и адреса):

```
OMR_ATLAS_DATABASE_URL=postgres://user:***@host:5432/dieza_omr?sslmode=require
OMR_ATLAS_DEV_URL=postgres://user:***@localhost:5432/dieza_omr_dev?sslmode=disable
```

`atlas.hcl` в корне ссылается на эти переменные, поэтому один и тот же конфиг
работает и локально, и на сервере.

## 4. План работ

Фаза 0 — предусловия
- [x] Установить Atlas CLI (Windows: `winget install ariga.atlas`; macOS: `brew install ariga/tap/atlas`; Linux: официальный скрипт).
- [x] Создать dev-базу `dieza_omr_dev` на локальном PostgreSQL 18 (docker не обязателен).
- [ ] Убедиться, что на целевой базе известен фактический fingerprint схемы (`pg_dump --schema-only`) — это вход для baseline.

Фаза 1 — версионированный каталог
- [x] Добавить `atlas.hcl` (env `local` и `prod`, одинаковый `dir`, разные `url`).
- [x] Пропустить существующие `001`–`005` через `atlas migrate hash`, получить `atlas.sum`.
- [ ] ~~`atlas migrate lint`~~ недоступен в бесплатной версии Atlas (>= 0.38, только Pro); вместо него `make migrate mode=check` (ожидающие файлы + дрейф).
- [x] Переименований файлов не делать: имена остаются, меняется только учёт.

Фаза 2 — baseline существующих баз
- [x] Чистая база: `atlas migrate apply` с нуля, затем `atlas migrate status` — все ревизии applied.
- [ ] Существующая база (production и staging): `atlas migrate apply --baseline 005` после сверки `pg_dump`.
  Baseline фиксирует «до 005 уже применено», не выполняя DDL; данные не трогаются.
- [ ] Для баз, где `004`/`005` применялись вручную: сверить колонки `score.composer/lyricist/tempo` и `run.engine` и выбрать версию baseline по факту (`004` или `005`).

Фаза 3 — вывод самописного runner
- [x] `make migrate` превращается в обёртку: `status` → `atlas migrate status`, `apply` → `atlas migrate apply`, `check` → `status` + `lint`.
- [x] `deploy/migrate.sh` удаляется, `deploy/runtime-check.sh` переводится на `atlas migrate status`.
- [x] `tests/migrate.sh` переписывается на Atlas (одноразовый кластер тот же; проверять apply, повторный apply, baseline, отказ при дрейфе).
- [ ] `make migration name=NNN_foo` → `atlas migrate diff NNN_foo --dir file://migrations --to file://schema.sql --dev-url "$OMR_ATLAS_DEV_URL"` (либо ручной файл + `atlas migrate hash`).

Фаза 4 — документация и правила
- [ ] `docs/DATABASE.md`: раздел «Механика миграций» переписать на Atlas, старый ledger пометить историческим.
- [ ] `docs/release-readiness.md`: runbook выкладки — `atlas migrate apply` вместо `make migrate mode=apply`.
- [ ] `migrations/AGENTS.md`: правило «новый DDL — только через Atlas, правка применённого файла запрещена».
- [ ] `docs/tarable.md`: закрыть P0-8 ссылкой на этот план и коммит.

## 5. Риски и как их снимаем

- **Двойной ledger.** Если база уже под `omr_schema_migrations`, Atlas её не видит. Решение: `baseline` по фактическому состоянию + одноразовый скрипт сверки, старую таблицу оставить только для чтения, удалять отдельным решением.
- **Несовпадение схемы и файлов.** `004`/`005` не в manifest, но, возможно, применены руками на сервере. Решение: перед baseline снять `pg_dump --schema-only` и сравнить с пустой базой, созданной из `001`–`005`.
- **Деструктивные изменения.** `atlas migrate lint --latest 1` в CI (или перед выкладкой) обязателен; без него DROP пройдёт молча.
- **Windows-разработка.** Atlas CLI — один бинарник, docker не нужен: dev-база — локальный PostgreSQL. Пути в `atlas.hcl` — относительные.
- **Откат.** Пока `deploy/migrate.sh` не удалён (фаза 3), старая схема работы доступна; после удаления откат — из git-истории плюс `pg_dump`.

## 6. Критерии готовности

- `atlas migrate status` на чистой базе: applied 005, pending 0.
- `atlas migrate apply` идемпотентен (второй запуск — no-op).
- `atlas migrate lint` в гейте (`make check`) без ошибок.
- `Grep`-проверка: `deploy/migrate.sh` отсутствует, упоминаний `omr_schema_migrations` в коде нет.
- Тесты: `tests/migrate.sh` зелёный на одноразовом кластере; `go test ./...` не изменился.
