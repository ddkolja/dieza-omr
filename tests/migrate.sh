#!/bin/sh
# Integration: декларативная схема Atlas на одноразовом PostgreSQL.
# Проверяет: schema apply, повторный apply — no-op, данные сохраняются, дрейф ловится,
# schema-lint блокирует разрушающий план, data-migrate применяет файл ровно один раз.
# Нужны: atlas, initdb, pg_ctl, psql в PATH.
set -eu
cd "$(dirname "$0")/.."
export LC_ALL=C
command -v atlas >/dev/null || { echo 'atlas CLI not found (brew install ariga/tap/atlas)' >&2; exit 1; }
for t in initdb pg_ctl psql; do
    command -v "$t" >/dev/null || { echo "$t not found in PATH" >&2; exit 1; }
done
tmp=$(mktemp -d "${TMPDIR:-/tmp}/pg.XXXXXX")
cleanup() {
    pg_ctl -D "$tmp/db" -m immediate stop >/dev/null 2>&1 || :
    rm -f data/001_test.sql
    rm -rf "$tmp"
}
trap cleanup EXIT
initdb -A trust --no-locale -E UTF8 -D "$tmp/db" >"$tmp/init.log"
pg_ctl -D "$tmp/db" -o "-c listen_addresses='' -k $tmp -p 55432" -l "$tmp/pg.log" -w start \
    || { cat "$tmp/pg.log" >&2; exit 1; }
export PGHOST="$tmp" PGPORT=55432
for d in schema dev; do createdb "$d"; done
user=$(id -un)
url() { printf 'postgres://%s@:55432/%s?host=%s&sslmode=disable' "$user" "$1" "$tmp"; }
export OMR_ATLAS_DATABASE_URL=$(url schema)
export OMR_ATLAS_DEV_URL=$(url dev)
export OMR_ATLAS_TARGET_URL=$(url schema)
export OMR_ATLAS_TARGET=dev
export OMR_ATLAS_AUTO_APPROVE=1
query() { psql -XAt -v ON_ERROR_STOP=1 -d "$1" -c "$2"; }
reject() { if "$@" >/dev/null 2>&1; then printf 'unexpected success: %s\n' "$*" >&2; exit 1; fi; }

# Чистая БД: apply, повторный apply, схема и данные.
make schema-apply >/dev/null
query schema "insert into account(dieza_uid,display_name) values (10001,'keep me')"
make schema-apply >/dev/null                      # повторный apply — no-op
make schema-diff | grep -q '^Schemas are synced'
make schema-verify | grep -q 'matches schema.sql'
[ "$(query schema 'select display_name from account where dieza_uid=10001')" = 'keep me' ]

# Дрейф схемы виден в diff и блокируется schema-lint.
query schema 'alter table edit rename column pitch to wrong_pitch'
make schema-diff >"$tmp/plan.sql" || :
grep -q 'wrong_pitch' "$tmp/plan.sql"
reject deploy/ci/schema-lint.sh "$tmp/plan.sql"

# Data-миграция применяется один раз и учитывается в data_migration.
mkdir -p data
printf "INSERT INTO account(dieza_uid,display_name) VALUES (10002,'data');\n" >data/001_test.sql
OMR_DATABASE_URL=$(url schema) make data-apply | grep -q 'применён 001_test.sql'
OMR_DATABASE_URL=$(url schema) make data-apply >/dev/null
[ "$(query schema "select count(*) from data_migration where name='001_test.sql'")" = 1 ]
[ "$(query schema "select count(*) from account where dieza_uid=10002")" = 1 ]
# Тот же файл с другим содержимым — ошибка (повторно не применяется).
printf "INSERT INTO account(dieza_uid,display_name) VALUES (10003,'changed');\n" >data/001_test.sql
reject env OMR_DATABASE_URL=$(url schema) make data-apply
# Произвольные запросы: psql.sh работает по OMR_DATABASE_URL и отказывает без неё.
OMR_DATABASE_URL=$(url schema) sh deploy/psql.sh -Atc 'select 1' | grep -qx 1
reject env OMR_DATABASE_URL= sh deploy/psql.sh -c 'select 1'
printf '%s\n' 'schema tests passed'
