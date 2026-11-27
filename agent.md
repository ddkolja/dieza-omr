# agent.md — документация проекта Dieza OMR

## Что это
Распознавание нот: PDF/фото → MusicXML. Продукт omr.dieza.net. Только Go и PostgreSQL,
собственная U-Net в ONNX (ONNX Runtime), сторонние предобученные веса не используются.
Python в продукте и на проде запрещён; сторонние OMR-движки отвергнуты (см. карту docs/ ниже).
Прод выложен и жив: ssh-алиас `sniper`, systemd-юниты `dieza-omr-api` и `dieza-omr-worker`
(оба active, проверено 2026-11-25), порт 8142, бинарники `/opt/dieza-omr/bin/` лежат плоско
(`api`, `worker`, `omr-bars` и др.) с `.prev`/`.pre-*`-бэкапами предыдущих версий рядом
(соглашение `ROOT/current` + `releases/` из release-readiness.md на хосте НЕ существует),
`/health` отвечает `{"ok":true}`, nginx отдаёт omr.dieza.net.
Текущая версия движка на проде: `dieza-go-1.5` (коммит f71674b — revert сломанного
ledger-гейта ad7467a). Модель сегментации на проде: `dieza-unet-v6.onnx`
(`OMR_MODEL_PATH` в `/opt/dieza-omr/.env`; откат — `.env.pre-v6`).

## Структура репозитория
- `go/` — весь код: `cmd/api`, `cmd/worker`, `cmd/evaluate`, `cmd/train` (только preflight,
  обучение не реализовано), `cmd/train-spike`, утилиты (`omr-bars`, `omr-check`, `omr-col`,
  `omr-cover`, `omr-debug`, `omr-prof`, `omr-tilebench`, `dieza-dump`, `dieza-extract`,
  `dieza-page`, `dieza-run`, `dataset-build`, `testexport`, `unet-test`);
  движок — пакеты `go/internal/dieza` и `go/internal/ml` (соседи в `go/internal/`) плюс
  `go/internal/engine/` (assemble/export/ingest/layout/reader/theory).
- `migrations/` — SQL-миграции PostgreSQL; `app/static/` — фронтенд (отдаёт Go API);
- `models/` — веса (`dieza-unet-v*.onnx`); `testsets/` — наборы оценки с `ground_truth/`;
- `corpus/` — сканы и частично размеченные данные; `ml_data/` — данные обучения;
- `deploy/` — nginx, check-скрипт, скрипты выкладки; `docs/` — документация (карта ниже).
- В git остались только архивные .py вне продукта: `apple/tools/asc.py` и
  `corpus/verified/reference-candidates/tools/*.py` — утилиты анализа корпуса, не прод.

## Конвейер распознавания
worker: загрузка страницы → normalize (межлинейка к целевому масштабу) → ремонт тактовых
черт → U-Net (ONNX, тайлы до 768×768 с перекрытием 128) → извлечение головок/станов →
анализ ритма и голосов → сборка партитуры → MusicXML.
Точка правды живого пути — `dieza.RunPages` (`go/internal/dieza/pipeline.go`);
worker вызывает её, а не `dieza.Assemble` (осиротевшие пакеты-близнецы встречались).
Основные файлы движка (перенос завершён задачей 9/9, 2026-11-23:
`omrseq`/чужие веса Clarity удалены как нарушение правила «свои модели»):
- файлы пакета `go/internal/ml`: `ml/segment.go`, `ml/onnx.go`, `ml/ort_predict.go` —
  инференс U-Net через ONNX Runtime, агрегация тайлов; `ml/symbols_extract.go`,
  `ml/symbols_keysig.go`, `ml/symbols_merge.go` — извлечение символов;
  `ml/bars.go`, `ml/barlines_repair.go` — тактовые черты, репризы, вольты;
  `ml/symbols_timesig.go` — размер; `ml/curves.go` — лиги; `ml/marks.go` — знаки/слова/подписи;
  `ml/lyrics.go` (плюс `ml/lyrics_ocr.go`, `ml/lyrics_lex.go`, `ml/lyrics_attach.go`) — слоги и текст;
- файлы пакета `go/internal/dieza`: `dieza/pipeline.go`, `dieza/service.go` — такты,
  ритм-ремонт, анализ страницы; `dieza/pagekeys.go` — тональность (со сменами);
  `dieza/passport.go` — шапка (OCR tesseract); `dieza/musicxml.go` — экспорт MusicXML/MXL
  и вариант без размеров;
- `go/internal/knowledge/` (`knowledge.go`) — словари и проверка словоформ.
Граница API: карточка работы, превью страниц, запуск/подтверждение/отмена распознавания,
просмотр результата (SVG), скачивание MusicXML/MXL и no-meter-вариантов, правки высоты
отдельными редакциями и сохранённые результаты — эндпоинты под `GET|POST /api/jobs/{id}/…`;
формы ответов сверять с `app/static/ui.js`, не угадывать.
Доступ к распознаванию: активная подписка (5 €/мес, первая неделя бесплатно), промокод
или админ-выдача; оплата через Stripe магазина store.dieza.net; единый вход dieza.net
(одна таблица пользователей, одна сессия на `.dieza.net`).

