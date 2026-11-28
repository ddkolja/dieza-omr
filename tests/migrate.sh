#!/bin/sh
# Integration: Atlas migrations on an isolated disposable PostgreSQL cluster, Unix socket only.
# Covers: fresh apply, repeat apply (no-op), data kept, baseline for existing databases,
# refusal without baseline, drift detection. Requires atlas, initdb, pg_ctl, psql in PATH.
set -eu
cd "$(dirname "$0")/.."
export LC_ALL=C
command -v atlas >/dev/null || { echo 'atlas CLI not found (brew install ariga/tap/atlas)' >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/pg.XXXXXX")
trap 'pg_ctl -D "$tmp/db" -m immediate stop >/dev/null 2>&1 || :; rm -rf "$tmp"' EXIT
initdb -A trust --no-locale -E UTF8 -D "$tmp/db" > "$tmp/init.log"
pg_ctl -D "$tmp/db" -o "-c listen_addresses='' -k $tmp -p 55432" -l "$tmp/pg.log" -w start || { cat "$tmp/pg.log" >&2; exit 1; }
export PGHOST="$tmp" PGPORT=55432
for d in fresh legacy prodlike dev; do createdb "$d"; done
user=$(id -un)
url() { printf 'postgres://%s@:55432/%s?host=%s&sslmode=disable' "$user" "$1" "$tmp"; }
export OMR_ATLAS_DEV_URL=$(url dev)
target() { export OMR_ATLAS_DATABASE_URL=$(url "$1"); OMR_DATABASE_URL=$1; }
query() { psql -XAt -v ON_ERROR_STOP=1 -d "$OMR_DATABASE_URL" "$@"; }
reject() { if "$@" >/dev/null 2>&1; then printf 'unexpected success: %s\n' "$*" >&2; exit 1; fi; }
manual() { for f in "$@"; do query -f "migrations/$f.sql" >/dev/null; done; }

# Без режима и без URL — отказ.
unset OMR_ATLAS_DATABASE_URL
reject make migrate mode=status
target fresh
reject make migrate
reject make migrate mode=baseline through=abc

# Чистая база: apply, повторный apply, данные, check.
make migrate mode=status | grep -q 'PENDING'
make migrate mode=apply >/dev/null
query -c "insert into account(dieza_uid,display_name) values (10001,'keep me')"
make migrate mode=apply | grep -q 'No migration files to execute'
make migrate mode=status | grep -q 'Migration Status: OK'
make migrate mode=check | grep -q 'Schema matches'
[ "$(query -c 'select count(*) from information_schema.columns where table_name=$$run$$ and column_name=$$engine$$')" = 1 ]
[ "$(query -c 'select display_name from account where dieza_uid=10001')" = 'keep me' ]
# Дрейф схемы ловится проверкой.
query -c 'alter table edit rename column pitch to wrong_pitch'
reject make migrate mode=check

# Существующая база (001–003 применены вручную): без baseline отказ, с baseline 003 — доезжают 004–005.
target legacy
manual 001_initial 002_support_promo 003_edit_table
query -c "insert into account(dieza_uid,display_name) values (10002,'legacy user')"
reject make migrate mode=apply
[ "$(query -c "select to_regclass('public.score') is not null and not exists (select 1 from information_schema.columns where table_name='score' and column_name='composer')")" = t ]
make migrate mode=baseline through=003 >/dev/null
make migrate mode=check | grep -q 'Schema matches'
[ "$(query -c "select count(*) from information_schema.columns where table_name='score' and column_name in ('composer','lyricist','tempo')")" = 3 ]
[ "$(query -c 'select display_name from account where dieza_uid=10002')" = 'legacy user' ]

# База как на проде (001–005 вручную, без учёта): baseline 005 не выполняет DDL и не трогает данные.
target prodlike
manual 001_initial 002_support_promo 003_edit_table 004_score_passport 005_run_engine
query -c "insert into account(dieza_uid,display_name) values (10003,'prod user')"
reject make migrate mode=apply
make migrate mode=baseline through=005 >/dev/null
make migrate mode=status | grep -q 'Migration Status: OK'
make migrate mode=check | grep -q 'Schema matches'
make migrate mode=apply | grep -q 'No migration files to execute'
[ "$(query -c 'select display_name from account where dieza_uid=10003')" = 'prod user' ]
printf '%s\n' 'migration tests passed'
