#!/bin/sh
# Never build on the target or fall back to artifacts for the local OS.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
dry=0
if [ "${1:-}" = --dry-run ]; then dry=1; shift; fi
[ "$#" = 4 ] || fail 'usage: deploy.sh [--dry-run] USER@HOST /absolute/install/root amd64|arm64 /absolute/prebuilt/bin'
host=$1 root=$2 arch=$3 bins=$4
case "$host" in ''|-*|*[!a-zA-Z0-9_.@-]*) fail 'invalid SSH destination' ;; esac
case "$root" in /|*/|*[!a-zA-Z0-9_./-]*|*//*|*/../*|*/..|*/./*|*/.) fail 'invalid install root' ;; /*) ;; *) fail 'install root must be absolute' ;; esac
case "$bins" in /*) ;; *) fail 'prebuilt directory must be absolute' ;; esac
case "$arch" in amd64) machine=x86_64; elf=x86-64 ;; arm64) machine=aarch64; elf='ARM aarch64' ;; *) fail 'unsupported target architecture' ;; esac
cd "$(dirname "$0")/.."
make check
git diff --quiet HEAD -- app/static || fail 'commit frontend changes before packaging HEAD'
for name in api worker omr-bars; do
    artifact=$bins/$name
    [ -f "$artifact" ] && [ ! -L "$artifact" ] && [ -x "$artifact" ] || fail "missing executable: $artifact"
    case "$(LC_ALL=C file -b "$artifact")" in *'ELF 64-bit LSB'*"$elf"*) ;; *) fail "not a Linux $arch ELF: $artifact" ;; esac
    metadata=$(go version -m "$artifact")
    for setting in GOOS=linux "GOARCH=$arch" CGO_ENABLED=1; do
        printf '%s\n' "$metadata" | awk -v value="$setting" '$1 == "build" && $2 == value { ok=1 } END {exit !ok}' || fail "missing $setting build metadata: $artifact"
    done
done
if [ "$dry" = 1 ]; then
    printf 'Dry-run: verified local gate and Linux/%s artifacts; no SSH/SCP (%s:%s).\n' "$arch" "$host" "$root"
    exit 0
fi
# Check the host before creating a directory or uploading anything.
[ "$(ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" 'test "$(uname -s)" = Linux && uname -m')" = "$machine" ] || fail 'target is not the expected Linux architecture'
# The operator must pre-provision the trusted install root and incoming directory.
stage=$(ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" "umask 077; test \"\$(id -u)\" = 0 && cd '$root/incoming' && test \"\$(pwd -P)\" = '$root/incoming' && test \"\$(stat -c '%u:%a' .)\" = 0:700 && mktemp -d '$root/incoming/stage.XXXXXX'")
case "$stage" in "$root"/incoming/stage.*) suffix=${stage##*.} ;; *) fail 'unexpected staging directory' ;; esac
case "$suffix" in ''|*[!a-zA-Z0-9]*) fail 'invalid staging identifier' ;; esac
[ "$stage" = "$root/incoming/stage.$suffix" ] || fail 'invalid staging path'
# Ship only versioned frontend files, not secrets, user storage, or local edits.
package=$(mktemp -d)
trap 'rm -rf "$package"' EXIT
trap 'exit 1' HUP INT TERM
git archive -o "$package/static.tar" HEAD app/static
mkdir "$package/tree"
tar -xf "$package/static.tar" -C "$package/tree"
scp -q -o BatchMode=yes -o StrictHostKeyChecking=yes -r "$package/tree/app/static" "$bins/api" "$bins/worker" "$bins/omr-bars" \
    deploy/release.sh deploy/rollback-server.sh deploy/atlas-schema.sh deploy/runtime-check.sh atlas.hcl schema.hcl schema.sql data "$host:$stage/"
ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" "sh '$stage/release.sh' '$root' '$stage'"
