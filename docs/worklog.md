# worklog.md — журнал хода работ

**Здесь только ход работ:** что сделано, в каких коммитах, что выложено на прод, какие запуски и бэкапы. Это хронология, а не список проблем.
Проблемы, баги и замечания (открытые и закрытые, причины, статусы) — **только в `docs/trouble.md`**. Не смешивать: новая работа — строка сюда (с коммитом и выкладкой), новая проблема или её закрытие — в `trouble.md`; при закрытии бага в `trouble.md` указывать коммит, а здесь — что именно сделано.

### Сессия 2027-01-02 (новая модель на проде)

- **`171e402` на проде** (Actions, `deployed.log` 09:09 МСК): восстановление станов с линией «Прочее» (`T-staff-other`).
- **Модель на проде: `dieza-unet-v6` → `dieza-unet-v7.0-lowres-e07`** (`/opt/dieza-omr/models/dieza-unet-v7.0-lowres-e07.onnx`, SHA-256 `acbe2667…`) по решению владельца: последняя обученная модель всегда ставится на прод. Изменена только строка `OMR_MODEL_PATH` в `.env`, перезапущен `dieza-omr-worker` без активных запусков, `/health` 200. Замеры — `docs/quality-log.md`, потеря качества — `T-v7-dots`.
- **Откат:** вернуть `OMR_MODEL_PATH=/opt/dieza-omr/models/dieza-unet-v6.onnx` (бэкап `.env.pre-v7-20270102-133240`) и `systemctl restart dieza-omr-worker`. В репозитории, тестах и CI остаётся v6.

### Сессия 2026-12-29 (модель сегментации в репозитории = модель на проде)

- `models/dieza-unet-v3.onnx` заменена на `models/dieza-unet-v6.onnx` (SHA-256 `d33f2bcc…`, совпадает с файлом на проде). Прод работает на v6 с 24 ноября 2026, в репозитории и CI до этого дня оставалась v3. Путь по умолчанию (`ml.DefaultModelPath`), тесты и документация указывают на v6; из `.gitignore` убрано правило, скрывавшее новые `models/dieza-unet-v*.onnx`. На проде модель и `OMR_MODEL_PATH` не менялись.

### Сессия 2026-12-19 (прод: nginx, `omr-gc`, отключение `OMR_OPEN_ACCESS` и удаление `OMR_SECRET`)