## Команды
- Сборка: `make build` → `bin/api`, `bin/worker`.
- Полная проверка: `OMR_TEST_DATABASE_URL='postgres:///dieza_omr_test?host=/tmp&port=5433' make check`
  (go build + go vet + тесты + HTTP smoke на изолированной схеме). Нужны CGO, Poppler,
  Verovio, ONNX Runtime (`ORT_SHARED_LIBRARY_PATH`).
- `make test` без `OMR_TEST_DATABASE_URL` пропускает PostgreSQL-интеграцию и НЕ заменяет `make check`.
- `go build`/`go vet` запускать из `go/`, не из корня (корневого go.mod нет).
- Оценка качества: `cd go && go run ./cmd/evaluate ACTUAL.musicxml REFERENCE.musicxml`.
- Миграции отдельно от замены бинарника: `make migrate mode=status` (read-only), apply
  только недостающих, с `ON_ERROR_STOP=1`; новые миграции — отдельный шаг от выкладки.
- Предварительный smoke инференса: `go run ./cmd/omr-prof <page.png>` из `go/`
  с `ORT_SHARED_LIBRARY_PATH` и `OMR_MODEL_PATH` — это smoke модели, не замер качества.
- Выкладка: бинарники собираются с CGO (onnxruntime_go — только cgo; одного
  `GOOS=linux` недостаточно, нужен кросс-компилятор, см. skill dieza-omr → references/deploy.md).
  Порядок на хосте: копия текущего `bin/api` в `api.prev`, замена, проверка
  systemctl is-active и `/health`. Скрипты `deploy/deploy.sh`/`rollback-server.sh`
  описывают соглашение `releases/`+`current`, которого на хосте нет — следовать фактическому
  плоскому лэйауту, перепроверив его по SSH перед каждой выкладкой.

## Конфигурация (окружение)
`OMR_DATABASE_URL`, `OMR_SESSION_KEY` — обязательны; `OMR_STORAGE_PATH` (общее хранилище),
`OMR_PORT` (8142), `OMR_STATIC_DIR` (абсолютный путь к `app/static`), `OMR_MODEL_PATH`
(по умолчанию `models/dieza-unet-v3.onnx`; на проде сейчас v6), `ORT_SHARED_LIBRARY_PATH`,
`OMR_SECRET`, `OMR_SSO_SECRET`, `OMR_DIEZA_URL`. Секреты на сервере — только `/opt/dieza-omr/.env`.

## Правила проекта (не нарушать)
1. Только Go и PostgreSQL; обучение моделей тоже на Go; свои модели, чужих весов нет.
2. Ноты никогда не исправлять руками в результате — чинится движок, сравнение с независимыми
   проверенными эталонами (`testsets/*/ground_truth/`).
