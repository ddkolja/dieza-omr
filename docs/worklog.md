# worklog.md — журнал хода работ

**Здесь только ход работ:** что сделано, в каких коммитах, что выложено на прод, какие запуски и бэкапы. Это хронология, а не список проблем.
Проблемы, баги и замечания (открытые и закрытые, причины, статусы) — **только в `docs/trouble.md`**. Не смешивать: новая работа — строка сюда (с коммитом и выкладкой), новая проблема или её закрытие — в `trouble.md`; при закрытии бага в `trouble.md` указывать коммит, а здесь — что именно сделано.

### Сессия 2026-11-29 (всё, что менялось)

**Доделка плана миграции на gobatis**
- Переключатель промо в админке: `go/internal/api/admin.go` принимает `active` = `true` или `1`; тесты `jobs_flow_test.go` (true/false).
- Таблицы биллинга: `migrations/006_billing.sql` (+ `atlas.sum`) — `stripe_subscription`, `appstore_receipt` с индексами; тесты `admin_billing_test.go` упрощены, тест «падает без таблиц» удалён.
- Игнорируемые ошибки `CompleteRun`: в воркере (`worker.go`, `external.go`) все вызовы идут через `w.complete(...)`, ошибка пишется в лог.
- `TestSmoke`: падал из-за пустой фикстуры (`three-pages.pdf`, «no systems found»); добавлены `testsets/fixtures/smoke-score.pdf`, `uploadFixture`, `smokePDF`. ONNX Runtime: на локальной машине нужен `brew install onnxruntime` и `ORT_SHARED_LIBRARY_PATH`, записано в `AGENTS.md` и `docs/TESTING.md`.
- `go/cmd/probev36/` закоммичен; добавлен режим `PROBE_CHORDS` (`printChords`).
- Временный открытый доступ к OMR: `OMR_OPEN_ACCESS=1` (`db.go`, `access.go`, `cmd/api/main.go`, тест `TestOpenAccessEntitlesEveryone`); включён на проде в `/opt/dieza-omr/.env` (бэкап `.env.pre-openaccess`). Закрыть — T-access.
- Записано: «Сосна» на проде распознаётся идеально (владелец подтвердил; не переспрашивать, не ухудшать) — `AGENTS.md`, `docs/quality-log.md`.

**Серия 1 замечаний «Ныне отпущаеши» (движок, коммит `0fbe8c5`, воркер на проде)**
- Динамика: `looksLikeDynamicWord` (`ml/lyrics_attach.go`) — рамка «mf» больше не читается как слог «ту».
- Акценты: новый `ml/marks_accent.go` (`FindAccents`), `Chord.Accent`, вывод `<articulations><accent>` в MusicXML.
- Лиги (`ml/curves.go`, `curves_debug.go`): мост через апекс для дуг, разорванных линией стана; стаб-фрагменты; правило длинной прямой; ослабление парования вилок; защита дна дуги от принятия за линию стана; исправлен `continue slurLoop` (терялись лиги после первой завязки в системе); запасной поиск конца лиги (сторона 2/3).
- Бас (`ml/symbols_extract.go`, `dieza/events.go`): присоединение «осиротевшей» полой головы октавного удвоения; `mergeInvertedOctaveSplit`; исправлено раздвоение аккорда из двух целых нот на два голоса (каждый получал обе лиги).
- Шапка: `creditFontPt` — заголовок 19 пт, композитор 11 пт (занижение ≈14% у жирных строк).
- Тесты: `ml/marks_accent_test.go`, `ml/curves_test.go`, `dieza/events_test.go`, `dieza/credit_font_test.go`, `ml/testdata/word-mf.png`, `word-ny.png`.

**Серия 2 замечаний (22 пункта): сделана текстовая часть**
- `a503e71` — `ml/lyrics_lines.go`: смена письменности строки слогов требует `known >= 0.6` (конец латиницы «pa es»); отладка `DIEZA_DEBUG=7`.
- `7e6ce5c` — `ml/marks.go`: слово-обозначение не дальше 3.5 интервала от стана; нечёткое совпадение — уверенность OCR ≥ 60 и ключ ≥ 4 букв (конец `sim.`, `b.ch.`, `Anime`, `a tre`).
- `25729ee` — `ml/lyrics_ocr.go`: `mergeSplitRows` склеивает разрезанные строки слогов (конец лишнего куплета 2 и тире под басом).
- Остальные пункты серии 2 — в «Открыто».

**Выкладки на прод (все через `sniper`)**
- Воркер с правками серии 1 (бэкап `worker.pre-nyne-20261129-2017`).
- Воркер с правками текста (бэкап `worker.pre-lyrics-20261129-2232`); дамп БД `/var/backups/dieza-omr/dieza_omr.pre-run111.dump`.
- API + воркер после слияния правок Эрика (бэкапы `api.pre-juice-20261129`, `worker.pre-juice-20261129`).
- Воркер `7faa611` через новый `deploy/prod-deploy.sh` (бэкап `worker.pre-7faa611`).
- Тестовые запуски на проде: 111 (текст, 40 тактов) и 113 (после juice, вывод побайтно равен 111).

