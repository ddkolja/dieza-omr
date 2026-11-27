#!/bin/sh
set -eu

case "${1-}" in
    test|run) action=$1; shift ;;
    *) printf '%s\n' 'usage: sh ./with-converter-patch.sh {test|run} [go arguments...]' >&2; exit 2 ;;
esac
cd "$(dirname "$0")"
export GOWORK=off
: "${ORT_SHARED_LIBRARY_PATH:?set ORT_SHARED_LIBRARY_PATH to the native ORT shared library}"
converter=github.com/gomlx/onnx-gomlx
version=v0.5.34
go mod download "$converter@$version"
source_dir=$(go list -m -f '{{.Dir}}' "$converter@$version")
mkdir -p ../../../.local-data/gomlx-spike
scratch=$(mktemp -d "$(cd ../../../.local-data/gomlx-spike && pwd)/converter.XXXXXX")
cp -R "$source_dir" "$scratch/onnx-gomlx"
chmod u+w "$scratch/onnx-gomlx/internal/onnxgomlx" "$scratch/onnx-gomlx/internal/onnxgomlx/ops_conv_transpose.go"
patch -f "$scratch/onnx-gomlx/internal/onnxgomlx/ops_conv_transpose.go" < conv-transpose.patch
cp go.mod "$scratch/spike.mod"
cp go.sum "$scratch/spike.sum"
go mod edit -modfile="$scratch/spike.mod" -replace="$converter=$scratch/onnx-gomlx"
exec go "$action" -modfile="$scratch/spike.mod" "$@"
