#!/bin/sh
# Серверная часть автодеплоя OMR (GitHub Actions → сервер). Работает от root, вызывается ТОЛЬКО через
#   sudo /opt/dieza-omr/deploy/ci-deploy.sh <команда> ...
# из forced-command ключа пользователя omr-deploy (deploy/ci/setup-server.sh). Устанавливается на сервер
# администратором и принадлежит root: пользователь omr-deploy не может её изменить.
#
#   deploy <sha40>   читает tar.gz-пакет со stdin (bin/, migrations/, atlas.hcl, static/, MANIFEST), выкладывает
#   rollback         возвращает предыдущую версию из последней резервной копии (миграции не откатываются)
#   status           версия на проде, последние выкладки
#
# Трогает только OMR: /opt/dieza-omr, dieza-omr-{api,worker}, БД dieza_omr (:5433), статику omr.dieza.net.
# Другие проекты на сервере не останавливаются и не перезапускаются.
set -eu

ROOT=/opt/dieza-omr
BIN=$ROOT/bin
STATIC=/home/ubuntu/dieza-omr/app/static
BACKUPS=/var/backups/dieza-omr
LOG=$ROOT/deployed.log
STATE=$ROOT/rollback.state
LOCK=/var/lock/omr-deploy.lock
LOCAL_HEALTH=http://127.0.0.1:8142/health
# Публичный адрес с самого сервера отдаёт 403 (обращение к собственному внешнему IP), поэтому nginx+TLS+API
# проверяются через loopback с тем же Host; внешнюю проверку делает раннер GitHub (ci-cd.yml, шаг «Публичный health-check»).
PUBLIC_HEALTH=https://omr.dieza.net/health
PUBLIC_RESOLVE=omr.dieza.net:443:127.0.0.1
PGBIN=/usr/lib/postgresql/19/bin
PGPORT=5433
PGDB=dieza_omr
MAX_BUNDLE=$((400 * 1024 * 1024))
WAIT_RUNS=${OMR_DEPLOY_WAIT_RUNS:-600}     # сколько секунд ждать завершения запусков распознавания
KEEP_DUMPS=30
KEEP_STATIC=3

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }
fail() { say "ОШИБКА: $*"; exit 1; }
psql_prod() { runuser -u postgres -- "$PGBIN/psql" -p "$PGPORT" -d "$PGDB" -Atc "$1"; }
db_url() { grep -m1 '^OMR_DATABASE_URL=' "$ROOT/.env" | cut -d= -f2-; }
mask() { sed 's#postgres://[^[:space:]"]*#<url>#g'; }

[ "$(id -u)" = 0 ] || fail 'нужен root (вызывать через sudo)'
cmd=${1:-}
case "$cmd" in
    deploy|rollback|status) ;;
    *) fail 'usage: ci-deploy.sh deploy <sha40> | rollback | status' ;;
esac

if [ "$cmd" = status ]; then
    say "на проде: $(tail -n 1 "$LOG" 2>/dev/null || echo 'нет записей')"
    tail -n 5 "$LOG" 2>/dev/null || :
    systemctl is-active dieza-omr-api dieza-omr-worker || :
    exit 0
fi

# Одновременная выкладка запрещена: одна блокировка на сервере.
exec 9>"$LOCK"
flock -n 9 || fail 'другая выкладка уже идёт (блокировка занята)'

health() {
    # health <секунд>: локальный и публичный /health = 200, оба сервиса active
    n=$1 i=0
    while [ "$i" -lt "$n" ]; do
        l=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$LOCAL_HEALTH" || true)
        if [ "$l" = 200 ] && systemctl is-active --quiet dieza-omr-api && systemctl is-active --quiet dieza-omr-worker; then
            p=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 --resolve "$PUBLIC_RESOLVE" "$PUBLIC_HEALTH" || true)
            [ "$p" = 200 ] && return 0
        fi
        i=$((i + 2)); sleep 2
    done
    return 1
}
journal_clean() {
    # journal_clean <since>: в логах сервисов нет panic/fatal
    bad=$(journalctl -u dieza-omr-api -u dieza-omr-worker --no-pager --since "$1" 2>/dev/null | grep -ci 'panic\|fatal error' || true)
    [ "${bad:-0}" = 0 ]
}

