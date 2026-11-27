#!/bin/sh
# Local gate; no SSH, production settings, or existing OMR users required.
# Provision an empty dieza_omr_test on a test PostgreSQL instance first. The
# connection role needs CREATE on that database for a disposable schema.
# Runtime dependencies: Poppler, Verovio, ONNX Runtime. Set OMR_MODEL_PATH to
# override the bundled model and ORT_SHARED_LIBRARY_PATH if needed by the loader.
set -eu
cd "$(dirname "$0")/../go"
: "${OMR_TEST_DATABASE_URL:?set a PostgreSQL URL for dieza_omr_test}"
for tool in pdfinfo pdftoppm verovio; do
    command -v "$tool" >/dev/null || { printf 'Missing required tool: %s\n' "$tool" >&2; exit 1; }
done
go build ./...
go vet ./...
OMR_RUN_SMOKE=0 go test -count=1 ./...
OMR_RUN_SMOKE=1 go test -count=1 -timeout=5m -run '^TestSmoke$' -v ./internal/api
printf '%s\n' 'CHECK OK'
