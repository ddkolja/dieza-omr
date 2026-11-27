#!/bin/sh
# Use the same lock, publication, preflight and health recovery as release.sh.
set -eu
case "${1:-}" in
    --dry-run) shift; exec sh "$(dirname "$0")/release.sh" --dry-run --rollback "$@" ;;
    *) exec sh "$(dirname "$0")/release.sh" --rollback "$@" ;;
esac
