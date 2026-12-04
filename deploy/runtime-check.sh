#!/bin/sh
# Invoked by release.sh in a transient systemd service under each service identity.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
root=$1 bundle=$2 role=$3
[ -n "${OMR_DATABASE_URL:-}" ] && [ -n "${OMR_SESSION_KEY:-}" ] || fail 'required DB/session environment missing'
case "${OMR_STORAGE_PATH:-}" in /*) ;; *) fail 'OMR_STORAGE_PATH must be absolute' ;; esac
[ -d "$OMR_STORAGE_PATH" ] && [ -r "$OMR_STORAGE_PATH" ] && [ -w "$OMR_STORAGE_PATH" ] && [ -x "$OMR_STORAGE_PATH" ] || fail 'shared storage is not usable'
# Suppress command output that may include connection details.
export PGCONNECT_TIMEOUT=5 PGOPTIONS='-c statement_timeout=10000 -c default_transaction_read_only=on'
# Схема БД должна совпадать со schema.hcl; нужен пустой OMR_ATLAS_DEV_URL (только чтение).
[ -n "${OMR_ATLAS_DEV_URL:-}" ] || fail 'OMR_ATLAS_DEV_URL is required for the schema check'
OMR_ATLAS_ROOT=$bundle OMR_ATLAS_DATABASE_URL=${OMR_ATLAS_DATABASE_URL:-$OMR_DATABASE_URL} \
    sh "$bundle/atlas-schema.sh" diff 2>/dev/null | grep -q '^Schemas are synced' \
    || fail 'schema drift: database does not match schema.hcl'
schema=$(psql -XAtw -v ON_ERROR_STOP=1 -d "$OMR_DATABASE_URL" -c 'SELECT current_schema()' 2>/dev/null) || fail 'cannot check application search path'
[ "$schema" = public ] || fail 'expected public as the application schema'
deps=$(ldd "$bundle/bin/$role" 2>&1) || fail 'cannot inspect candidate dynamic dependencies'
case "$deps" in *'not found'*) fail 'candidate dynamic dependency missing' ;; esac
case "$role" in
    api)
        [ "${OMR_PORT:-}" = 8142 ] && [ "${OMR_STATIC_DIR:-}" = "$root/current/static" ] && [ -n "${OMR_SECRET:-}" ] || fail 'API port, static path or secret not configured'
        [ -r "$bundle/static/index.html" ] && [ -r "$bundle/static/ui.js" ] || fail 'candidate frontend is unreadable'
        command -v verovio >/dev/null || fail 'Verovio not found'
        ;;
    worker)
        for tool in pdfinfo pdftoppm verovio; do command -v "$tool" >/dev/null || fail "missing $tool"; done
        for path in "${OMR_MODEL_PATH:-}" "${ORT_SHARED_LIBRARY_PATH:-}"; do
            case "$path" in /*) [ -f "$path" ] && [ -s "$path" ] && [ -r "$path" ] || fail 'model or ORT library unreadable' ;; *) fail 'model and ORT paths must be absolute' ;; esac
        done
        # Non-destructive inference with a bundled PDF; probe validates the ORT
        # C API and actual model execution, not just the existence of .so/.onnx.
        scratch=$(mktemp -d)
        trap 'rm -rf "$scratch"' EXIT
        pdftoppm -scale-to 128 -f 1 -l 1 -singlefile -jpeg "$bundle/static/sample.pdf" "$scratch/sample" >/dev/null 2>&1 || fail 'cannot render runtime probe PDF'
        "$bundle/bin/omr-bars" "$scratch/sample.jpg" >/dev/null 2>&1 || fail 'ORT/model inference probe failed'
        idle=$(psql -XAtw -v ON_ERROR_STOP=1 -d "$OMR_DATABASE_URL" -c "SELECT NOT EXISTS (SELECT FROM public.run WHERE status IN ('queued','running'))" 2>/dev/null) || fail 'cannot check queue'
        [ "$idle" = t ] || fail 'worker not idle; quiesce ingress and drain the queue first'
        ;;
    *) fail 'unknown service role' ;;
esac
