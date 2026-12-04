#!/bin/sh
# Обёртка Atlas для декларативной схемы OMR (docs/DATABASE.md).
#   atlas-schema.sh diff     — сравнить целевую БД с schema.hcl (только чтение)
#   atlas-schema.sh apply    — привести БД к schema.hcl (OMR_ATLAS_TARGET=dev|prod)
#   atlas-schema.sh verify   — schema.sql == schema.hcl == migrations/001-008
#   atlas-schema.sh sql      — вывести DDL из пустой БД по schema.hcl
#
# Нужны: atlas в PATH, OMR_ATLAS_DATABASE_URL, OMR_ATLAS_DEV_URL (пустая БД для нормализации).
# Для apply: OMR_ATLAS_TARGET=dev|prod; dev — OMR_ATLAS_TARGET_URL (отдельная БД),
# prod — OMR_ATLAS_DATABASE_URL. OMR_ATLAS_AUTO_APPROVE=1 убирает интерактивное подтверждение.
# URL в вывод не попадают.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
mode=${1:-}
case $mode in
    diff|apply|verify|sql) ;;
    *) fail 'usage: atlas-schema.sh diff|apply|verify|sql' ;;
esac
: "${OMR_ATLAS_DEV_URL:?set a disposable PostgreSQL dev database}"
case $mode in
    diff|apply) : "${OMR_ATLAS_DATABASE_URL:?set the target PostgreSQL connection}" ;;
    sql) : "${OMR_ATLAS_EMPTY_URL:?set an empty PostgreSQL database in OMR_ATLAS_EMPTY_URL}" ;;
esac
command -v atlas >/dev/null || fail 'atlas CLI not found in PATH'
root=${OMR_ATLAS_ROOT:-$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)}
# Atlas ждёт file://C:/... на Windows (MSYS pwd даёт /c/...); на Linux cygpath нет — путь как есть.
urlroot=$root
if command -v cygpath >/dev/null 2>&1; then
    case $root in /?/*) urlroot=$(cygpath -m "$root") ;; esac
fi
cd "$root"
[ -f atlas.hcl ] && [ -f schema.hcl ] && [ -f schema.sql ] || fail 'atlas.hcl, schema.hcl or schema.sql not found'
mask() { sed 's#postgres://[^[:space:]]*#<url>#g'; }
run() {
    out=$("$@" 2>&1) && rc=0 || rc=$?
    printf '%s\n' "$out" | mask
    return "$rc"
}
apply_args() {
    printf '%s\n' "--url" "$1" "--to" "file://$urlroot/schema.hcl" "--dev-url" "$OMR_ATLAS_DEV_URL" "--exclude" "atlas_schema_revisions"
}
case $mode in
    diff)
        run atlas schema diff --from "$OMR_ATLAS_DATABASE_URL" --to "file://$urlroot/schema.hcl" \
            --dev-url "$OMR_ATLAS_DEV_URL" --exclude atlas_schema_revisions
        ;;
    apply)
        target=${OMR_ATLAS_TARGET:?set OMR_ATLAS_TARGET=dev|prod}
        case $target in dev|prod) ;; *) fail 'OMR_ATLAS_TARGET must be dev or prod' ;; esac
        if [ "$target" = prod ]; then
            url=$OMR_ATLAS_DATABASE_URL
        else
            url=${OMR_ATLAS_TARGET_URL:?set OMR_ATLAS_TARGET_URL for dev apply}
            [ "$url" != "$OMR_ATLAS_DEV_URL" ] || fail 'dev target must differ from OMR_ATLAS_DEV_URL'
        fi
        # shellcheck disable=SC2046
        if [ "${OMR_ATLAS_AUTO_APPROVE:-0}" = 1 ]; then
            run atlas schema apply $(apply_args "$url") --auto-approve
        else
            run atlas schema apply $(apply_args "$url")
        fi
        ;;
    verify)
        run atlas schema diff --from "file://$urlroot/schema.sql" --to "file://$urlroot/schema.hcl" \
            --dev-url "$OMR_ATLAS_DEV_URL"
        if [ "${OMR_ATLAS_VERIFY_MIGRATIONS:-0}" = 1 ]; then
            run atlas schema diff --from "file://$urlroot/migrations" --to "file://$urlroot/schema.hcl" \
                --dev-url "$OMR_ATLAS_DEV_URL"
            echo 'schema.hcl matches schema.sql and migrations/.'
        else
            echo 'schema.hcl matches schema.sql.'
        fi
        ;;
    sql)
        : "${OMR_ATLAS_EMPTY_URL:?set an empty PostgreSQL database in OMR_ATLAS_EMPTY_URL}"
        [ "$OMR_ATLAS_EMPTY_URL" != "$OMR_ATLAS_DATABASE_URL" ] || fail 'refusing to inspect the target database as empty'
        run atlas schema diff --from "$OMR_ATLAS_EMPTY_URL" --to "file://$urlroot/schema.hcl" \
            --dev-url "$OMR_ATLAS_DEV_URL"
        ;;
esac
