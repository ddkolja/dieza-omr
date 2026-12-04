#!/bin/sh
# Выкладка на прод (ssh-алиас sniper): ровно то, что лежит в origin/main на GitHub.
# Использование: deploy/prod-deploy.sh [--dry-run] [--no-check] [--migrated] api|worker|all|static
#   --dry-run   все проверки и план, на сервер ничего не пишется
#   --no-check  пропустить `make check` (только если он уже зелёный на этом коммите)
#   --migrated  схема из schema.hcl и data/*.sql уже применены по docs/DATABASE.md (Atlas + pg_dump)
# Правила и откат: AGENTS.md, раздел «Выкладка на прод». Миграции этим скриптом не применяются.
set -eu
fail() { printf 'ОШИБКА: %s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }

HOST=${OMR_PROD_HOST:-sniper}
BIN=/opt/dieza-omr/bin
STATIC=/home/ubuntu/dieza-omr/app/static
LOG=/opt/dieza-omr/deployed.log
HEALTH=${OMR_PROD_HEALTH:-https://omr.dieza.net/health}
dry=0 nocheck=0 migrated=0 target=""
for a in "$@"; do
    case "$a" in
        --dry-run) dry=1 ;; --no-check) nocheck=1 ;; --migrated) migrated=1 ;;
        api|worker|all|static) target=$a ;;
        *) fail "неизвестный аргумент: $a" ;;
    esac
done
[ -n "$target" ] || fail 'нужна цель: api|worker|all|static'
cd "$(dirname "$0")/.."

say 'GitHub — источник правды: fetch origin'
git fetch -q origin
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || fail 'выкладка только с ветки main'
git diff --quiet HEAD || fail 'есть незакоммиченные изменения отслеживаемых файлов'
local_sha=$(git rev-parse HEAD)
remote_sha=$(git rev-parse origin/main)
[ "$local_sha" = "$remote_sha" ] || fail "локальный main ($(echo "$local_sha" | cut -c1-7)) не равен origin/main ($(echo "$remote_sha" | cut -c1-7)): сначала git pull/push"
sha=$(echo "$remote_sha" | cut -c1-7)
say "выкладывается origin/main @ $sha, цель: $target"

if [ "$nocheck" = 0 ]; then
    [ -n "${OMR_TEST_DATABASE_URL:-}" ] || fail 'задайте OMR_TEST_DATABASE_URL (тестовая БД, не боевая) или --no-check'
    say 'make check'
    make check
fi

say 'проверка сервера (только чтение)'
deployed=$(ssh -o BatchMode=yes "$HOST" "tail -n 1 $LOG 2>/dev/null | awk '{print \$2}'" || true)
active=$(ssh -o BatchMode=yes "$HOST" "sudo -u postgres psql -p 5433 -d dieza_omr -Atc \"select count(*) from run where status='running'\"")
say "сейчас на проде: ${deployed:-неизвестно}; активных запусков: $active"
if [ -n "$deployed" ] && git cat-file -e "$deployed^{commit}" 2>/dev/null; then
    if [ -n "$(git diff --name-only "$deployed" "$remote_sha" -- schema.hcl schema.sql atlas.hcl data)" ] && [ "$migrated" = 0 ]; then
        fail 'с прошлой выкладки менялись schema.hcl/schema.sql/data/: примените по docs/DATABASE.md (pg_dump + Atlas), затем --migrated'
    fi
else
    say 'предупреждение: прошлая выкладка не записана, изменения схемы не сверены'
fi
if [ "$dry" = 1 ]; then say 'dry-run: на сервер ничего не записано'; exit 0; fi
[ "$active" = 0 ] || fail 'на проде идут запуски распознавания: подождите их завершения'

stage=/tmp/omr-build-$sha
ship() { git archive "$remote_sha" "$@" | ssh -o BatchMode=yes "$HOST" "rm -rf $stage && mkdir -p $stage && tar -x -C $stage"; }

build_and_install() {
    name=$1
    say "сборка $name на сервере"
    ssh -o BatchMode=yes "$HOST" "cd $stage/go && GOTOOLCHAIN=auto CGO_ENABLED=1 go build -trimpath -o $stage/$name ./cmd/$name"
    say "бэкап $BIN/$name.pre-$sha и замена"
    ssh -o BatchMode=yes "$HOST" "sudo cp $BIN/$name $BIN/$name.pre-$sha && sudo install -m 755 $stage/$name $BIN/$name"
}
case "$target" in
    api|worker|all)
        ship go
        units=""
        for n in $( [ "$target" = all ] && echo "api worker" || echo "$target" ); do build_and_install "$n"; units="$units dieza-omr-$n"; done
        say "перезапуск:$units"
        ssh -o BatchMode=yes "$HOST" "sudo systemctl restart$units && sleep 4 && systemctl is-active$units"
        ;;
    static)
        ship app/static
        say "бэкап статики и замена ($STATIC)"
        ssh -o BatchMode=yes "$HOST" "sudo rm -rf $STATIC.pre-$sha && sudo cp -a $STATIC $STATIC.pre-$sha && sudo rsync -a --delete $stage/app/static/ $STATIC/"
        say 'при смене score.js увеличить ?v= в index.html (AGENTS.md)'
        ;;
esac

say 'проверка после выкладки'
code=$(curl -s -o /dev/null -w '%{http_code}' "$HEALTH" || true)
[ "$code" = 200 ] || fail "публичный /health вернул $code; откат: вернуть *.pre-$sha и systemctl restart"
bad=$(ssh -o BatchMode=yes "$HOST" "journalctl -u dieza-omr-api -u dieza-omr-worker --no-pager --since '-2min' | grep -ci 'panic\|fatal'" || true)
[ "${bad:-0}" = 0 ] || fail "в логах panic/fatal ($bad): откат — вернуть *.pre-$sha"
ssh -o BatchMode=yes "$HOST" "echo \"\$(date -Is) $sha $target\" | sudo tee -a $LOG >/dev/null"
say "готово: $target @ $sha; откат: $BIN/<имя>.pre-$sha. Прогон на проде и сверка — по docs/trouble.md"