- **Nginx на проде (`vps-2645b6d6`, `/etc/nginx/sites-available/omr.dieza.net`):** аудит выявил прод-настройки `'wasm-unsafe-eval'` в CSP и `location ^~ /static/vendor/`, которых не было в `deploy/nginx.conf`. Создан бэкап `.bak-20261219-222304`, обновлены только зоны и `/api/` блоки (`omr_upload` `12r/m` burst 15, `omr_job` `60r/m` burst 30), `nginx -t` и `systemctl reload nginx` успешны, loopback `/health` (`200`), `/static/vendor/` (`immutable`, `'wasm-unsafe-eval'`), журналы без ошибок.
- **Синхронизация репозитория и `omr-gc` (`235f997`, Actions `50529612222`):** в `deploy/nginx.conf` добавлены `'wasm-unsafe-eval'` и `/static/vendor/`; `omr-gc` добавлен в `.github/workflows/ci-cd.yml`, `Makefile` и `docs/CICD.md`. Все 5 job CI/CD зелёные; на проде `/opt/dieza-omr/deployed.log` = `235f997 deploy`, `/opt/dieza-omr/bin/omr-gc` установлен и отвечает на `--help`.
- **`.env` на проде (`/opt/dieza-omr/.env`):** по решению владельца сделан бэкап `.env.bak-20261219-230159` (`-rw-------`), удалены `OMR_OPEN_ACCESS` (`T-access` перенесён в `trouble-archive.md`) и устаревшая `OMR_SECRET` (`OMR_MODEL_PATH` сохранена — используется `ml.ResolveModelPath` и `lyrics_lex.go`). Выполнен `systemctl restart dieza-omr-api`: сервисы `active`, `/health` (loopback и внешний) — `200`, предупреждения `OMR_OPEN_ACCESS=true` и ошибок в журнале нет. Регрессионный тест `TestSessionKeySigningAndRejectsForgedSecrets` в `go/internal/api/auth_security_test.go` оставлен намеренно — он проверяет, что куки/state, подписанные старым `OMR_SECRET` или пустым ключом, отклоняются с `401`.
- **Вывод `dieza-sso` / `sso.dieza.net` и перевод `dieza.net` + `games.dieza.net` на `auth.dieza.net` (`goauth`):** удалены `sso.dieza.net` (nginx, certbot, `/etc/hosts`, `/var/lib/dieza-sso`, `/var/backups/dieza-sso`, пользователь `sso-deploy`, `OAUTH_SSO_*` в `/opt/dieza-auth/.env`, `OMR_SSO_LEGACY_ISSUER` в `/opt/dieza-omr/.env`), починен `/usr/local/bin/dieza-backup.sh` (бэкапы `dieza_omr` и `dieza_auth` восстановлены). Зарегистрированы PKCE-клиенты `dieza-wp` и `games-web`; установлен `dn-oidc.php`, обновлён `dn-profile.php` и `tFI_snippets` (`id=6`, `id=8`); `goroda-web` переведён на `games-web` OIDC (legacy `/api/auth/*` закрыты `410`); удалены `dn-sso-bridge.php`, `dn-omr-access.php`, `sid=` из кэша nginx, `OMR_SSO_SECRET` и `DIEZA_SID_SECRET` из `/opt/dieza-omr/.env`; поправлен `Cache-Control` в `wp-config.php`, `dn-profile.php` и `auth.dieza.net` nginx. Сводная схема сохранена в `docs/AUTH_AND_DEPLOY.md`.

### Сессия 2026-12-18 (интеграция фиксов архитектуры, безопасности, БД, CI и тестов — реестр Эрика, без выкладки на прод)