restore_from_state() {
    # Возвращает бинарники и статику из резервных копий, записанных в $STATE.
    [ -f "$STATE" ] || fail 'нет файла rollback.state: откатывать нечего'
    # shellcheck disable=SC1090
    . "$STATE"
    for name in $SAVED; do
        [ -f "$BIN/$name.pre-$NEW7" ] || fail "нет резервной копии $BIN/$name.pre-$NEW7"
        install -m 755 "$BIN/$name.pre-$NEW7" "$BIN/$name.rollback" && mv -f "$BIN/$name.rollback" "$BIN/$name"
        say "восстановлен $name из .pre-$NEW7"
    done
    if [ -d "$STATIC.pre-$NEW7" ]; then
        rsync -a --delete "$STATIC.pre-$NEW7/" "$STATIC/"
        say 'восстановлена статика'
    fi
    systemctl restart dieza-omr-api dieza-omr-worker
}

if [ "$cmd" = rollback ]; then
    say 'ручной откат на предыдущую версию'
    restore_from_state
    health 60 || fail 'после отката сервис не здоров: нужен ручной разбор'
    # shellcheck disable=SC1090
    . "$STATE"
    echo "$(date -Is) $PREV rollback (с $NEW)" >>"$LOG"
    say "откат выполнен: на проде снова ${PREV:-неизвестно}"
    exit 0
fi

# ---------- deploy ----------
sha=${2:-}
case "$sha" in
    [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) ;;
    *) fail 'нужен sha коммита (hex)' ;;
esac
case "$sha" in *[!0-9a-f]*) fail 'sha: только hex' ;; esac
[ "${#sha}" = 40 ] || fail 'sha должен быть полным (40 символов)'
sha7=$(printf '%s' "$sha" | cut -c1-7)
ts=$(date +%Y%m%d-%H%M%S)