**Слияние правок Эрика (er.ivanov)**
- Слой БД переписан с gobatis на juice (XML-мапперы `go/internal/db/queries/mappers/*.xml`, сервисный слой `internal/service`), удалён `third_party/gobatis`; воркер копирует картинки средствами Go; правки `docs/tarable.md`, `docs/DATABASE.md`; удалены `docs/GOBATIS-MIGRATION.md`, `MIGRATIONS-PLAN.md`, `PLAN.md`.
- `ad53c3a` — `TestJuiceSpike` переведён на `dbtest.Open` (падал на пустой схеме).

**Процесс и правила**
- `docs/trouble.md` — единый реестр багов (правило в `AGENTS.md`; `docs/nyne-fix-plan.md` удалён).
- `deploy/prod-deploy.sh` и раздел «Выкладка на прод» в `AGENTS.md` (`943e28d`): выкладка только из `origin/main`, только скриптом.
- Правило «результат считается только по проду» (`AGENTS.md`, память).
- Проверено: `pdftoppm` на сервере есть (`/usr/bin/pdftoppm`, poppler-utils 26.01.0, работает от `ubuntu`).

**Эталоны**
- `reference/viskov-heruvimskaya-pesn.musicxml` — второй эталон от владельца («Херувимская песнь», А. Висков, экспорт Sibelius 25.4.0, MusicXML 3.0, кодировал Nikolai, 2026-09-30); добавлен в репозиторий. Первый эталон — `reference/sosna-reference.musicxml`.

### Реорганизация документов (2026-11-29, вечер)
- `docs/trouble.md` пересобран: сводка по группам, все проблемы в одном месте (в т. ч. 26 архитектурных пунктов Эрика из `docs/tarable.md` со статусами), закрытое с коммитами (P0-1 и P0-6 — `4486e15`).
- Журнал работ вынесен из `trouble.md` в этот файл; правило «проблемы — в `trouble.md`, ход работ — в `worklog.md`» записано в `AGENTS.md`.
- В шапку `docs/tarable.md` добавлена ссылка на `trouble.md` как единый реестр.
- Эрик не видел `trouble.md`: файл есть в `main` (с `7faa611`), но его ветка `erik` старая — нужно `git pull origin main`.
- `docs/trouble.md` переписан по формату «проблема / как решаем / статус» (62 записи: серия 2 «Ныне отпущаеши», остатки серии 1, прочее, архитектурные пункты Эрика); исправленные остаются на месте, раздел «Закрыто» убран.

### Динамика `f` (T-10) и `p` (T-23)
- Причина потери `f`: высота рамки 54 px (2.7 интервала) выше фильтра 2.6 в `FindMarks`. Исправление: `maxDynHeightIL = 3.0` (`ml/lyrics_marks.go`); локально сопрано и тенор получили `f` в такте 21, «Сосна» побайтно не изменилась.
- Пробовал и отбросил: достройку динамики по соседним партиям (сдвиги ±34 px, обрезка, морфологическое открытие 4×4) — альтовое `f` слито с лигой, оценка скелета 0.56 < 0.8; код удалён.
- T-23 (`p` у тенора, такт 8): достройка по соседям даёт 0.50–0.57 — не решено.

### CI/CD (2026-11-29, вечер)
- Аудит (только чтение): общий сервер Ubuntu 26.04, ~30 сервисов других проектов, docker (turnik), два PostgreSQL (17 на :5432, 19 на :5433, OMR на 19), OMR — systemd + Go-бинарники без docker, `fail2ban` (sshd), ufw (только OpenSSH+веб), SSH только по ключам; GitHub: приватный репозиторий, Actions включены, токен `repo`+`workflow`, секретов и окружений нет, защита ветки недоступна (бесплатный тариф).
- Добавлено: `.github/workflows/ci-cd.yml`, `rollback.yml`; `deploy/ci/{ci-deploy.sh,ci-entry.sh,setup-server.sh,migration-lint.sh}`; `docs/CICD.md`; `CLAUDE.md`; раздел «CI/CD и выкладка на прод» в `AGENTS.md`.
- Сервер (аддитивно): пользователь `omr-deploy` (id 1001, пароль заблокирован), `/etc/sudoers.d/omr-deploy` (только `ci-deploy.sh deploy|rollback|status`), `/opt/dieza-omr/deploy/` (root), ключ `restrict,command=ci-entry.sh` в root-владельном `authorized_keys`. Существующие сервисы, nginx, `.env`, чужие проекты не менялись.
- Инцидент: из-за ошибки в моей команде (zsh не разделил список опций ssh) ушло несколько отказанных попыток входа, `fail2ban` забанил IP владельца на время бана; больше не повторять (правило 9 в `AGENTS.md`). `visudo` отклонил первую версию sudoers (`requiretty` не поддерживается), строка убрана до установки.
- Первый push в `main` (`e691a02`): test, smoke, build — зелёные; deploy — красный: на сервере пакет принят и проверен, дамп БД `predeploy-e691a02-20261130-002359.dump`, миграций нет, бинарники заменены, **автоматический откат сработал** (прод остался здоров: локальный `/health` 200, снаружи 200), но проверка публичного URL с самого сервера даёт 403 → ложный провал и запись `BROKEN` в `deployed.log` (T-ci4). Исправлено (loopback+Host), серверный скрипт переустановлен.
- CI: ONNX Runtime берётся из PyPI (`onnxruntime==1.32.0`, как на проде: репозиторий microsoft/onnxruntime по API недоступен), Verovio собирается из `cmake/` (версия 6.4.1) и кэшируется.
