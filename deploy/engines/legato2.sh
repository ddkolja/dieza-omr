#!/usr/bin/env bash
# Движок «Legato 2»: legato2.sh INPUT(.pdf|.png|.jpg) OUTPUT.musicxml
# Legato 2 читает страницу целиком в ABC (CPU, минуты на страницу), abc2xml переводит ABC в MusicXML.
# Установка: /opt/engines/legato-2 (веса, code/ = github.com/guang-yng/legato v2.0, venv Python 3.12).
set -euo pipefail
IN=${1:?input}; OUT=${2:?output}
BASE=/opt/engines/legato-2
W=$(mktemp -d /tmp/legato2.XXXXXX)
trap 'rm -rf "$W"' EXIT
export OMP_NUM_THREADS=${OMP_NUM_THREADS:-6} YOLO_CONFIG_DIR=$W/yolo HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 PYTHONWARNINGS=ignore
cd "$BASE/code"
nice -n 10 "$BASE/venv/bin/python" scripts/run_legato2.py --image_path "$IN" --model_path "$BASE" \
  --segments_dir "$W/segments" --output "$W/score.abc"
"$BASE/venv/bin/python" -W ignore utils/abc2xml.py "$W/score.abc" -o "$W" >/dev/null
cp "$W/score.xml" "$OUT"
