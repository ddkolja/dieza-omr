#!/bin/sh
# Движок «Dieza Python (старый)»: py-old.sh INPUT OUTPUT.musicxml
#   OMR_PYOLD_HOME    каталог, где лежит пакет app/ (по умолчанию /opt/engines/py-old)
#   OMR_PYOLD_PYTHON  интерпретатор с numpy, Pillow, torch/onnxruntime (по умолчанию $HOME/.venv/bin/python)
#   OMR_PYOLD_WEIGHTS веса сегментации (по умолчанию $OMR_PYOLD_HOME/models/dieza-unet-v2.pt)
set -eu
input=${1:?input}; output=${2:?output}
home=${OMR_PYOLD_HOME:-/opt/engines/py-old}
py=${OMR_PYOLD_PYTHON:-$home/.venv/bin/python}
weights=${OMR_PYOLD_WEIGHTS:-$home/models/dieza-unet-v2.pt}
[ -x "$py" ] || { echo "нет интерпретатора: $py" >&2; exit 2; }
[ -f "$weights" ] || { echo "нет весов: $weights" >&2; exit 2; }
mkdir -p "$home/cache"
export DIEZA_ONNX_CACHE="$home/cache"
cd "$home"
exec "$py" -m app.dieza_ml.pipeline "$weights" "$input" "$output"