- **P1-15 (`e4a4647`)**: 6 крупных файлов движка (`ml/symbols_extract.go`, `dieza/musicxml.go`, `dieza/pipeline.go`, `ml/curves.go`, `ml/marks.go`, `dieza/service.go`) разбиты по ответственности на 25 файлов (≤ 553 строк) без изменения поведения; `test/sosna_eval` зелёный.
- **P1-10, P2-6, P2-7, P2-10 (`7bfdc31`)**: `Makefile` (`build`) синхронизирован на `api`, `worker`, `omr-bars`; `deploy/nginx.conf` разделён на `omr_upload` (12r/m) и `omr_job` (60r/m) только на мутирующие методы; удалён `.dockerignore`; обновлены `chi/v5` v5.5.0, `pgx/v5` v5.13.0, `x/text` v0.45.0; добавлены `deploy/ci/{staticcheck,govulncheck}-gate.sh` с baseline, `.github/workflows/ci-cd.yml` и `make lint`, отчёт `docs/ci-audit-report.md`.
- **P0-5, P1-11, P1-16, P2-2, P2-5, P2-11 (`a5c5c39`)**: добавлен reclaim зависших задач (`runs.reclaim_stale`, `DefaultRunLockTTL = 30m`) в `DequeueRun`, уникальный `workerID` (`hostname-pid`) в `cmd/worker`; частичный индекс `run_running_locked_at_idx` и проверка `EXPLAIN` (`TestDequeueUsesPartialIndexExplain`); `COMMENT ON` в `schema.hcl`/`schema.sql` на неиспользуемые ML-таблицы/поля и внешние ссылки + `dataset.find_orphans` / `TestSchemaOrphansAndComments`; `scores.export_path_by_index` привязан к `target_run` (+ `?run_id=`); `tokenToucher` с дебаунсом и `(*Service).Close()`.
- **P0-4, P0-10, P0-11, P1-7, P1-8, P1-9 (`5d9384e`)**: согласован контракт `apple/ScoreOMR/` и `go/internal/api/` (`POST /api/auth/apple`, `GET /api/jobs/{id}/review/{index}`, `DELETE /api/me`, `X-Dieza-AppStore`, `GET /auth/login?app=1`, `newToken`); добавлена защита от login CSRF в Apple-входе (`GET /auth/apple`, `omr_apple_state`, проверка HMAC/TTL/nonce); обработка коллизий `UNIQUE(dieza_uid)` (`ErrDiezaUIDTaken`, `ReleaseDeletedDiezaUID`, привязка в `AccountByIdentity`); проверка JWS/x5c от Apple Root CA - G3 в `/api/appstore/notify`; оставшиеся URL/пути/секреты (`OMR_STATIC_DIR`, `OMR_DIEZA_PROFILE_URL`, `DIEZA_SID_SECRET`, `STRIPE_*`, `APPSTORE_*`, `TELEGRAM_BOT_TOKEN` и др.) перенесены в `config.go`/`config.yaml`/`.env.example`/`docs/TESTING.md`.
- **P1-3, P1-4, P1-5, P1-6, P1-14, P2-1, P2-3, P2-4 (`c291044`)**: вынесены `filestore.{IsPDFByMagic,CopyFile}`, `internal/media` (декодирование PNG/JPEG/TIFF/WebP и превью без `cp`/`convert`), `ml.{ResolveModelPath,CheckModelAvailable}`; удалены `ml/ort_predict.go` и `config.ModelPath`; удалена мёртвая стадия `confirm` из API/service/db/ui.js; прокинут `ctx` в `ml.PredictONNX` и `ml.Close()` на shutdown; убраны `panic()` из `knowledge.go`, введён `Server.respondInternalError` и `slog` в `worker/`/`api/`; потоковый `upload.go` через `MaxBytesReader` + `Sync` + `os.Rename`; добавлены `filestore.GC` и `cmd/omr-gc`.
- **P1-13 (`e5951b3`)**: добавлены `omr_test.go`, `service_coverage_test.go`, `worker_coverage_test.go`, `api_coverage_test.go`.
- **Пост-интеграционные доработки**: обновлена `golang.org/x/image` до `v0.45.0` (устранены 7 CVE по `govulncheck`); удалена мёртвая `verifyAppStoreReceipt`/`appStoreSharedSecret`; добавлены `defer svc.Close()` в `service_coverage_test.go`; исправлены `w.complete` (`context.WithoutCancel`), `oidc_handlers.go` (`slog` вместо `log.Printf`), `apple_contract_test.go` (`sha256`), `service_coverage_test.go` (`SetAdmin`/промокод); проверены `atlas schema diff` (`Schemas are synced`), `deploy/ci/schema-lint.sh`, `staticcheck-gate.sh`, `govulncheck-gate.sh`, `go vet ./...`, `go build ./cmd/api ./cmd/worker ./cmd/omr-bars ./cmd/omr-gc` и полный `go test -count=1 -cover ./...` на одноразовом PostgreSQL 18 (`C.UTF-8`, `OMR_RUN_SMOKE=0`) — все пакеты зелёные (`omr` 99.7%, `config` 97.4%, `api` 75.1%, `service` 73.5%, `db` 75.6%, `worker` 55.9%).

### Сессия 2026-12-05 (SSO: OMR как OIDC-клиент, ветка `feat/sso-oidc`, не в `main`, прод не затронут)

