#!/bin/sh
# Общая часть для Audiveris и ScanScore (у ScanScore тот же пакетный режим):
#   _audiveris-family.sh LAUNCHER INPUT OUTPUT.musicxml
# LAUNCHER — скрипт запуска (bin/Audiveris). Результат .mxl распаковывается в несжатый MusicXML.
set -eu
launcher=${1:?launcher}; input=${2:?input}; output=${3:?output}
[ -x "$launcher" ] || { echo "нет запускаемого файла: $launcher" >&2; exit 2; }
work=$(mktemp -d "${TMPDIR:-/tmp}/omr-eng.XXXXXX")
trap 'rm -rf "$work"' EXIT
"$launcher" -batch -transcribe -export -output "$work" -- "$input" >&2
mxl=$(find "$work" -name '*.mxl' | sort | head -n 1)
if [ -n "$mxl" ]; then
  root=$(unzip -p "$mxl" META-INF/container.xml | sed -n 's/.*full-path="\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$root" ] || { echo "в $mxl нет rootfile" >&2; exit 3; }
  unzip -p "$mxl" "$root" > "$output"
else
  xml=$(find "$work" \( -name '*.xml' -o -name '*.musicxml' \) | sort | head -n 1)
  [ -n "$xml" ] || { echo "движок не создал MusicXML" >&2; exit 4; }
  cp "$xml" "$output"
fi
[ -s "$output" ] || { echo "пустой результат" >&2; exit 5; }
