#!/bin/sh
# Проверка миграций на обратную совместимость с откатом кода (docs/CICD.md, «Миграции и откат»).
#   migration-lint.sh <base-sha>
# Правила для изменений migrations/ относительно base:
#   1. Применённые миграции не правятся и не удаляются (только добавление новых файлов, atlas.sum обновляется).
#   2. В новых файлах нет разрушающих операций: DROP TABLE/COLUMN, RENAME, смена типа, SET NOT NULL, TRUNCATE,
#      DELETE FROM — они ломают предыдущую версию кода при откате. Исключение — строка
#      «-- ci:allow-destructive <причина>» в самом файле (двухшаговая схема expand/contract, причина обязательна).
set -eu
base=${1:?usage: migration-lint.sh <base-sha>}
git rev-parse --verify -q "$base^{commit}" >/dev/null || { echo "migration-lint: нет коммита $base, проверка пропущена"; exit 0; }
bad=0
changed=$(git diff --name-status --no-renames "$base" HEAD -- migrations || true)
[ -n "$changed" ] || { echo 'migration-lint: migrations/ не менялись'; exit 0; }
printf '%s\n' "$changed" | while read -r st file; do
    case "$file" in migrations/atlas.sum|migrations/AGENTS.md) continue ;; esac
    [ "$st" = A ] || { echo "ОШИБКА: $file: применённые миграции нельзя менять или удалять (статус $st)"; exit 1; }
done || bad=1
for f in $(printf '%s\n' "$changed" | awk '$1=="A"{print $2}' | grep '\.sql$' || true); do
    if grep -qi 'ci:allow-destructive[[:space:]]\+[^[:space:]]' "$f"; then
        echo "migration-lint: $f содержит allow-destructive с причиной"; continue
    fi
    if grep -Ev '^[[:space:]]*--' "$f" | grep -Eqi 'DROP[[:space:]]+(TABLE|COLUMN)|RENAME|ALTER[[:space:]]+COLUMN[^;]*[[:space:]]TYPE|SET[[:space:]]+NOT[[:space:]]+NULL|TRUNCATE|DELETE[[:space:]]+FROM'; then
        echo "ОШИБКА: $f: разрушающая операция. Нужна двухшаговая схема (expand → contract) или '-- ci:allow-destructive <причина>'"
        bad=1
    fi
done
[ "$bad" = 0 ] && echo 'migration-lint: OK'
exit "$bad"
