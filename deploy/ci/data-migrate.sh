#!/bin/sh
# Одноразовые data-миграции OMR: data/*.sql + таблица data_migration.
#   data-migrate.sh <postgres-url>
# Каждый файл применяется в одной транзакции вместе с записью в data_migration.
# Уже применённый файл с другой контрольной суммой — ошибка.
set -eu
url=${1:-${OMR_DATABASE_URL:-}}
dir=${2:-data}
psql_bin=${OMR_PSQL:-psql}
[ -n "$url" ] || { echo 'data-migrate: нужен PostgreSQL URL' >&2; exit 1; }
command -v "$psql_bin" >/dev/null || { echo "data-migrate: $psql_bin не найден" >&2; exit 1; }
mask() { sed 's#postgres://[^[:space:]]*#<url>#g'; }
psql_apply() {
    # psql_apply <url> <name>: checksum уже применённого файла (пусто, если не применён).
    # Подстановка :'name' работает только при чтении из stdin/файла, не в -c.
    if ! out=$(printf "SELECT checksum FROM data_migration WHERE name = :'name';\n" |
        "$psql_bin" "$1" -X -A -t -v ON_ERROR_STOP=1 -v name="$2" 2>&1); then
        printf '%s\n' "$out" | mask >&2
        echo 'data-migrate: не удалось прочитать data_migration (сначала schema apply)' >&2
        exit 1
    fi
    printf '%s' "$out"
}
files=$(ls "$dir"/*.sql 2>/dev/null | sort || true)
[ -n "$files" ] || { echo "data-migrate: нет $dir/*.sql"; exit 0; }
for f in $files; do
    name=$(basename "$f")
    sum=$(sha256sum "$f" | awk '{print $1}')
    applied=$(psql_apply "$url" "$name")
    if [ -n "$applied" ]; then
        [ "$applied" = "$sum" ] || {
            echo "data-migrate: $name уже применён с другой суммой" >&2
            exit 1
        }
        continue
    fi
    # -1 (одна транзакция) и запись в data_migration — в одном сеансе psql.
    # INSERT читается из файла, а не из -c: в -c psql не подставляет :'name'/:'sum'.
    record=$(mktemp "$dir/.data-migrate.XXXXXX")
    printf "INSERT INTO data_migration(name, checksum) VALUES (:'name', :'sum');\n" >"$record"
    if ! "$psql_bin" "$url" -X -q -v ON_ERROR_STOP=1 -1 -v name="$name" -v sum="$sum" \
        -f "$f" -f "$record" >/dev/null; then
        rm -f "$record"
        echo "data-migrate: $name не применён, транзакция откатана" >&2
        exit 1
    fi
    rm -f "$record"
    echo "data-migrate: применён $name"
done
