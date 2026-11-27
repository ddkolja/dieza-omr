#!/bin/sh
# Движок «MuSViT»: musvit.sh INPUT OUTPUT.musicxml
# В репозитории MuSViT нет готового распознавания: есть только обучение (experiments/full_page_omr).
# Скрипт ждёт обученную модель и команду инференса в OMR_MUSVIT_INFER (INPUT OUTPUT.musicxml).
set -eu
input=${1:?input}; output=${2:?output}
infer=${OMR_MUSVIT_INFER:-}
if [ -z "$infer" ] || [ ! -x "$infer" ]; then
  echo "MuSViT: нет обученной модели и команды инференса (OMR_MUSVIT_INFER)" >&2
  exit 2
fi
exec "$infer" "$input" "$output"
