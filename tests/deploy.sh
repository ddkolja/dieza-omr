#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export TRACE="$tmp/trace" ROOT="$tmp/install"
mkdir "$tmp/stubs" "$tmp/bin"
export PATH="$tmp/stubs:$PATH"
fail() { printf '%s\n' "$*" >&2; exit 1; }
reject() { if "$@" >"$tmp/out" 2>&1; then fail "unexpected success: $*"; fi; }
cat > "$tmp/stubs/make" <<'EOF'
#!/bin/sh
printf 'make %s\n' "$*" >> "$TRACE"
[ "${RED:-0}" = 0 ]
EOF
cat > "$tmp/stubs/ssh" <<'EOF'
#!/bin/sh
printf 'ssh %s\n' "$*" >> "$TRACE"
case "$*" in
    *'uname -m'*) printf '%s\n' "${REMOTE_ARCH:-x86_64}" ;;
    *mktemp*) printf '%s/incoming/stage.ABC123\n' "$ROOT" ;;
    *) exit 0 ;;
esac
EOF
cat > "$tmp/stubs/scp" <<'EOF'
#!/bin/sh
printf 'scp %s\n' "$*" >> "$TRACE"
EOF
cat > "$tmp/stubs/go" <<'EOF'
#!/bin/sh
printf '\tbuild\tGOOS=%s\n\tbuild\tGOARCH=amd64\n\tbuild\tCGO_ENABLED=1\n' "${BINARY_OS:-linux}"
EOF
cat > "$tmp/stubs/file" <<'EOF'
#!/bin/sh
printf '%s\n' "${FILE_TYPE:-ELF 64-bit LSB executable, x86-64, version 1 (SYSV)}"
EOF
chmod +x "$tmp/stubs/"*
for name in api worker omr-bars; do printf 'prebuilt\n' > "$tmp/bin/$name"; done
chmod +x "$tmp/bin/"*
: > "$TRACE"
reject env RED=1 sh deploy/deploy.sh fixture "$ROOT" amd64 "$tmp/bin"
[ "$(cat "$TRACE")" = 'make check' ] || fail 'red gate must stop before SSH/SCP'
: > "$TRACE"
reject env FILE_TYPE='Mach-O 64-bit executable arm64' sh deploy/deploy.sh fixture "$ROOT" amd64 "$tmp/bin"
! grep -Eq '^(ssh|scp) ' "$TRACE" || fail 'non-Linux artifact reached SSH/SCP'
: > "$TRACE"
reject env REMOTE_ARCH=aarch64 sh deploy/deploy.sh fixture "$ROOT" amd64 "$tmp/bin"
[ "$(grep -c '^ssh ' "$TRACE")" = 1 ] || fail "remote arch mismatch was not read-only: $(cat "$tmp/out")"
! grep -q '^scp ' "$TRACE" || fail 'wrong-arch upload attempted'
: > "$TRACE"
sh deploy/deploy.sh --dry-run fixture "$ROOT" amd64 "$tmp/bin"
! grep -Eq '^(ssh|scp) ' "$TRACE" || fail 'dry-run reached network'
: > "$TRACE"
sh deploy/deploy.sh fixture "$ROOT" amd64 "$tmp/bin"
grep -q '^scp .*stage.ABC123' "$TRACE" || fail 'no staging upload'
grep -q '^ssh .*release.sh' "$TRACE" || fail 'no staged release invocation'
printf '%s\n' 'deploy client tests passed'

# Exercise actual filesystem publication. External Linux/systemd commands stay in stubs.
cat > "$tmp/stubs/docker" <<'EOF'
#!/bin/sh
printf 'unexpected docker\n' >> "$TRACE"
exit 99
EOF
cat > "$tmp/stubs/id" <<'EOF'
#!/bin/sh
printf '0\n'
EOF
cat > "$tmp/stubs/stat" <<'EOF'
#!/bin/sh
case "$*" in *'/.env') printf '0:600\n' ;; *) printf '0:755\n' ;; esac
EOF
cat > "$tmp/stubs/flock" <<'EOF'
#!/bin/sh
exit 0
EOF
cat > "$tmp/stubs/mv" <<'EOF'
#!/bin/sh
[ "$1" = -Tf ] || exit 1
exec perl -e 'rename($ARGV[0], $ARGV[1]) or die $!' "$2" "$3"
EOF
cat > "$tmp/stubs/systemctl" <<'EOF'
#!/bin/sh
printf 'systemctl %s\n' "$*" >> "$TRACE"
case "$*" in
    *--property=ExecStart*api*) printf '{ path=%s/current/bin/api ; argv[]=%s/current/bin/api ; }\n' "$ROOT" "$ROOT" ;;
    *--property=ExecStart*worker*) printf '{ path=%s/current/bin/worker ; argv[]=%s/current/bin/worker ; }\n' "$ROOT" "$ROOT" ;;
    *--property=EnvironmentFiles*) printf '%s/.env (ignore_errors=no)\n' "$ROOT" ;;
    *--property=User*) printf 'omr\n' ;;
    *) exit 0 ;;
