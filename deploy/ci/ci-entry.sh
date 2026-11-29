#!/bin/sh
# Единственная команда, которую может выполнить ключ GitHub Actions (forced command в authorized_keys
# пользователя omr-deploy). Разбирает SSH_ORIGINAL_COMMAND по белому списку, оболочка не вызывается.
# Принадлежит root и устанавливается администратором (deploy/ci/setup-server.sh).
set -eu
cmd=${SSH_ORIGINAL_COMMAND:-}
case "$cmd" in
    status|rollback)
        exec sudo /opt/dieza-omr/deploy/ci-deploy.sh "$cmd"
        ;;
    "deploy "*)
        sha=${cmd#deploy }
        case "$sha" in
            *[!0-9a-f]*|'') echo 'ci-entry: недопустимый sha' >&2; exit 2 ;;
        esac
        [ "${#sha}" = 40 ] || { echo 'ci-entry: нужен полный sha (40 символов)' >&2; exit 2; }
        exec sudo /opt/dieza-omr/deploy/ci-deploy.sh deploy "$sha"
        ;;
    *)
        echo 'ci-entry: разрешены только: status | rollback | deploy <sha40>' >&2
        exit 2
        ;;
esac
