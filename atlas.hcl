# Atlas: версионированные миграции PostgreSQL (см. docs/MIGRATIONS-PLAN.md).
# Секреты и адреса — только в окружении:
#   OMR_ATLAS_DATABASE_URL — целевая БД, OMR_ATLAS_DEV_URL — пустая dev-БД для lint/diff.
# Файлы migrations/*.sql не переименовываются и после применения не правятся.

env "local" {
  url = getenv("OMR_ATLAS_DATABASE_URL")
  dev = getenv("OMR_ATLAS_DEV_URL")
  migration {
    dir = "file://migrations"
  }
}

env "prod" {
  url = getenv("OMR_ATLAS_DATABASE_URL")
  dev = getenv("OMR_ATLAS_DEV_URL")
  migration {
    dir = "file://migrations"
  }
}