3. Данные никогда не удалять жёстко; удаление пользователя — только с явного согласия владельца.
4. Секреты только в `/opt/dieza-omr/.env` на сервере; в код и чат не вставлять.
5. Задача не завершена, пока изменение не окажется на проде и живая проверка не пройдена
   (systemctl is-active, /health, journal с новым EngineVersion, curl https://omr.dieza.net/health).
   Локальная зелёная сборка — не результат.
6. Контракт API определён `app/static/ui.js` — читать его до изменения эндпоинтов.

## Качество
Замер — только `cd go && go run ./cmd/evaluate ACTUAL.musicxml REFERENCE.musicxml`
против проверенного эталона из `testsets/<set>/ground_truth/`; результаты и провенанс —
в `docs/quality-log.md`. Строка journal «N measures, 0 mismatched voices» — НЕ метрика
качества (она одинакова у хорошего и обваленного прогона). Любая смена модели или движка
гейтится замером до и после на одном и том же эталоне.
Первый верифицированный baseline: «Сосна — Танеев» (`testsets/choir/`, 4 партии, 100 тактов,
449 нот; `testsets/choir/scores/sosna-taneev.pdf` + `testsets/choir/ground_truth/sosna-taneev.musicxml`).
Лучшая измеренная конфигурация — revert + v6: ноты 331/450, такты 72/100;
критерий пригодности — 100% тактов. Пороги/гейты без подтверждения `evaluate` не выкладывать:
сломанный гейт ad7467a ронял распознавание до 34/574, хотя ручная сверка первых тактов
выглядела нормально. Обучение на Go пока не реализовано: `train` даёт только
`-check-data` и `-synth-musicxml`; пар изображение/маска в `ml_data/` нет.
Требования к движку (docs/music-requirements.md): валидация суммы длительностей такта,
смены размера и тональности по ходу произведения, случайные знаки при каждой ноте,
безразмерные песнопения (no-meter экспорт существует).

## Карта документации (docs/)
| Файл | Что внутри | Статус |
| --- | --- | --- |
| `docs/TASK omr.md` | живое задание: правила, сервер, команды, критерий приёмки | актуально — первоисточник правил |
| `docs/ARCHITECTURE.md` | архитектура, БД, фаза 7; верхняя часть актуальна, ниже — архив Python-эпохи | актуально частично |
| `docs/GO-MIGRATION-PLAN.md` | карта переноса Python→Go, итог: единственный движок dieza+ml | актуально — текущая инициатива |
| `docs/music-requirements.md` | требования владельца к движку (22.11.2026): смены размера/тональности, безразмерные песнопения | актуально |
| `docs/go-training.md` | реальный статус обучения: только preflight и синтетическая пара, backward нет | актуально |
| `docs/quality-log.md` | журнал замеров: baseline «Сосна», разбор обвала ad7467a, выбор v6 | актуально (append-only) |
| `docs/omr-spec.md` | полное ТЗ (1517 строк), 41 раздел | актуально как целевое ТЗ |
| `docs/PLAN.md` | продуктовый план, ориентир musescore.com, нотная грамматика | актуально как контекст |
| `docs/lexicons.md` | словари/языки OCR; концептуально верно, пути к Python-файлам эпохи app/dieza_ml (историческое имя пакета) устарели | частично устарел |
| `docs/ACTION-PLAN.md` | актуальная шапка фазы 7 + устаревший план от 14.11.2026 | частично устарел |
| `docs/roadmap.md` | план версий 0.1–0.4, упоминает Audiveris как рабочий инструмент — ИСТОРИЧЕСКОЕ, отвергнут | частично устарел |
| `docs/MASTER-PLAN.md` | генеральный план v1.0 от 18.10.2026 (809 строк): паспорт, сквозная модель, слой знаний | историческое — сверять с GO-MIGRATION-PLAN.md |
| `docs/custom-omr.md` | Python-модуль app/custom_omr/layout.py, проверка геометрии | ИСТОРИЧЕСКОЕ — Python удалён из продукта |
| `docs/own-engine.md` | Python-ядро OMR pipeline (custom_omr) | ИСТОРИЧЕСКОЕ — перенесено в go/internal/ |
| `docs/engine-audit.md` | анализ Audiveris/PhotoScore, планы форка Audiveris | ИСТОРИЧЕСКОЕ — Audiveris отвергнут владельцем |
| `docs/arkhangelsky-training.md` | учебный пример разметки головок (OpenCV RTrees) | историческое/частично — метки в corpus/verified/ ещё существуют |
| `docs/verification.md` | проверка прототипа 28.09.2026, Python-контейнер, версии 0.2–0.3 | ИСТОРИЧЕСКОЕ |
| `docs/release-readiness.md` | runbook выкладки: миграции, preflight, выпуск/откат | устарел в фактах о хосте (нет current/releases), дисциплина миграций из него полезна |
| `docs/source-inventory.json` | JSON-инвентарь исходников | устарел — последняя правка в коммите 9afe0eb, до Go-миграции |

Правило чтения: документ из строки «историческое» или «устарел» не переносить в agent.md
как действующий факт; при расхождении документа с репозиторием или живым продом верить
репозиторию и проду.

## Подводные камни
- `make check` из корня; `go build` из `go/`.
- Двойные реализации: перед изменением функции искать её реальных вызывателей
  (grep по вызовам вне _test.go) — в репо были близнецы-обёртки ONNX (`ort_predict.go`
  против `onnx.go`) и осиротевшие пакеты; живой путь — `dieza.RunPages`.
- Смена масштаба изображения ломает соседние детекторы с захардкоженными пиксельными
  диапазонами — при любом рескейле грепать пороги всей семейства детекций
  (реальный случай: рескейл обнулил `FindStaves` из-за диапазона «6..18px»).
- Значение 0 валидно: Python `if x is not None` не превращать в Go `if x != 0`
  (указатель или ok-флаг) — иначе легальная нота на средней линии теряется.
- Словарь Python→`map[string]any` на границе модулей: переносить ВСЕ ключи, не только
  известные скаляры — недостающий ключ молча даёт нулевое поле
  (реальный случай: `Header.Lines` опустела, и рендер терял строки композитора).
- Порог/гейт без подтверждения `evaluate` не выкладывать — юнит-тест гейта не ловит
  каскадный обвал сборки (ad7467a).
- Новый .go-файл может собираться, vet-иться и проходить свои тесты, будучи ни к чему
  не подключённым — перенос тут идёт снизу вверх, сироты в промежуточном состоянии нормальны.
- Не доверять самоотчётам подзадач и строкам журнала worker как метрикам: числа
  перепроверять первоисточником (`evaluate`, файл результата, SQL).
- Модель `dieza-unet-v6.onnx` в `models/` существует локально как untracked-файл —
  не коммитить бинарники весов; выкладка весов — через `/opt/dieza-omr/models/` на хосте
  и правку `.env` (только с замером до/после).
