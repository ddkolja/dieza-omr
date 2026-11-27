#!/bin/sh
# Движок «ScanScore»: scanscore.sh INPUT OUTPUT. OMR_SCANSCORE_BIN — путь к bin-скрипту сборки ScanScore
# (./gradlew :app:installDist -> app/build/install/app/bin/ScanScore).
set -eu
here=$(cd "$(dirname "$0")" && pwd)
exec sh "$here/_audiveris-family.sh" "${OMR_SCANSCORE_BIN:-/opt/engines/scanscore/bin/ScanScore}" "$@"
