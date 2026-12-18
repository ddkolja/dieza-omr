#!/bin/sh
# Runs staticcheck and fails only if findings appear outside the committed baseline.
# Usage: staticcheck-gate.sh BASELINE_FILE CMD [ARGS...]
set -eu

fail() { printf '%s\n' "$*" >&2; exit 1; }

[ "$#" -ge 2 ] || fail 'usage: staticcheck-gate.sh BASELINE_FILE CMD [ARGS...]'
baseline=$1
shift
[ -f "$baseline" ] || fail "baseline file not found: $baseline"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

rc=0
"$@" >"$tmp/raw" 2>"$tmp/err" || rc=$?
if [ "$rc" -ne 0 ] && [ "$rc" -ne 1 ]; then
    cat "$tmp/err" >&2
    cat "$tmp/raw" >&2
    fail "staticcheck failed with exit code $rc"
fi
if [ -s "$tmp/err" ] && [ "$rc" -ne 0 ] && [ ! -s "$tmp/raw" ]; then
    cat "$tmp/err" >&2
    fail "staticcheck failed with stderr output"
fi

# Verify every stdout line looks like a staticcheck diagnostic so compile/tool errors aren't hidden.
tr -d '\r' <"$tmp/raw" >"$tmp/raw_lf"
if grep -qvE '^[^:]+:[0-9]+:[0-9]+: ' "$tmp/raw_lf"; then
    cat "$tmp/raw_lf" >&2
    cat "$tmp/err" >&2
    fail 'unexpected non-diagnostic output from staticcheck'
fi

tr '\\' '/' <"$tmp/raw_lf" | sed 's#/[^/:]*\.go:[0-9]*:[0-9]*:#:#' | LC_ALL=C sort -u >"$tmp/norm"
{ grep -v '^#' "$baseline" | grep -v '^[[:space:]]*$' || true; } | LC_ALL=C sort -u >"$tmp/base"

LC_ALL=C comm -23 "$tmp/norm" "$tmp/base" >"$tmp/new"
if [ -s "$tmp/new" ]; then
    printf '%s\n' 'New staticcheck findings outside baseline:' >&2
    cat "$tmp/new" >&2
    printf '%s\n' '--- Full staticcheck output ---' >&2
    cat "$tmp/raw" >&2
    exit 1
fi

total=$(wc -l <"$tmp/raw" | tr -d '[:space:]')
printf 'staticcheck: 0 new findings (%s baseline findings)\n' "$total"