- Конфиг: `OMR_SSO_MODE=legacy|oidc` и параметры клиента (`config.go`, `config.yaml`, `.env.example`; секрет клиента только из env) — `7142a4a`.
- `go/internal/auth/oidc.go` + тесты: discovery с кэшем, PKCE S256, обмен кода, проверка ID/access JWT по JWKS (только RS256, iss/aud/exp/nonce, перезапрос JWKS по новому kid не чаще раза в минуту) — `ba968f2`.
- `service.AccountByOIDC` + SQL `find_identity_email`, `update_identity`: вход по `('sso', sub)`, склейка только по подтверждённой почте, гонки первых входов — `cb4b5b4`.
- Хендлеры `/auth/login`, `/auth/callback`, logout через `end_session`, Bearer access-JWT, редирект `withAuthPage` на `/auth/login`; в режиме oidc `sid`/`dn_sso` не принимаются (код в `legacy_sso.go`); страница входа — одна кнопка — `1b296eb` и следующий коммит.
- Прод 2026-12-05: `e9d8a32` выложен в legacy; импорт идентичностей в SSO для двух настоящих аккаунтов (владелец — аккаунт 3, Erik — аккаунт 15; `account_identity ('sso', uuid)`), дампы `/var/backups/dieza-omr/dieza_omr-pre-sso-import{,2}-*.dump`, `/var/backups/dieza-sso/`; в `/opt/dieza-omr/.env` добавлены `OMR_SSO_MODE=oidc` и `OMR_SSO_CLIENT_SECRET` (бэкап `.env.pre-sso-oidc`), `dieza-omr-api` перезапущен, `/auth/login` ведёт на sso.dieza.net. Откат: вернуть `.env.pre-sso-oidc`, рестарт api.
- 2026-12-05: Telegram в SSO — отдельный бот `ssonikupbot` (домен `sso.dieza.net`, токен только в `/opt/dieza-sso/.env`; старый бот игр не используется). Вход владельца через Telegram на omr.dieza.net проверен. Сервер OMR получал от Cloudflare 403 (challenge) на `sso.dieza.net/oauth2/token` — в `/etc/hosts` сервера добавлено `127.0.0.1 sso.dieza.net` (бэкап `/etc/hosts.pre-sso`). SSO: починена отправка почты через локальный postfix (`10a502a`).
- Проверено локально: `go vet ./...`, `go test ./...` с `OMR_TEST_DATABASE_URL` — зелёные. На прод не выкладывалось; включение `oidc` — по плану фазы 8 в согласованное окно.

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
- Вторая выкладка (`c86c869`): на сервере «ГОТОВО» (дамп `predeploy-c86c869-20261130-003204.dump`, миграций нет), job красный из-за шага «Публичный health-check» с раннера GitHub (внешний `/health` оттуда не 200). Шаг заменён на `status` по SSH (версия + сервисы active), внешний код — информационно.
- Третья выкладка (`f745b52`): весь пайплайн зелёный (test, smoke, build, deploy, notify). Проверка на проде: запуск 115 — 40 тактов, слов-обозначений нет, куплета 2 нет, `f` в такте 21 у P1 и P3, `mf` 1/9/16, `p` 8 (T-10 частично закрыт; альт и T-23 открыты).
- Пайплайн не запускается на коммитах, меняющих только `docs/**`, `**/*.md`, `reference/**`.
- Локальная копия приватного ключа деплоя удалена; ключ только в GitHub Secrets (`DEPLOY_SSH_KEY`).

### Слияние `CLAUDE.md` в `AGENTS.md` (2026-11-30)
- `CLAUDE.md` удалён: уникальных правил в нём не было (контроль Actions, запрет ручной выкладки, авто-откат, expand/contract, секреты, общий сервер, результат только по проду уже в `AGENTS.md`); в шапку `AGENTS.md` добавлено «перед работой прочитать AGENTS.md, trouble.md, CICD.md».
- В `AGENTS.md` восстановлены факты, выпавшие при переписывании раздела выкладки: `OMR_OPEN_ACCESS=1` и способ закрыть, рабочий рецепт ручного `pg_dump` (`sudo -u postgres … | sudo tee`), проверка активных запусков перед ручным перезапуском воркера, запрет боевого cookie, локальный `make check`/ONNX Runtime; где применяются миграции на проде.
- Исправлены ошибки: «распознованию» → «распознаванию», сломанная скобка в конвенции md-файлов, ссылки на `CLAUDE.md` в `docs/CICD.md` и `docs/trouble.md` убраны.