esac
EOF
cat > "$tmp/stubs/systemd-run" <<'EOF'
#!/bin/sh
printf 'probe\n' >> "$TRACE"
[ "${BAD_PROBE:-0}" = 0 ]
EOF
cat > "$tmp/stubs/curl" <<'EOF'
#!/bin/sh
printf 'curl %s\n' "$*" >> "$TRACE"
case "$*" in *http://127.0.0.1:8142/health|*http://127.0.0.1:8142/static/ui.js) ;; *) exit 2 ;; esac
if [ "${BAD_HEALTH:-0}" = 1 ] && [ "$(cat "$ROOT/current/bin/api")" = bad ]; then exit 22; fi
printf 200
EOF
cat > "$tmp/stubs/sleep" <<'EOF'
#!/bin/sh
exit 0
EOF
cat > "$tmp/stubs/uname" <<'EOF'
#!/bin/sh
case "$1" in -s) printf 'Linux\n' ;; -m) printf 'x86_64\n' ;; *) exit 1 ;; esac
EOF
chmod +x "$tmp/stubs/"*
base=$ROOT/releases/baseline
mkdir -p "$base/bin" "$base/static" "$ROOT/incoming" "$ROOT/storage"
printf 'user file\n' > "$ROOT/storage/user"
printf 'fixture env\n' > "$ROOT/.env"
chmod 600 "$ROOT/.env"
for name in api worker omr-bars; do install -m 755 "$tmp/bin/$name" "$base/bin/$name"; done
printf 'old static\n' > "$base/static/ui.js"
cp "$base/static/ui.js" "$base/static/sample.pdf"
cp "$base/static/ui.js" "$base/static/index.html"
ln -s "$base" "$ROOT/current"
new_stage() {
    stage=$ROOT/incoming/stage.$1
    mkdir -p "$stage/static" "$stage/data"
    cp "$tmp/bin/"* "$stage/"
    printf '%s\n' "$1" > "$stage/api"
    printf '%s static\n' "$1" > "$stage/static/ui.js"
    cp "$stage/static/ui.js" "$stage/static/sample.pdf"
    cp "$stage/static/ui.js" "$stage/static/index.html"
    cp schema.hcl schema.sql atlas.hcl "$stage/"
    cp deploy/atlas-schema.sh deploy/runtime-check.sh "$stage/"
    chmod 755 "$stage/atlas-schema.sh" "$stage/runtime-check.sh"
}
: > "$TRACE"
new_stage good
sh deploy/release.sh --dry-run "$ROOT" "$stage"
sh deploy/rollback-server.sh --dry-run "$ROOT"
[ ! -s "$TRACE" ] || fail 'server dry-run invoked an external mutation'
reject env BAD_PROBE=1 sh deploy/release.sh "$ROOT" "$stage"
[ "$(readlink "$ROOT/current")" = "$base" ] || fail 'failed preflight switched current'
! grep -Eq '^systemctl (stop|start|restart)' "$TRACE" || fail 'failed preflight mutated services'
sh deploy/release.sh "$ROOT" "$stage"
good=$(readlink "$ROOT/current")
[ "$(cat "$good/bin/api")" = good ] && [ "$(cat "$good/static/ui.js")" = 'good static' ] || fail 'candidate not installed'
[ "$(readlink "$ROOT/previous")" = "$base" ] || fail 'archive not addressable'
[ -x "$base/bin/worker" ] && [ "$(cat "$base/static/ui.js")" = 'old static' ] || fail 'backup damaged'
new_stage bad
reject env BAD_HEALTH=1 sh deploy/release.sh "$ROOT" "$stage"
[ "$(readlink "$ROOT/current")" = "$good" ] && [ "$(readlink "$ROOT/previous")" = "$base" ] || fail 'automatic rollback failed'
grep -q 'previous release restored' "$tmp/out" || fail 'rollback did not verify recovered health'
sh deploy/rollback-server.sh "$ROOT"
[ "$(readlink "$ROOT/current")" = "$base" ] && [ "$(readlink "$ROOT/previous")" = "$good" ] || fail 'manual rollback failed'
[ "$(cat "$ROOT/storage/user")" = 'user file' ] || fail 'user storage changed'
printf '%s\n' 'server release tests passed'
