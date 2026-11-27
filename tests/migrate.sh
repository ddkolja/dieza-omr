#!/bin/sh
# Integration: isolated disposable PostgreSQL cluster, Unix socket only.
set -eu
cd "$(dirname "$0")/.."
export LC_ALL=C
tmp=$(mktemp -d "${TMPDIR:-/tmp}/pg.XXXXXX")
trap 'pg_ctl -D "$tmp/db" -m immediate stop >/dev/null 2>&1 || :; rm -rf "$tmp"' EXIT
initdb -A trust --no-locale -E UTF8 -D "$tmp/db" > "$tmp/init.log"
pg_ctl -D "$tmp/db" -o "-c listen_addresses='' -k $tmp -p 55432" -l "$tmp/pg.log" -w start || { cat "$tmp/pg.log" >&2; exit 1; }
export PGHOST="$tmp" PGPORT=55432
createdb fresh
createdb legacy
export OMR_DATABASE_URL=fresh
query() { psql -XAt -v ON_ERROR_STOP=1 -d "$OMR_DATABASE_URL" "$@"; }
reject() { if "$@"; then printf 'unexpected success: %s\n' "$*" >&2; exit 1; fi; }
reject make migrate
make migrate mode=status
[ "$(query -c "select to_regclass('public.omr_schema_migrations') is null")" = t ]
make migrate mode=apply
query -c "insert into account(dieza_uid,display_name) values (10001,'keep me')"
make migrate mode=apply
make migrate mode=check
[ "$(query -c 'select count(*) from omr_schema_migrations')" = 3 ]
[ "$(query -c 'select display_name from account where dieza_uid=10001')" = 'keep me' ]
query -c 'alter table edit rename column pitch to wrong_pitch'
reject make migrate mode=check
export OMR_DATABASE_URL=legacy
query -f migrations/001_initial.sql >/dev/null
query -c "insert into account(dieza_uid,display_name) values (10002,'legacy user')"
reject make migrate mode=apply
[ "$(query -c "select to_regclass('public.omr_schema_migrations') is null and to_regclass('public.support_message') is null")" = t ]
make migrate mode=baseline through=001
query -c 'create table promo_redemption (id int)'
reject make migrate mode=apply
[ "$(query -c "select count(*)=1 and to_regclass('public.support_message') is null from omr_schema_migrations")" = t ]
# Rename only a fixture table (not a user table); the migration must never touch it.
query -c 'alter table promo_redemption rename to unrelated_fixture'
# SQL error after successful 002 and partial 003 must roll back the whole batch.
query -c 'create index edit_run_id_idx on unrelated_fixture (id)'
reject make migrate mode=apply
[ "$(query -c "select count(*)=1 and to_regclass('public.support_message') is null and to_regclass('public.edit') is null from omr_schema_migrations")" = t ]
query -c 'alter index edit_run_id_idx rename to unrelated_fixture_idx'
make migrate mode=apply
make migrate mode=check
[ "$(query -c 'select display_name from account where dieza_uid=10002')" = 'legacy user' ]
printf '%s\n' 'migration tests passed'
