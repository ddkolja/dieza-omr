# Декларативные миграции Atlas (OMR)

`schema.hcl` — единственный источник истины для схемы `public`. `schema.sql` — тот же DDL
в виде plain SQL для `dbtest` и ревью. Цепочка `migrations/001-009` заморожена: новые DDL
в неё не добавляются.

## Каждый день

```sh
make schema-diff     # что изменится на целевой БД (только чтение)
make schema-verify   # schema.sql == schema.hcl
```

## Новая таблица или колонка

1. Правится `schema.hcl`.
2. `make schema-sql` печатает DDL из пустой БД по `schema.hcl`; по нему обновляется
   `schema.sql` (вручную).
3. `make schema-verify` — `schema.sql` и `schema.hcl` совпадают. Цепочка `migrations/`
   для сверки не используется (`OMR_ATLAS_VERIFY_MIGRATIONS=1` — только аудит истории).
4. `make schema-apply` на dev-БД; на прод — только через автовыкладку.

## Data-миграции

`data/NNN_name.sql` — backfill и правки данных. Применяются `deploy/ci/data-migrate.sh`
один раз, учёт — таблица `data_migration`. Уже применённый файл не редактируется.

## Разрушающие изменения

`schema apply` на проде запускается только после `schema-lint`. `DROP TABLE/COLUMN`, `RENAME`,
смена типа, `SET NOT NULL`, `TRUNCATE`, `DELETE FROM` блокируются, если в изменении нет
`deploy/atlas/ALLOW_DESTRUCTIVE` с причиной. Откат кода не откатывает схему: сначала
expand/contract, затем удаление отдельной выкладкой.

## Ограничения

- `atlas_schema_revisions` больше не обновляется; `migrate apply` на проде не используется.
- Нужна пустая dev-БД (`OMR_ATLAS_DEV_URL`) для нормализации.
- `CREATE INDEX` может блокировать таблицу; большие индексы создаются вручную `CONCURRENTLY`.