stage=$(mktemp -d /var/tmp/omr-deploy.XXXXXX)
trap 'rm -rf "$stage"' EXIT
say "выкладка $sha7: приём пакета"
head -c "$((MAX_BUNDLE + 1))" >"$stage/bundle.tgz"
[ "$(wc -c <"$stage/bundle.tgz")" -le "$MAX_BUNDLE" ] || fail 'пакет слишком большой'
[ "$(wc -c <"$stage/bundle.tgz")" -gt 1000 ] || fail 'пакет пуст'
# Содержимое пакета: только относительные пути без «..», без ссылок и устройств.
tar -tzvf "$stage/bundle.tgz" >"$stage/list.txt" 2>/dev/null || fail 'пакет не читается как tar.gz'
awk '{print $1}' "$stage/list.txt" | grep -qv '^[-d]' && fail 'в пакете есть ссылки или специальные файлы'
tar -tzf "$stage/bundle.tgz" | grep -E '(^/|(^|/)\.\.(/|$))' >/dev/null && fail 'в пакете небезопасные пути'
mkdir "$stage/x"
tar -xzf "$stage/bundle.tgz" -C "$stage/x" --no-same-owner --no-same-permissions
cd "$stage/x"
[ "$(cat VERSION 2>/dev/null)" = "$sha" ] || fail 'VERSION пакета не равен sha'
sha256sum -c MANIFEST >/dev/null 2>&1 || fail 'контрольные суммы пакета не сошлись'
[ -x bin/api ] && [ -x bin/worker ] || fail 'в пакете нет bin/api и bin/worker'
for f in bin/*; do
    case "$(file -b "$f")" in *'ELF 64-bit LSB'*x86-64*) ;; *) fail "$f не Linux x86-64 ELF" ;; esac
done
say 'пакет проверен'

avail=$(df -Pm "$BACKUPS" | awk 'NR==2{print $4}')
[ "${avail:-0}" -gt 2048 ] || fail "мало места на диске резервных копий (${avail:-?} МБ)"

prev=$(tail -n 1 "$LOG" 2>/dev/null | awk '{print $2}' || true)
say "сейчас на проде: ${prev:-неизвестно}"

# Ждём, пока закончатся запуски распознавания (рестарт воркера прервал бы их).
waited=0
while :; do
    active=$(psql_prod "select count(*) from run where status='running'")
    [ "$active" = 0 ] && break
    [ "$waited" -lt "$WAIT_RUNS" ] || fail "идут запуски распознавания ($active), ждали ${WAIT_RUNS} с: выкладка отменена"
    [ "$waited" != 0 ] || say "идёт запусков распознавания: $active; жду до ${WAIT_RUNS} с"
    sleep 15; waited=$((waited + 15))
done

# Резервная копия БД — всегда, до миграций.
dump="$BACKUPS/predeploy-$sha7-$ts.dump"
say "резервная копия БД: $dump"
runuser -u postgres -- "$PGBIN/pg_dump" -p "$PGPORT" -Fc "$PGDB" >"$dump"
[ -s "$dump" ] || fail 'дамп БД пуст'
chmod 600 "$dump"
ls -1t "$BACKUPS"/predeploy-*.dump 2>/dev/null | tail -n +"$((KEEP_DUMPS + 1))" | xargs -r rm -f

# Миграции: только вперёд, до замены бинарников. Каждая миграция обязана быть обратно совместимой
# с предыдущей версией кода (docs/CICD.md): автоматического отката схемы нет, откат — вернуть бинарники.
if [ -d migrations ] && [ -f atlas.hcl ]; then
    url=$(db_url)
    [ -n "$url" ] || fail 'в .env нет OMR_DATABASE_URL'
    status=$(OMR_ATLAS_DATABASE_URL=$url "$BIN/atlas" migrate status --env prod 2>&1 | mask || true)
    printf '%s\n' "$status" | grep -q '^Migration Status:' || fail "не удалось прочитать статус миграций: $status"
    if printf '%s\n' "$status" | grep -q '^Migration Status: OK'; then
        say 'миграций к применению нет'
    else
        say 'применяю миграции (Atlas)'
        OMR_ATLAS_DATABASE_URL=$url "$BIN/atlas" migrate apply --env prod 2>&1 | mask || fail 'миграции не применились (БД не изменена или применена частично: см. дамп)'
    fi
fi

# Резервные копии бинарников и статики; точка отката записывается в $STATE.
saved=""
for f in bin/*; do
    name=$(basename "$f")
    if [ -f "$BIN/$name" ]; then
        cp -p "$BIN/$name" "$BIN/$name.pre-$sha7"
        saved="$saved $name"
    fi
done
if [ -d static ] && [ -d "$STATIC" ]; then
    rm -rf "$STATIC.pre-$sha7"
    cp -a "$STATIC" "$STATIC.pre-$sha7"
    ls -1dt "$STATIC".pre-* 2>/dev/null | tail -n +"$((KEEP_STATIC + 1))" | xargs -r rm -rf
fi
printf 'NEW=%s\nNEW7=%s\nPREV=%s\nSAVED="%s"\nDUMP=%s\nWHEN=%s\n' "$sha" "$sha7" "${prev:-}" "${saved# }" "$dump" "$ts" >"$STATE"

started=$(date '+%Y-%m-%d %H:%M:%S')
say 'установка бинарников'
for f in bin/*; do
    name=$(basename "$f")
    install -m 755 "$f" "$BIN/$name.new" && mv -f "$BIN/$name.new" "$BIN/$name"
done
if [ -d static ] && [ -d "$STATIC" ]; then
    rsync -a --delete --no-owner --no-group static/ "$STATIC/"
    chown -R --reference="$STATIC.pre-$sha7" "$STATIC"
fi

say 'перезапуск dieza-omr-api и dieza-omr-worker'
systemctl restart dieza-omr-api dieza-omr-worker

if health 90 && journal_clean "$started"; then
    echo "$(date -Is) $sha7 deploy" >>"$LOG"
    say "ГОТОВО: на проде $sha7; откат: ci-deploy.sh rollback; дамп БД: $dump"
    exit 0
fi

say 'ПРОВЕРКА ПОСЛЕ ВЫКЛАДКИ НЕ ПРОШЛА: автоматический откат бинарников и статики'
journalctl -u dieza-omr-api -u dieza-omr-worker --no-pager --since "$started" 2>/dev/null | tail -n 30 | mask || :
restore_from_state
if health 90; then
    echo "$(date -Is) ${prev:-unknown} auto-rollback (неудачная выкладка $sha7)" >>"$LOG"
    fail "выкладка $sha7 не прошла проверку; автоматически возвращено ${prev:-предыдущее состояние}"
fi
echo "$(date -Is) BROKEN auto-rollback-failed ($sha7)" >>"$LOG"
fail "выкладка $sha7 не прошла проверку, и откат не восстановил здоровье: нужно вмешательство (дамп БД: $dump)"
