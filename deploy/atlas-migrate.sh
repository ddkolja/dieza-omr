#!/bin/sh
# Обёртка над Atlas CLI для миграций PostgreSQL (docs/MIGRATIONS-PLAN.md).
#   atlas-migrate.sh status            — состояние ревизий (ничего не меняет)
#   atlas-migrate.sh check             — статус OK без ожидающих файлов + (если задан
#                                        OMR_ATLAS_DEV_URL) схема БД совпадает с migrations/
#   atlas-migrate.sh apply             — применить недостающие миграции
#   atlas-migrate.sh baseline NNN      — зафиксировать «до NNN уже применено» без DDL
#                                        (для существующей БД после сверки схемы)
# Нужны: atlas в PATH и OMR_ATLAS_DATABASE_URL. OMR_ATLAS_ENV выбирает env из atlas.hcl (по умолчанию local).
# URL в вывод не попадают: любое postgres://… маскируется.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
mode=${1:-} version=${2:-}
case $mode:$version in
    status:|check:|apply:) ;;
    baseline:[0-9][0-9][0-9]) ;;
    *) fail 'usage: atlas-migrate.sh status|check|apply | atlas-migrate.sh baseline NNN (requires OMR_ATLAS_DATABASE_URL)' ;;
esac
: "${OMR_ATLAS_DATABASE_URL:?set the explicit target PostgreSQL connection}"
command -v atlas >/dev/null || fail 'atlas CLI not found in PATH'
# Каталог с atlas.hcl и migrations/: корень checkout или рядом со скриптом в staged release.
cd "$(dirname "$0")"
[ -f atlas.hcl ] || cd ..
[ -f atlas.hcl ] && [ -d migrations ] || fail 'atlas.hcl or migrations/ not found'
env=${OMR_ATLAS_ENV:-local}
mask() { sed 's#postgres://[^[:space:]"]*#<url>#g'; }
run() { out=$("$@" 2>&1) && rc=0 || rc=$?; printf '%s\n' "$out" | mask; return "$rc"; }
case $mode in
    status)
        run atlas migrate status --env "$env"
        ;;
    check)
        out=$(atlas migrate status --env "$env" 2>&1) || :
        printf '%s\n' "$out" | mask
        printf '%s\n' "$out" | grep -q '^Migration Status: OK' || fail 'check failed: migrations are not fully applied'
        if [ -n "${OMR_ATLAS_DEV_URL:-}" ]; then
            diff=$(atlas schema diff --from "$OMR_ATLAS_DATABASE_URL" --to file://migrations \
                --dev-url "$OMR_ATLAS_DEV_URL" --exclude atlas_schema_revisions 2>&1) || :
            printf '%s\n' "$diff" | grep -q '^Schemas are synced' \
                || { printf '%s\n' "$diff" | mask; fail 'check failed: database schema differs from migrations/'; }
            echo 'Schema matches migrations/.'
        fi
        ;;
    apply)
        run atlas migrate apply --env "$env"
        ;;
    baseline)
        ls migrations/"$version"_*.sql >/dev/null 2>&1 || fail "no migration file with version $version"
        run atlas migrate apply --env "$env" --baseline "$version"
        ;;
esac
