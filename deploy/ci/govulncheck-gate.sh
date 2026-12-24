#!/bin/sh
# Runs govulncheck and fails on any vulnerability outside the committed baseline.
# Usage: govulncheck-gate.sh BASELINE_FILE CMD [ARGS...]
set -eu

fail() { printf '%s\n' "$*" >&2; exit 1; }

[ "$#" -ge 2 ] || fail 'usage: govulncheck-gate.sh BASELINE_FILE CMD [ARGS...]'
baseline=$1
shift
[ -f "$baseline" ] || fail "baseline file not found: $baseline"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

rc=0
"$@" >"$tmp/raw" 2>"$tmp/err" || rc=$?
if [ "$rc" -eq 0 ]; then
    printf '%s\n' 'govulncheck: 0 vulnerabilities found'
    exit 0
fi
# Direct govulncheck exits 3 on findings; `go run` wraps exit 3 into exit 1 + "exit status 3" on stderr.
if [ "$rc" -ne 3 ] && ! { [ "$rc" -eq 1 ] && grep -q '^exit status 3$' "$tmp/err"; }; then
    cat "$tmp/err" >&2
    cat "$tmp/raw" >&2
    fail "govulncheck failed with exit code $rc"
fi

sed -n 's/^Vulnerability #[0-9][0-9]*: \([^[:space:]]*\).*/\1/p' "$tmp/raw" | LC_ALL=C sort -u >"$tmp/found"
[ -s "$tmp/found" ] || {
    cat "$tmp/raw" >&2
    cat "$tmp/err" >&2
    fail 'govulncheck exited 3 without parseable vulnerability IDs'
}

{ grep -v '^#' "$baseline" | grep -v '^[[:space:]]*$' || true; } | LC_ALL=C sort -u >"$tmp/base"
LC_ALL=C comm -23 "$tmp/found" "$tmp/base" >"$tmp/new"
if [ -s "$tmp/new" ]; then
    printf '%s\n' 'New govulncheck vulnerabilities outside baseline:' >&2
    cat "$tmp/new" >&2
    printf '%s\n' '--- Full govulncheck output ---' >&2
    cat "$tmp/raw" >&2
    exit 1
fi

count=$(wc -l <"$tmp/found" | tr -d '[:space:]')
printf 'govulncheck: 0 new vulnerabilities (%s baseline stdlib CVEs on Go 1.27.4)\n' "$count"
