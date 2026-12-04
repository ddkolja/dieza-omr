#!/bin/sh
# Server-side publication. No schema, storage, env or systemd unit changes.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
dry=0 rollback=0
if [ "${1:-}" = --dry-run ]; then dry=1; shift; fi
if [ "${1:-}" = --rollback ]; then rollback=1; shift; fi
[ "$#" = "$((2 - rollback))" ] || fail 'usage: release.sh [--dry-run] ROOT STAGE | release.sh [--dry-run] --rollback ROOT'
root=$1 stage=${2:-}
case "$root" in /|*/|*[!a-zA-Z0-9_./-]*|*//*|*/../*|*/..|*/./*|*/.) fail 'invalid install root' ;; /*) ;; *) fail 'install root must be absolute' ;; esac
if [ "$rollback" = 0 ]; then
    case "$stage" in "$root"/incoming/stage.*) token=${stage#"$root/incoming/stage."} ;; *) fail 'stage must be under ROOT/incoming' ;; esac
    case "$token" in ''|*[!a-zA-Z0-9]*) fail 'invalid staging identifier' ;; esac
fi
if [ "$dry" = 1 ]; then
    printf 'Dry-run: would verify both units, runtime, DB, and switch %s/current (%s). No service or filesystem changes.\n' "$root" "${stage:-previous release}"
    exit 0
