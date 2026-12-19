# Внешние движки распознавания

Worker запускает их по команде из окружения (`/opt/dieza-omr/.env`). Движок получает исходный файл и обязан
записать MusicXML. Без команды в окружении движок в списке недоступен.

| Движок | Переменная | Что нужно на сервере |
|---|---|---|
| py-old | `OMR_ENGINE_PY_OLD_CMD=/opt/dieza-omr/engines/py-old.sh {input} {output}` | Python-окружение, пакет `app/`, веса |
| audiveris | `OMR_ENGINE_AUDIVERIS_CMD=/opt/dieza-omr/engines/audiveris.sh {input} {output}` | JDK 21, сборка Audiveris, `unzip` |
| scanscore | `OMR_ENGINE_SCANSCORE_CMD=/opt/dieza-omr/engines/scanscore.sh {input} {output}` | JDK 21, сборка ScanScore, `unzip` |
| musvit | `OMR_ENGINE_MUSVIT_CMD=/opt/dieza-omr/engines/musvit.sh {input} {output}` | обученная модель и `OMR_MUSVIT_INFER` |
| legato2 | `OMR_ENGINE_LEGATO2_CMD=/opt/dieza-omr/engines/legato2.sh {input} {output}` | `/opt/engines/legato-2`: веса, код `code/` (guang-yng/legato v2.0), `venv` Python 3.12 с CPU-torch; ABC переводит `abc2xml` из того же кода |

Предельное время — `OMR_ENGINE_TIMEOUT` (по умолчанию 30m).