### Аудит P0-2 «Apple-вход» (2026-11-30)
- Перечитан код входа на `main` (`6ca4b1b`): баг не исправлен; уточнена механика — `service.AccountByDiezaUID` при промахе создаёт аккаунт, поэтому возвращающийся пользователь попадает в зомби `dieza_uid=0`, а ошибка `UPDATE` только логируется. Та же коллизия возможна через Telegram (тот же `dieza_uid`).
- `docs/trouble.md`: P0-2 расширен (механика, решение через `account_identity(provider, subject)`, ограничение по уже существующим Apple-аккаунтам), добавлены P0-9 (гонка в кэше Apple JWKS → `fatal error`, паники на форме токена) и P0-10 (`state`/`nonce` не проверяются → login CSRF); сводка обновлена: 49 открыто / 9 частично / 10 исправлено / 68 всего.
- `docs/tarable.md`: те же пункты и уточнённые факты. Код не менялся; масштаб на проде не проверен (с этой машины `ssh sniper` не резолвится).

### Ключ входа по провайдеру: миграция 007 (2026-11-30)
- `migrations/007_account_identity.sql`: таблица `account_identity(account_id, provider, subject, email, email_verified, created_at, last_login)`, `PRIMARY KEY (provider, subject)`, `UNIQUE (account_id, provider)`; `account.dieza_uid` стал NULL-допустимым (остаётся ключом SSO dieza.net); бэкфилл существующих аккаунтов dieza.net (`dieza_uid` 1…999999999) — точно и без потери данных.
- `atlas.sum` пересчитан (`atlas migrate hash`; atlas v1.4.3 скачан во временный каталог, локально не установлен) и сверен с blob-версиями файлов из `HEAD` — то есть с тем, что уедет на сервер; `atlas migrate validate` — ok.
- `docs/DATABASE.md`: схема таблицы, соответствие коду, запись про `account.email` (почта — в `account_identity.email`).
- Код входа не менялся: следующий шаг — слой данных (`GetAccountByIdentity`, создание аккаунта с привязкой) и три хендлера.

### Вход по `(provider, subject)` — P0-2 (2026-11-30)
- Решение владельца: текущие аккаунты — вход через Telegram. Миграция `008` переносит `dieza_uid` в `account_identity` как `provider='telegram'` и очищает `dieza_uid`; `007` остаётся в истории (её разметка `dieza` была неверна и удалена в `008`; на прод уехала деплоем `551f43f`).
- Схема: `account_identity` (`PRIMARY KEY (provider, subject)`, `UNIQUE (account_id, provider)`), `account.dieza_uid` NULL; чтение — `coalesce(dieza_uid, 0)`, чтобы Go-структура осталась `int64`.
- Код: `db.GetAccountByIdentity`, `db.CreateAccountWithIdentity` (одна транзакция; при занятом ключе откат + `ErrIdentityTaken`), `service.AccountByIdentity` (при гонке перечитывает), все точки входа переведены на `(provider, subject)`: dieza (`sid`, `dn_sso`, старый cookie) — UID десятичной строкой, Telegram — его id, Apple — `sub`. `hashString` и `SetAccountDiezaUID` удалены.
- Тесты: `TestAccountIdentity` (db: одинаковый subject у разных провайдеров → разные аккаунты, повторный вход → тот же, 8 параллельных первых входов → один аккаунт), `TestAppleIdentityBySubject` (API: два `sub` → два аккаунта, повторный вход → тот же, Telegram id == UID dieza.net → разные аккаунты).
- `.gitattributes`: LF для всех текстовых файлов, рабочая копия переведена в LF — `atlas migrate hash` локально совпадает с `atlas.sum` в репозитории (раньше CRLF давал `checksum mismatch`).
- Локальная проверка: PostgreSQL 18 (`localhost:5432`), применены `001`–`008` на чистой `dieza_mig_test`, бэкфилл проверен на тестовых строках; `go test ./internal/db/` и `go test ./internal/api/ -run TestAppleIdentityBySubject` — зелёные.
- Не проверено локально: `-race` (на Windows нет cgo/gcc) и полный `make check` с Verovio/ONNX — прогонит CI.

