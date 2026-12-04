#!/bin/sh
# Одноразовая настройка сервера под автодеплой (запускает администратор с sudo, не CI):
#   sh setup-server.sh /путь/к/публичному/ключу.pub
# Создаёт пользователя omr-deploy без пароля и без доступа к чужим проектам, ставит root-владельные
# ci-entry.sh и ci-deploy.sh в /opt/dieza-omr/deploy, ограничивает sudo одним скриптом, а ключ —
# одной командой (restrict + command=). Повторный запуск безопасен. Существующие сервисы и файлы
# OMR не меняются; другие проекты не затрагиваются.
set -eu
[ "$(id -u)" = 0 ] || { echo 'нужен root: sudo sh setup-server.sh KEY.pub' >&2; exit 1; }
pub=${1:?укажите путь к публичному ключу (ssh-ed25519 …)}
[ -f "$pub" ] || { echo "нет файла $pub" >&2; exit 1; }
key=$(cat "$pub")
case "$key" in 'ssh-ed25519 '*) ;; *) echo 'ожидается ключ ssh-ed25519' >&2; exit 1 ;; esac
here=$(cd "$(dirname "$0")" && pwd)
DEPLOY_DIR=/opt/dieza-omr/deploy
USER_NAME=omr-deploy

id "$USER_NAME" >/dev/null 2>&1 || useradd --create-home --shell /bin/sh --comment 'OMR CI deploy (forced command only)' "$USER_NAME"
passwd -l "$USER_NAME" >/dev/null 2>&1 || :

install -d -o root -g root -m 755 "$DEPLOY_DIR"
install -d -o root -g root -m 755 "$DEPLOY_DIR/ci"
install -o root -g root -m 755 "$here/ci-deploy.sh" "$DEPLOY_DIR/ci-deploy.sh"
install -o root -g root -m 755 "$here/ci-entry.sh" "$DEPLOY_DIR/ci-entry.sh"
install -o root -g root -m 755 "$here/schema-lint.sh" "$DEPLOY_DIR/ci/schema-lint.sh"
install -o root -g root -m 755 "$here/data-migrate.sh" "$DEPLOY_DIR/ci/data-migrate.sh"
install -d -o root -g root -m 700 /var/backups/dieza-omr

# sudo: только скрипт выкладки, только три команды, с проверкой синтаксиса до установки.
tmp=$(mktemp)
cat >"$tmp" <<SUDO
$USER_NAME ALL=(root) NOPASSWD: $DEPLOY_DIR/ci-deploy.sh deploy *, $DEPLOY_DIR/ci-deploy.sh rollback, $DEPLOY_DIR/ci-deploy.sh status
SUDO
visudo -cf "$tmp" >/dev/null || { echo 'sudoers не прошёл проверку' >&2; rm -f "$tmp"; exit 1; }
install -o root -g root -m 440 "$tmp" /etc/sudoers.d/omr-deploy
rm -f "$tmp"

# authorized_keys принадлежит root: пользователь не может поменять ни ключ, ни ограничения.
home=$(getent passwd "$USER_NAME" | cut -d: -f6)
install -d -o root -g root -m 755 "$home/.ssh"
printf 'restrict,command="%s/ci-entry.sh" %s\n' "$DEPLOY_DIR" "$key" >"$home/.ssh/authorized_keys"
chown root:root "$home/.ssh/authorized_keys"
chmod 644 "$home/.ssh/authorized_keys"
# Пустая dev-БД для Atlas schema apply/diff (данные приложения туда не пишутся).
PGBIN=/usr/lib/postgresql/19/bin
if [ -x "$PGBIN/createdb" ] && ! runuser -u postgres -- "$PGBIN/psql" -p 5433 -Atc \
    "select 1 from pg_database where datname='dieza_omr_dev'" 2>/dev/null | grep -q 1; then
    runuser -u postgres -- "$PGBIN/createdb" -p 5433 dieza_omr_dev >/dev/null 2>&1 || :
fi
echo 'проверьте OMR_ATLAS_DEV_URL в /opt/dieza-omr/.env: URL пустой dieza_omr_dev'
echo "готово: пользователь $USER_NAME, скрипты в $DEPLOY_DIR, sudo ограничен ci-deploy.sh"
