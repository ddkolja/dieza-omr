#!/bin/sh
# Движок «Audiveris»: audiveris.sh INPUT OUTPUT. OMR_AUDIVERIS_BIN — путь к bin/Audiveris.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
exec sh "$here/_audiveris-family.sh" "${OMR_AUDIVERIS_BIN:-/opt/audiveris/bin/Audiveris}" "$@"