### Кэш ключей Apple — P0-9 (2026-11-30)
- `getAppleJWKS` (map без блокировки → `fatal error: concurrent map read and map write`) заменён на `appleKeysCached`: разобранные `[]appleKey` под `s.appleJWKSMu`, проверка `StatusCode`, ограничение тела ответа, копия среза наружу.
- `verifyAppleIDToken`: `sub`/`n`/`e`/`aud`/`exp` с проверкой типа, `aud` строкой и массивом, обязательный `sub`; битый токен → отказ вместо паники. Тест `TestVerifyAppleIDToken` покрывает валидный токен, `aud` массивом, отсутствие `sub`/`exp`, чужой `aud`/`iss`, просрочку, чужую подпись и мусор.
- `-race` локально недоступен (Windows без cgo); тест гонки — в CI.

### Выкладка `4e111d5` — P0-2/P0-9 на проде (2026-11-30)
- Первая попытка (`808f6a4`) упала в CI на `migration-lint`: в `008` есть `DELETE FROM` без маркера. Добавлен `-- ci:allow-destructive` с причиной (разовая коррекция данных), `atlas.sum` пересчитан.
- Вторая попытка (`25dd90a`) упала на том же линте: он считает правку уже закоммиченной миграции нарушением («применённые миграции нельзя менять»), хотя `008` на прод не уезжала. Третья выкладка (`4e111d5`, вместе с P0-9) прошла: lint+test, smoke, сборка — зелёные.
- Deploy: дамп `predeploy-*`, «применяю миграции (Atlas)» (007/008), на проде `4e111d5`, оба сервиса `active`; публичный `/health` с раннера GitHub — 403 (информационно, как и раньше).
- Итог: ключ входа `(provider, subject)` и перенос текущих аккаунтов в `telegram` работают на проде; кэш ключей Apple больше не может уронить API.
- Реестры слиты: `docs/tarable.md` (архитектурные проблемы Эрика, с учётом его правок P0-2/P0-9/P0-10) перенесён в `docs/trouble.md`, раздел «Архитектура и безопасность», со структурой Эрика (сводка по ID, P0/P1/P2, Факты/Последствие/Критерий закрытия, порядок исправления) и статусами `trouble.md`; P0-11 приведён к его формату; `tarable.md` удалён, ссылки в `AGENTS.md`, `ARCHITECTURE.md`, `DATABASE.md` обновлены. Номера строк в P1-7 сверены с кодом.
- Создан `docs/trouble-archive.md`: из `trouble.md` перенесены 11 исправленных и подтверждённых на проде пунктов (T-9, T-18, T-21, T-22, T-S1-a, T-ci4, P0-1, P0-2, P0-6, P0-9, P1-12) без сокращений; в `trouble.md` остались открытые/частичные, сводка и чек-лист с пометкой «→ архив». P0-8 остаётся в `trouble.md`: закрыт только в репозитории, ждёт baseline на проде. Правила обновлены в шапке `trouble.md` и `AGENTS.md`.
- Чистка md: удалены устаревшие `agent.md` (правила влиты в `AGENTS.md`, раздел «Правила работы»), `docs/own-engine.md`, `custom-omr.md`, `arkhangelsky-training.md`, `verification.md`, `roadmap.md`, `go/README.md` (устаревшие и исторические заметки), пустой `docs/TASK omr.md`; ссылки в `README.md` и `go/AGENTS.md` обновлены. Вне git удалены временные `.local-data/gomlx-spike/converter.*` и `.pytest_cache`.
- Диагностика входа dieza.net (только чтение прода): причина — cookie `sid` без Domain у сервиса `goroda` и неполный регэксп nginx для OAuth-callbacks; БД OMR здорова (14 аккаунтов с ключами). Записано как P0-12, P0-11 уточнён. Диагноз уточнён по реальному исходнику `/root/goroda-build` (cookie уже с Domain). Выполнено на проде: nginx — обход кэша при `sid` и маршруты OAuth; `goroda-web` пересобран с брендом «Main Access».
- OMR: в шапке добавлен аккаунт (имя и «Выйти» либо «Войти», `app/static/account.js`); `/auth/logout` теперь чистит и `sid`, и `dn_sso` на `.dieza.net` (раньше выйти было нельзя). Тест `TestAuthLogoutClearsSharedCookies`. Разбор: вход в OMR работал (приложение отдавалось владельцу), но состояние входа нигде не показывалось.
- Аудит БД (прод, только чтение) и Go-кода (`go vet`, `-cover`, подсчёты): в реестр внесены P1-13…P1-16 и P2-9…P2-11. Поправка к предположению: в схеме 21 внешний ключ, у всех таблиц есть первичные ключи; проблемы — в тестах, обработке ошибок, размере файлов, мёртвой ML-схеме и данных. Правки кода и БД не вносились.

