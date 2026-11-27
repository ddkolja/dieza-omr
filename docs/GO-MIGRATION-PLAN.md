# План: перенос рабочего Python-движка и всего проекта на Go

Дата: 22 ноября 2026. Решения владельца: Python в продукте и на проде запрещён; прод только Go; Audiveris не нужен. Python-исходники (скачаны с сервера, `/home/ubuntu/dieza-omr/app`) используются только как **текстовая спецификация для чтения**, не запускаются. Копия: `.local-data/py-spec/` (не в git).

## Масштаб

Рабочий Python-движок — около **8,8 тыс. строк** на инференсный путь (без обучения и генераторов): `dieza_ml` + `dieza_engine` + `engine_pre`. Цифра 295 тыс. относилась к Audiveris и сюда не относится.

В Go уже есть: U-Net-инференс (`ml/segment`, `onnx`), извлечение символов (`ml/symbols_extract`, `symbols_keysig`, `symbols_merge`), события/чтение/аккорды/метры/экспорт (`dieza/events`, `reader`, `chords`, `meters`, `musicxml`).

## Карта переноса (по грепу Go-кода)

| Python-модуль (строк) | Что делает | В Go |
|---|---|---|
| `dieza_ml/pipeline.py` (726) | части и голоса по системам, `part_maps`, `build_measures`, `split_by_x`, `repair_rhythm`, `align_rhythm`, pickup, паузы на весь такт | **нет** (есть только pickup в `musicxml.go`/`meters.go`) |
| `dieza_ml/service.py` (495) | `analyse_page`, `fill_heads`, `recover_void_heads`, `split_stacked_systems`, `join_split_systems`, `assemble` | **нет** |
| `dieza_ml/curves.py` (416) | лиги: `find_curves`, `attach_curves`, `close_open_slurs` | **нет** |
| `dieza_ml/bars.py` (274) | тактовые черты системы, репризы, вольты | **нет** |
| `dieza_ml/marks.py` (527) | репетиционные знаки, фермато, слова | **нет** |
| `dieza_ml/lyrics.py` (1209) | текст под нотами, слоги | **нет** |
| `dieza_ml/timesig.py` (284) | чтение размера | **нет** (`ml/symbols_keysig.go` — только тональность) |
| `dieza_ml/passport.py`, `knowledge.py` (272) | шапка, словари | частично в `api/passport.go` (tesseract) |
| `dieza_ml/symbols.py` (687), `keysig.py` (139), `infer.py` (123) | символы, тональность, инференс | есть (`ml/…`), требуется сверка |
| `dieza_engine/score.py` (896), `assemble.py` (450), `heads.py`, `stems.py`, `chords.py`, `reader.py`, `nometer.py`, `run.py` | события, голоса, длительности, экспорт | есть (`dieza/…`), требуется сверка |
| `engine_pre/barlines.py` (103) | `repair` тактовых черт | **нет** |

Вывод: Go-порт покрывает только нижние слои. Именно недостающие верхние стадии (сборка голосов и ритма, лиги, такты/репризы, размер, текст) объясняют выход вроде «356 несовпавших голосов на 48 тактов».

## Правила

1. Python не запускается. Паритет проверяется по эталонным MusicXML, которые владелец даст или которые лежат в `corpus/`/`testsets/`, и по инвариантам (сумма длительностей такта, число голосов).
2. Один модуль — один PR; `make check` зелёный; метрики записываются в `docs/quality-log.md`.
3. Выкладка на прод и изменения на сервере — только с явного слова владельца.

## Порядок (по влиянию на брак «длительности/голоса»)

1. **`pipeline.py` → `dieza/pipeline.go`:** `build_measures`, `split_by_x`, `repair_rhythm`, `align_rhythm`, pickup, паузы. Главный источник мусора.
2. **`service.py`:** `analyse_page`, `fill_heads`, `recover_void_heads`, split/join систем.
3. **`bars.py` + `engine_pre/barlines.py`:** такты, репризы, вольты.
4. **`timesig.py`:** чтение размера.
5. **`curves.py`:** лиги.
6. **`marks.py`, `lyrics.py`, `passport.py`:** знаки, слова, шапка (OCR — позже).
7. Сверка уже перенесённых модулей построчно со спецификацией (`symbols`, `score`, `assemble`, `heads`, `stems`, `chords`).
8. Остальной проект: убрать `convert`/`cp`, скрипты выкладки в Go, и т.д. (см. прошлую версию плана в истории).
9. Выбор единственного движка в worker, удаление `omrseq`/старого, выкладка по одобрению.

## Итог (задача 9/9, 2026-11-23)

Единственный движок в worker — `dieza`+`ml` (`EngineVersion = dieza-go-1.1`). `go/internal/omrseq`, `go/cmd/omr-seq`, `go/cmd/omr-dumpcrop` и переключатель `OMR_ENGINE`/`OMR_SEQ_*` удалены. Причины — см. `docs/quality-log.md`, запись «2026-11-23».

Не на Go по необходимости остаются Swift-приложение, JS фронтенда и ONNX Runtime как нативная библиотека.
