# PostgreSQL — инструкции для Dieza OMR

Действуют для SQL в `migrations/`. Go-доступ к БД находится в `go/internal/db/`; общий поток данных описан в [архитектуре](../docs/ARCHITECTURE.md), процедура выпуска — в [runbook](../docs/release-readiness.md).

## Изменение схемы

- Не править уже применённый SQL-файл: добавлять новую миграцию с очередным номером. Не удалять таблицы или пользовательские данные без явного согласия владельца.
- Миграции и замена бинарников — отдельные действия. Для чтения состояния использовать `make migrate mode=status` или `mode=check` с проверенной целевой БД; `mode=apply` меняет схему.
- Схема ведётся через Atlas (`atlas.hcl`, `migrations/atlas.sum`, обёртка `deploy/atlas-migrate.sh`). Новый DDL — только новым файлом `NNN_name.sql` и `make migration name=NNN_name` (пересчитывает `atlas.sum`); правка применённого файла запрещена. `atlas migrate lint` в бесплатной версии недоступен (нужен Atlas Pro) — вместо него `make migrate mode=check`.
- Для существующей БД без реестра Atlas (`atlas_schema_revisions`) сначала сверить резервную копию и фактическую схему с пустой БД той же major-версии PostgreSQL. `baseline` фиксирует подтверждённое состояние, а не исправляет расхождения.

## Проверка

- Для изменений миграций запускать `sh tests/migrate.sh` и PostgreSQL-интеграцию через `OMR_TEST_DATABASE_URL=<URL отдельной test-БД> make check`.
- Проверять определения таблиц, ограничения, индексы, права и совместимость кода в `go/internal/db/`. Секреты и URL production БД не печатать в логах и не помещать в Git.