### Декларативная схема Atlas — T-ci5 (2026-12-04)

- План — `.hermes/plans/2026-12-04_172430-atlas-declarative.md` (rev 3): только Atlas, SSO вынесен в отдельный проект.
- Схема: `schema.hcl` — единственный источник истины (24 таблицы, 163 колонки); `schema.sql` — тот же DDL для `dbtest` и ревью; добавлена `migrations/009_data_migration.sql`, `atlas.sum` пересчитан; цепочка `001–009` заморожена.
- Скрипты: `deploy/atlas-schema.sh` (diff/apply/verify/sql; маскировка URL, `OMR_ATLAS_ROOT`, `cygpath` для Windows, проверки env по режиму), `deploy/ci/schema-lint.sh`, `deploy/ci/data-migrate.sh`; удалены `deploy/atlas-migrate.sh`, `deploy/ci/migration-lint.sh`.
- Автовыкладка `deploy/ci/ci-deploy.sh`: `schema diff` → `schema-lint` → `schema apply --auto-approve` → `data-migrate.sh`; вывод Atlas пишется в файл, код возврата проверяется явно (без `pipefail` конвейер его терял). `deploy/ci/setup-server.sh` ставит `schema-lint.sh`/`data-migrate.sh` и создаёт пустую `dieza_omr_dev`. Аварийные `release.sh`/`deploy.sh`/`runtime-check.sh`/`tests/deploy.sh` переведены на `schema.hcl`, `schema.sql`, `data/`, `atlas-schema.sh`.
- CI: Atlas v0.38.0, проверка `schema.hcl` ≡ `schema.sql`, негативный тест `schema-lint`, bundle с `schema.hcl`/`schema.sql`/`data/`; `Makefile` — `schema-diff/apply/verify/sql`, `data-apply`.
- Приложение: `go/internal/dbtest` применяет `schema.sql`; из `config.go`/`config.yaml` удалены мёртвые `OMR_ATLAS_*`.
- Документация: `docs/DATABASE.md`, `docs/CICD.md`, `docs/ARCHITECTURE.md`, `docs/release-readiness.md`, `README.md`, `AGENTS.md` (корень и `migrations/`), `deploy/atlas/README.md`, `atlas.hcl`; в `trouble.md` уточнён T-ci3 и добавлен T-ci5 (исправлено в репозитории, ждёт прода).
- Проверено локально (Windows, PostgreSQL 18): `go build ./...` проходит — cgo требует `PATH` с `C:\msys64\ucrt64\bin`; Atlas v0.38 собран из исходников (`release.ariga.io` отдаёт 403, GitHub-релиз без ассетов); `schema.sql` — 24 таблицы/163 колонки; `schema.sql` ≡ `schema.hcl`; `001–009` ≡ `schema.hcl`; `data-migrate.sh` — применение, no-op, checksum-конфликт, откат транзакции; `schema-lint.sh` блокирует `DROP COLUMN`/смену типа и пропускает безопасный план.
- Найдены и исправлены по ходу: `psql -c` не подставляет `:var` (data-миграции не работали), потеря кода возврата Atlas/psql в конвейерах, `dev_url` под `set -e`, лишнее требование `OMR_ATLAS_DATABASE_URL` для `verify`.
- Не сделано: коммит, push, выкладка; `go vet`/`go test`, `shellcheck` и полный `tests/migrate.sh` (нет `initdb`/`pg_ctl` в PATH) — за CI.
- Локально: `go build ./...`, `go vet ./...` — чисто; `go test ./internal/config ./internal/dbtest` — ok; `shellcheck -S warning` — чисто; YAML workflow — валиден.
- Выложено на прод (run 47402238577, версия `ee91a38`; коммиты `44dbef2`, `4645ddc`, `ee91a38`): старый серверный `ci-deploy.sh` применил `migrations/009` (`1 migration, 2 sql statements`), перезапуск `dieza-omr-api`/`dieza-omr-worker`, оба `active`; дамп `predeploy-ee91a38-20261204-215451.dump`; публичный `https://omr.dieza.net/health` — 200. Первый run `47401856630` упал на shellcheck (`SC1007` в `atlas-schema.sh`) — исправлено и перезапущено; прод не затрагивался (deploy skipped).
- Новые серверные `ci-deploy.sh`/`schema-lint.sh`/`data-migrate.sh` на прод **не попали**: они ставятся только `deploy/ci/setup-server.sh` (root). Следующая выкладка снова пойдёт через `atlas migrate apply`; для перехода на `schema apply` нужен ручной запуск setup-server.sh администратором.
- **04.12.2026 (позже):** `migrations/001–009` и `atlas.sum` удалены (`983706b`) — прод на ревизии `009`, история DDL остаётся в git; `atlas.hcl` без migration-dir, `schema-verify` сверяет только `schema.sql ≡ schema.hcl`. Добавлены `deploy/psql.sh`, `make psql`, `make sql` (`q=`/`f=`) для произвольных запросов по `OMR_DATABASE_URL`; проверка — `tests/migrate.sh` (`051d66c`).
- Серверные скрипты обновлены **точечно** (без `setup-server.sh`, чтобы не перезаписать `authorized_keys` деплой-ключа): `/opt/dieza-omr/deploy/ci-deploy.sh` (бэкап `ci-deploy.sh.bak-20261204`) и новые `/opt/dieza-omr/deploy/ci/{schema-lint,data-migrate}.sh`; `sh -n` — ок. Переход на `schema apply` проверяется следующей выкладкой.
- **Переход проверен (run 47411131815, версия `051d66c`):** сервер напечатал `схема совпадает с schema.hcl` (`schema diff` → synced), `data-migrate: нет …/data/*.sql`, api/worker `active`, `/health` 200. Первые две попытки упали до изменений (прод не тронут): (1) в `.env` не было `OMR_ATLAS_DEV_URL`; (2) мой `sed` заменил `/dieza_omr` и в имени пользователя — `password authentication failed for user "dieza_omr_dev"`. Исправлено: создана пустая БД `dieza_omr_dev` (владелец `dieza_omr`, `:5433`), `OMR_ATLAS_DEV_URL` собран заменой только имени базы после `@`.
- Найдено и исправлено: `deploy/ci/{schema-lint,data-migrate}.sh` и `deploy/atlas-schema.sh` были в git без `+x` — CI-негативный тест схемы падал с `Permission denied` и ложно считался успешным. Добавлен `+x`, вызов в CI — через `sh`.

### Один движок на сайте (24.12.2026)

- Убраны выбор модели в интерфейсе, `GET /api/engines`, пакет запуска сторонних программ и их обёртки; колонка `run.engine` осталась, схема БД не менялась (`7dab463`).
- Перед этим влит `origin/main` в локальные правки производительности (`e775bf1`); они выложены вместе.
- Проверено локально: `make check`, staticcheck, govulncheck; «Сосна — Танеев» побайтно совпадает с выводом прод-версии `1feb7d4`.
- Выкладка: run 51558944939, на проде `7dab463`; `/health` 200, `/api/engines` 404, api и worker `active`.
- На сервере убраны `OMR_ENGINE_*` из `.env` (копия `.env.bak-20261224`) и `/opt/dieza-omr/engines/`.
- Не проверено: распознавание нового листа через сайт (нужен вход владельца).
