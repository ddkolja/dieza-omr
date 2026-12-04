# PostgreSQL — инструкции для Dieza OMR

Действуют для SQL в `migrations/`. Go-доступ к БД находится в `go/internal/db/`; общий поток данных описан в [архитектуре](../docs/ARCHITECTURE.md), схема и её изменение — в [DATABASE.md](../docs/DATABASE.md).

## Статус: история, не рабочий каталог

- `migrations/001–009` — **замороженная история**. Новые DDL сюда не добавляются: источник истины — корневой `schema.hcl`, затем `schema.sql`.
- `atlas.sum` соответствует цепочке `001–009`; пересчитывать его без причины нельзя.
- Ничего не удалять и не править в уже применённых файлах: реестр на проде заморожен на версии `009`.

## Как менять схему

- Правка `schema.hcl`, затем `schema.sql` (тот же DDL) и проверка `make schema-verify`.
- Применение — только `atlas schema apply` (`deploy/atlas-schema.sh`, `make schema-apply`), не ручной SQL.
- Разрушающие операции блокирует `deploy/ci/schema-lint.sh` (исключение — `deploy/atlas/ALLOW_DESTRUCTIVE` с причиной в первой строке).
- Правки данных — `data/NNN_name.sql` + `deploy/ci/data-migrate.sh`; правила — `docs/DATABASE.md`, раздел 2.
- Не удалять таблицы или пользовательские данные без явного согласия владельца.

## Проверка

- `make schema-verify` (`schema.sql` ≡ `schema.hcl`); `OMR_ATLAS_VERIFY_MIGRATIONS=1 make schema-verify` — аудит истории.
- `sh tests/migrate.sh` и PostgreSQL-интеграция через `OMR_TEST_DATABASE_URL=<URL отдельной test-БД> make check`.
- Проверять определения таблиц, ограничения, индексы, права и совместимость кода в `go/internal/db/`. Секреты и URL production БД не печатать в логах и не помещать в Git.
