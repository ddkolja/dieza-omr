#!/bin/sh
# Произвольные SQL-запросы к базе OMR (отладка, разовые выборки).
#
#   deploy/psql.sh                      # интерактивный psql
#   deploy/psql.sh -c "select now()"    # одна команда
#   deploy/psql.sh -f ./query.sql       # файл
#
# Строка подключения — только из OMR_DATABASE_URL (postgres://user:pass@host:port/db).
# В вывод и логи она не печатается. На проде тот же скрипт работает под ubuntu:
#   OMR_DATABASE_URL=... sh /opt/dieza-omr/deploy/psql.sh -c "select 1"
# либо напрямую: sudo -u postgres /usr/lib/postgresql/19/bin/psql -p 5433 -d dieza_omr
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
psql_bin=${OMR_PSQL:-psql}
command -v "$psql_bin" >/dev/null 2>&1 || fail "psql not found (set OMR_PSQL to its path)"
url=${OMR_DATABASE_URL:?set OMR_DATABASE_URL before running}
case $url in
    postgres://*|postgresql://*) ;;
    *) fail 'OMR_DATABASE_URL must be a postgres:// URL' ;;
esac
exec "$psql_bin" -d "$url" -v ON_ERROR_STOP=1 "$@"
