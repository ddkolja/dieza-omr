-- 009: учёт одноразовых data-миграций (data/*.sql, deploy/ci/data-migrate.sh).
-- Последняя версионированная миграция: дальше схема ведётся декларативно через schema.hcl,
-- а правки данных — файлами data/NNN_*.sql с записью в этой таблице.
CREATE TABLE data_migration (
  name       text        NOT NULL,
  checksum   text        NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT data_migration_pkey PRIMARY KEY (name)
);
COMMENT ON TABLE data_migration IS 'Одноразовые data-миграции: data/*.sql, применяются deploy/ci/data-migrate.sh';
