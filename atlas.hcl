# Atlas: декларативная схема OMR (docs/DATABASE.md, раздел 2).
# Источник истины — schema.hcl; schema.sql — тот же DDL для dbtest и ревью.
# Каталога migrations/ больше нет: прод на ревизии 009, дальше — только schema apply.
# Секреты и адреса — только в окружении:
#   OMR_ATLAS_DATABASE_URL — целевая БД, OMR_ATLAS_DEV_URL — пустая dev-БД для schema apply/diff.
# Обёртка deploy/atlas-schema.sh передаёт --url/--to/--dev-url явно; env-блоки ниже
# оставлены для запуска atlas CLI напрямую.

env "local" {
  url = getenv("OMR_ATLAS_DATABASE_URL")
  dev = getenv("OMR_ATLAS_DEV_URL")
}

env "prod" {
  url = getenv("OMR_ATLAS_DATABASE_URL")
  dev = getenv("OMR_ATLAS_DEV_URL")
}