fi
[ "$(uname -s)" = Linux ] && [ "$(id -u)" = 0 ] || fail 'requires root on Linux'
case "$(uname -m)" in x86_64) elf=x86-64 ;; aarch64) elf='ARM aarch64' ;; *) fail 'unsupported Linux architecture' ;; esac
export LC_ALL=C
umask 022
trusted_dir() {
    [ -d "$1" ] && [ ! -L "$1" ] || fail "not a real directory: $1"
    case "$(stat -c '%u:%a' "$1")" in 0:*[2367]?|0:*[2367]) fail "writeable by non-root: $1" ;; 0:*) ;; *) fail "not root-owned: $1" ;; esac
}
[ "$(cd "$root" && pwd -P)" = "$root" ] || fail 'install root must be canonical'
trusted_dir "$root"
trusted_dir "$root/releases"
exec 9< "$root"
flock -n 9 || fail 'another release or rollback is running'
[ -s "$root/.env" ] && [ ! -L "$root/.env" ] || fail 'missing environment file'
[ "$(stat -c '%u:%a' "$root/.env")" = 0:600 ] || fail '.env must be root-owned (0600)'
archive_link() {
    path=$(readlink "$root/$1") || return 1
    case "$path" in "$root"/releases/*) name=${path#"$root/releases/"} ;; *) return 1 ;; esac
    case "$name" in ''|.|..|*[!a-zA-Z0-9_.-]*) return 1 ;; esac
    trusted_dir "$path"
    printf '%s\n' "$path"
}
old=$(archive_link current) || fail 'no trusted current bundle; bootstrap a verified baseline first'
if [ -e "$root/previous" ] || [ -L "$root/previous" ]; then
    prior=$(archive_link previous) || fail 'refusing to overwrite invalid previous pointer'
else
    prior=''
fi
if [ "$rollback" = 1 ]; then
    [ -n "$prior" ] && [ "$prior" != "$old" ] || fail 'no distinct previous archive'
    candidate=$prior
else
    trusted_dir "$root/incoming"
    trusted_dir "$stage"
    # Stage is trusted root-only input, but refuse links/devices in the payload.
    [ -d "$stage/static" ] && [ -f "$stage/schema.hcl" ] || fail 'incomplete staged package'
    strange=$(find "$stage" ! -type d ! -type f -print)
    [ -z "$strange" ] || fail 'staged package contains a link or special file'
    candidate=$(mktemp -d "$root/releases/release.XXXXXX")
    chmod 0755 "$candidate"
    mkdir "$candidate/bin"
    for b in api worker omr-bars; do install -m 0755 "$stage/$b" "$candidate/bin/$b"; done
    cp -R "$stage/static" "$stage/data" "$candidate/"
    install -m 0644 "$stage/schema.hcl" "$stage/schema.sql" "$stage/atlas.hcl" "$candidate/"
    find "$candidate/static" "$candidate/data" -type d -exec chmod 0755 {} +
    find "$candidate/static" "$candidate/data" -type f -exec chmod 0644 {} +
    install -m 0755 "$stage/atlas-schema.sh" "$stage/runtime-check.sh" "$candidate/"
fi
for bundle in "$old" "$candidate"; do
    [ -s "$bundle/static/ui.js" ] && [ -s "$bundle/static/index.html" ] || fail "missing frontend: $bundle"
    for b in api worker; do
        [ -f "$bundle/bin/$b" ] && [ ! -L "$bundle/bin/$b" ] && [ -x "$bundle/bin/$b" ] || fail "missing binary: $bundle/bin/$b"
        case "$(file -b "$bundle/bin/$b")" in *'ELF 64-bit LSB'*"$elf"*) ;; *) fail "incompatible binary: $bundle/bin/$b" ;; esac
    done
done
api=dieza-omr-api.service worker=dieza-omr-worker.service
for role in api worker; do
    unit=dieza-omr-$role.service
    bin=$root/current/bin/$role
    exec_start=$(systemctl show --value --property=ExecStart "$unit")
    case "$exec_start" in *'} {'*) fail "multiple ExecStart entries in $unit" ;; "{ path=$bin ; argv[]=$bin ; "*'}') ;; *) fail "unexpected ExecStart in $unit" ;; esac
    [ "$(systemctl show --value --property=EnvironmentFiles "$unit")" = "$root/.env (ignore_errors=no)" ] || fail "unexpected EnvironmentFile in $unit"
    for property in Environment PassEnvironment UnsetEnvironment RootDirectory RootImage; do
        [ -z "$(systemctl show --value --property="$property" "$unit")" ] || fail "unsupported override ($property) in $unit"
    done
    identity=$(systemctl show --value --property=User "$unit")
    group=$(systemctl show --value --property=Group "$unit")
    case "$identity" in ''|root|0|*[!a-zA-Z0-9_.-]*) fail "expected non-root User in $unit" ;; esac
    set -- "-p" "User=$identity"
    if [ -n "$group" ]; then set -- "$@" -p "Group=$group"; fi
    # systemd parses its own environment-file syntax; never source it as shell.
    systemd-run --quiet --wait --collect --pipe "$@" -p "EnvironmentFile=$root/.env" -p RuntimeMaxSec=120s \
        /bin/sh "$candidate/runtime-check.sh" "$root" "$candidate" "$role" || fail "runtime preflight failed for $unit"
done
health() {
    systemctl is-active --quiet "$api" && systemctl is-active --quiet "$worker" &&
        [ "$(curl -q --noproxy '*' --max-time 2 -fsS -o /dev/null -w '%{http_code}' http://127.0.0.1:8142/health)" = 200 ] &&
        [ "$(curl -q --noproxy '*' --max-time 2 -fsS -o /dev/null -w '%{http_code}' http://127.0.0.1:8142/static/ui.js)" = 200 ]
}
if [ "$rollback" = 0 ]; then health || fail 'current bundle is not healthy; refusing release'; fi
ready() {
    n=0
    while [ "$n" -lt 10 ]; do
        if health; then return 0; fi
        n=$((n + 1)); sleep 1
    done
    return 1
}
# All releases remain immutable on disk. A same-filesystem rename switches both
# binaries and the entire static tree together. Stop processes before switching.
links=$(mktemp -d "$root/.links.XXXXXX")
ln -s "$candidate" "$links/new"
ln -s "$old" "$links/restore"
ln -s "$old" "$links/previous"
recover() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    if systemctl stop "$api" "$worker" && mv -Tf "$links/restore" "$root/current" &&
        systemctl start "$api" "$worker" && ready; then
        printf '%s\n' 'Release failed; previous release restored and healthy.' >&2
    else
        printf 'Recovery failed; inspect systemd and restore %s (saved links at %s).\n' "$old" "$links" >&2
    fi
    [ "$status" != 0 ] || status=1
    exit "$status"
}
trap recover EXIT
trap 'exit 1' HUP INT TERM
systemctl stop "$api" "$worker"
mv -Tf "$links/new" "$root/current"
systemctl start "$api" "$worker"
ready || fail 'candidate did not become healthy'
# Do not handle a signal as a failed switch after committing the backup pointer.
trap '' HUP INT TERM
mv -Tf "$links/previous" "$root/previous"
trap - EXIT HUP INT TERM
rm -f "$links/restore" && rmdir "$links" || printf 'Temporary links retained at %s\n' "$links" >&2
printf 'Live bundle: %s (previous: %s)\n' "$candidate" "$old"
