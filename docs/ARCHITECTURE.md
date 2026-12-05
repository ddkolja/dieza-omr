# Архитектура Dieza OMR

> Документ описывает **реально существующий** Go-код в `go/`, а не планы. Даты и версии:
> код — источник правды; при расхождении верно то, что в коде. Ссылки даны в виде
> `go/<файл>:<строка>` относительно корня репозитория. Схема БД и миграции вынесены в
> [DATABASE.md](DATABASE.md).

## 1. Назначение и границы

Продукт распознаёт ноты из PDF, изображений и файлов `.omr` (архив Dieza) и отдаёт
MusicXML/MXL. Границы системы:

- **Внутри:** Go API, Go worker, движок распознавания на Go, запуск собственной U-Net
  в формате ONNX через ONNX Runtime, статический фронтенд `app/static`, схема
  PostgreSQL, скрипты выкладки `deploy/`.
- **Снаружи (не наш код):** единый вход dieza.net (WordPress + Next.js), платёжные
  системы Stripe и App Store, Apple Sign In, Telegram Login, nginx, systemd,
  Poppler (`pdftoppm`, `pdfinfo`), Verovio, ImageMagick (`convert`), ONNX Runtime.
- **Клиенты:** браузер (UI из `app/static`) и нативные приложения iOS/macOS
  (`apple/ScoreOMR`).

## 2. Процессы

| Процесс | Точка входа | Что делает | Долгоживущее состояние |
|---|---|---|---|
| API | `go/cmd/api/main.go` | HTTP, аутентификация, загрузка файлов, постановка задач в очередь, отдача результатов, просмотр SVG | пул соединений `database/sql` через juice (до 20), кэш Apple JWKS в памяти (`go/internal/api/server.go`); вызовы — через `internal/service` |
| Worker | `go/cmd/worker/main.go` | Забирает задачи `run` из PostgreSQL, рендерит страницы, запускает U-Net, собирает MusicXML, пишет экспорт | singleton ONNX-сессии (`go/internal/ml/segment.go:11-32`), локальные файлы |
| omr-* CLI | `go/cmd/omr-bars`, `omr-check`, `omr-col`, `omr-cover`, `omr-debug`, `omr-prof`, `unet-test` | Диагностика и эксперименты; `omr-bars` используется как runtime-probe при выкладке (`deploy/runtime-check.sh:32`) | нет |
| dieza-* CLI | `go/cmd/dieza-run`, `dieza-extract`, `dieza-dump` | Ручной прогон движка над `.omr` без БД | нет |
| evaluate, train | `go/cmd/evaluate`, `go/cmd/train` | Сравнение MusicXML; проверка/синтез обучающих данных (обучение **не** реализовано, `go/cmd/train/main.go:58-61`) | нет |

API и worker — **разные процессы с общим доступом к PostgreSQL и к каталогу
`OMR_STORAGE_PATH`**. Общаются только через БД (очередь `run`) и файловую систему;
прямых сетевых вызовов между ними нет.

```
браузер / iOS ──HTTPS──► nginx ──► API :8142 ──SQL──► PostgreSQL ◄──SQL── worker
                                      │                              │
                                      └──── OMR_STORAGE_PATH (диск) ─┘
                                                                     │ ONNX Runtime (cgo)
                                                                     │ pdftoppm / verovio
```

## 3. Поток распознавания

1. **Загрузка.** `POST /api/jobs` (или `/api/v1/scores`) — `handleUploadScore`
   (`go/internal/api/upload.go:41`): multipart до 100 МБ, разрешены `.omr .pdf .png
   .jpg .jpeg .tiff .webp`; файл читается целиком в память, считается SHA-256,
   дубликат того же пользователя возвращается как существующая запись.
   Файл пишется в content-addressed каталог
   `OMR_STORAGE_PATH/sources/<sha[0:2]>/<sha[2:4]>/<sha><ext>`, где расширение
   определяется по сигнатуре (`filestore.ExtFor`; для `.omr` — по имени файла),
   в `score` сохраняется путь и `source_sha256`.
2. **Превью.** `GET /api/jobs/{id}/preview/{page}` — `handlePreview`
   (`go/internal/api/runs.go:365`) кэширует JPEG/thumb **рядом с исходником**:
   `sources/.../preview_p<N>.jpg`, `preview_p<N>_thumb.jpg`. PDF рендерится
   `pdftoppm`, картинки — `convert` (ImageMagick).
3. **Постановка в очередь.** `POST /api/jobs/{id}/start` — `handleRecognize`
   (`runs.go:207`): проверка entitlement (`db.Entitled`), отмена прежних
   незавершённых запусков, `INSERT INTO run (status='queued')` с
   `engine_version = worker.EngineVersion` (`runs.go:280-290`). Обратите внимание:
   API импортирует пакет `worker` только ради этой константы.
4. **Захват задачи.** `DequeueRun` (`go/internal/db/db.go:203-217`) —
   `UPDATE ... WHERE id = (SELECT ... FOR UPDATE SKIP LOCKED)`, статус `running`,
   `locked_by = workerID`.
5. **Рендер страницы.** Worker (`go/internal/worker/worker.go:70`):
   - `.omr` (zip с каталогами `sheet#N`) распознаётся через `dieza.Run` — чтение
     готовых детекций Dieza (`go/internal/dieza/reader.go`) и сборка MusicXML;
   - PDF/картинка: `renderPage` → JPEG 150 dpi (`pdftoppm` для PDF, `copyFile`
     на `os`/`io` для картинки), `loadGray` → `[]uint8`;
   - `ml.PredictONNX` (`go/internal/ml/segment.go:36`): тайлы 768×768 с шагом 640,
     пустые тайлы отбрасываются, softmax каналов, усреднение по перекрытию,
     argmax → классы 24 каналов; head-каналы 11–13 дают «вероятность головки»;
   - `ml.Extract` → `dieza.ResultFromImage` (ML-символы → `Sheet`,
     `go/internal/dieza/ml_adapter.go:14`);
   - `dieza.RunSheets` (`go/internal/dieza/run.go:47`): `BuildScore` →
     `InferMeters` → `SplitMeasures` → проверка суммы длительностей по тактам →
     `ExportMusicXML`; возвращается отчёт (такты, метры, несовпадения).
6. **Экспорт.** `INSERT INTO export (run_id, kind='musicxml', path, sha256)`;
   статус `done`, `progress=100`; статистика постранично в `run_page`
   (`worker.go:377-391`). MXL и «без размеров» — не файлы в базе, а генерируются
   на лету при скачивании (`packMXL`, `hideMeterNotation` в
   `go/internal/api/nometer.go`).
7. **Отдача результата.** `GET /api/jobs/{id}/download/{index}`,
   `/saved/download/{format}`, `/edits/{editId}/download/{format}`; просмотр —
   `/review/{key}/{page}.svg` (серверный рендер `verovio`,
   `runs.go:487-510`), в браузере редактор дополнительно рендерит MusicXML сам
   через Verovio WASM (`app/static/score.js:22`).

## 4. Пакеты Go

| Пакет | Ответственность | Замечания |
|---|---|---|
| `internal/api` | HTTP-роутинг, аутентификация, хендлеры, HTML-страницы | SQL нет; вызовы только сервисов `internal/service` |
| `internal/service` | Бизнес-сценарии: аккаунты, партитуры, запуски, правки, биллинг, админка, датасет | Доменные ошибки `ErrNotFound`/`ErrForbidden`/`ErrConflict`/`ErrInvalid`; HTTP-слой не знает `db.ErrNotFound` |
| `internal/db` | **Единственное место с SQL** (в XML-мапперах): подключение (juice поверх pgx/stdlib), репозиторий-методы по доменам (`db.go`, `score.go`, `runs.go`, `edits.go`, `billing.go`, `admin.go`, `worker.go`, `dataset.go`), очередь, транзакции (`InTx`) | Правила — [DATABASE.md, раздел 10](DATABASE.md#10-слой-доступа-к-данным-juice) |
| `internal/worker` | Цикл обработки, конвейер страницы, экспорт | `EngineVersion = "dieza-go-1.1"` |
| `internal/dieza` | Порт Python-движка: `.omr` reader, хорды, голоса, метры, MusicXML, ML-адаптер | Реальный движок; ~15 файлов |
| `internal/ml` | U-Net: ORT-обёртки, тайлинг, извлечение символов, синтетика, данные обучения | Содержит **две** ORT-обёртки (см. trouble.md, P1-3) |
| `internal/omr` | Примитивы: `Staff`, `Bin`, линии, системы | Используется диагностикой (`go/cmd/omr-*`) |
| `internal/evaluate` | Сравнение MusicXML с эталоном | CLI-диагностика |
| `internal/config` | Env-конфиг | Часть полей не используется (`ModelPath`) |
| `internal/engines` | Запуск внешних OMR-движков по `OMR_ENGINE_<ID>_CMD` | Необязательный путь; команды разбираются без оболочки |
| `internal/filestore` | Раскладка источников, определение формата, домиграция имён | Общая логика `api` и `worker` |
| `internal/knowledge` | Справочники для распознавания | Данные, не процесс |
| `internal/testutil` + `internal/dbtest` | Помощники тестов: суффикс `.exe`, одноразовая схема в `dieza_omr_test` | Только тесты |
| `internal/probe` | Отладочный вход | Диагностика |

Ранний прототип `internal/engine` и `engine/{ingest,layout,reader,theory,assemble,export}` удалён в `a021868` вместе с прочим мёртвым кодом — упоминания в старых ревизиях неактуальны.

Зависимости (прямые, `go/go.mod`): `go-chi/chi v5`, `go-chi/cors`,
`go-juicedev/juice v1.27.2` (XML-мапперы; драйвер — `jackc/pgx/v5/stdlib`), `stripe-go/v78`, `yalue/onnxruntime_go v1.38.0`.

## 5. Интерфейсы взаимодействия

### 5.1. HTTP API (для браузера и приложения)

Роутинг — `go/internal/api/server.go:40-123`. Группы:

| Группа | Примеры | Примечание |
|---|---|---|
| Служебные | `GET /health` (ping БД), `/`, `/static/*`, `/privacy`, `/support`, `POST /api/support` | Статика из `OMR_STATIC_DIR` или `/home/ubuntu/dieza-omr/app/static` (`pages.go:16-21`) |
| Вход | `/auth/login`, `/auth/app`, `/auth/telegram`, `POST /auth/apple`, `/auth/logout` | См. §5.3 |
| Админка | `/admin/access`, `/admin/access/grant`, `/admin/access/promo*` | HTML-страницы, `is_admin` |
| Доступ/оплата | `/api/me`, `/subscribe`, `/promo`, `POST /billing/checkout`, `POST /api/stripe/webhook`, `POST /api/appstore/notify` | См. §5.4 |
| UI-совместимые (ui.js) | `/api/jobs*`: список, upload, start, resume, cancel, confirm, save, delete, preview, review, download, edits | Формат — «карточка работы», собирается в `jobResponse` (`runs.go:25`) |
| Новый API (v1) | `/api/v1/me`, `/api/v1/scores*`, `/api/v1/runs/{id}`, `/api/v1/runs/{id}/exports/{exportId}` | Частично дублирует UI-маршруты |

Формат ошибок не унифицирован: `http.Error` (текст) для большинства, JSON
`{"detail":...}` — точечно (`ui.js` умеет только JSON). UI дополнительно опирается
на недокументированные поля карточки: `status` (`ready|queued|running|confirm|done|
error|interrupted`), `stage`, `progress`, `exports[].kind="score"`, `saved.at`,
`unmetered`, `edits[]`.

### 5.2. Клиенты

- **Браузер.** `app/static/index.html` + `ui.js` (проекты, загрузка, опрос статуса) +
  `score.js` (редактор и воспроизведение MusicXML через Verovio WASM,
  `app/static/vendor/verovio-toolkit-wasm.js`). Аутентификация — cookie.
- **iOS/macOS** (`apple/ScoreOMR`). Базовый URL зашит: `https://omr.dieza.net`
  (`API.swift:74`); токен — `Authorization: Bearer`; чек App Store —
  заголовок `X-Dieza-AppStore`. **Контракт приложения и Go-сервера разошёлся**
  (см. trouble.md, P0-4).

### 5.3. Аутентификация (четыре независимых механизма)

> **Режим `OMR_SSO_MODE=oidc`** (ветка `feat/sso-oidc`): OMR — обычный OIDC-клиент `sso.dieza.net`
> (authorization code + PKCE, `go/internal/auth/oidc.go`, хендлеры `api/oidc_handlers.go`).
> `/auth/login` ведёт на SSO, `/auth/callback` проверяет state и `id_token` и ставит `omr_account`;
> пункты 2–3 ниже (`sid`, `dn_sso`) в этом режиме **не принимаются** (код — `api/legacy_sso.go`);
> Bearer — access-JWT SSO (aud `omr-web`/`omr-ios`) или прежний `api_token`.
> Аккаунт ищется по идентичности `('sso', sub)`; склейка с прежним — только по подтверждённой почте
> (`service.AccountByOIDC`). Режим `legacy` (по умолчанию) работает как описано ниже.

Порядок проверки — `accountFromRequest` (`go/internal/api/sso.go:52`):

1. **Cookie `omr_account`** — значение `<accountID>.<exp>.<HMAC-SHA256(OMR_SECRET)>`
   (`auth_handlers.go:539-585`).
2. **Cookie `sid`** — сессия dieza.net: `<base64url(json)>.<HMAC(DIEZA_SID_SECRET)>`,
   внутри `uid`; профиль добирается запросом `GET https://games.dieza.net/api/me`
   с этим же cookie (`diezaProfile`, `auth_handlers.go:480-519`).
3. **Cookie `dn_sso`** — сессия WordPress dieza.net: `<base64url(json)>.<hex HMAC(
   OMR_SSO_SECRET)>`, поля `uid, login, name, admin, exp` (`sso.go:19-48`).
   Флаг `admin` из WordPress **перезаписывает** `account.is_admin` в omr
   (`sso.go:78-82`).
4. **`Authorization: Bearer`** — хеш токена ищется в таблице `api_token`
   (`auth.go:86-110`).

Дополнительно: `GET /auth/login` уводит на `https://dieza.net/login?next=...`
(жёсткий хост, `auth_handlers.go:32-41`); Telegram Login Widget проверяется в
`verifyTelegram` (`auth_handlers.go:377`); Apple — `POST /auth/apple` (form_post,
JWT сверяется с JWKS `https://appleid.apple.com/auth/keys`, `aud` =
`OMR_APPLE_CLIENT_ID`).

### 5.4. Платежи и доступ

- **Единица доступа** — строки `entitlement` (`source in stripe|appstore|grant|promo`,
  `valid_until`); проверка — `db.Entitled` (`go/internal/db/access.go:11`).
- **Stripe:** Checkout Session (5 EUR/мес), метаданные `account_id`; webhook
  `checkout.session.completed`, `customer.subscription.*`, `invoice.payment_failed`
  (`billing.go:72-205`). Использует таблицу `stripe_subscription` (миграция `006_billing.sql`).
- **App Store:** `/api/appstore/notify` разбирает JWS **без проверки подписи**
  (`billing.go:207-309`, комментарий в коде); опирается на `appstore_receipt` (миграция `006_billing.sql`).
- **Промокоды:** `promo_code` + `promo_redemption` (`db.RedeemPromo`,
  `access.go:27-68`), право добавляется к концу текущего (`GREATEST(...) + days`).

### 5.5. PostgreSQL

Пул `database/sql` (juice поверх pgx/stdlib): `MaxOpenConns=20`, `MaxIdleConns=2` (`go/internal/db/engine_juice.go`, `openJuice`). Схема — декларативный Atlas (`schema.hcl`, `schema.sql`, `make schema-diff`/`schema-apply`, `deploy/atlas-schema.sh`;
реестр `atlas_schema_revisions` заморожен на `009`), правки данных — `data/*.sql` через `deploy/ci/data-migrate.sh`. Подробно — в
[DATABASE.md](DATABASE.md).

### 5.6. Файловое хранилище (`OMR_STORAGE_PATH`)

```
sources/<ab>/<cd>/<sha256>          исходники (content-addressed, без расширения)
sources/<ab>/<cd>/preview_p<N>.jpg  превью (пишет API, читает и API, и worker)
runs/<runID>/combined/score.musicxml результат worker
edits/run_<runID>/edit_*.musicxml    правки высоты нот (API)
```

Контракт между API и worker — **имена файлов**, а не API: worker переиспользует
`preview_p<N>.jpg`, если файл уже есть (`worker.go:164-180`). Требование «оба
процесса видят общий каталог» проверяется при выкладке
(`deploy/runtime-check.sh:8`).

### 5.7. Внешние программы и библиотеки

| Зависимость | Кто вызывает | Обязательность |
|---|---|---|
| `pdftoppm`, `pdfinfo` (Poppler) | worker, API (превью, число страниц) | обязательна (`check.sh`, `runtime-check.sh`) |
| `verovio` | API (SVG-просмотр), CLI `train` (синтетика) | обязательна |
| `convert` (ImageMagick) | API — превью для картинок | **не проверяется** ни одним скриптом |
| `cp` | worker — «рендер» не-PDF | Unix-only |
| ONNX Runtime (shared lib) | worker через cgo; путь `ORT_SHARED_LIBRARY_PATH` | обязательна |
| Модель `models/dieza-unet-v3.onnx` | worker; путь `OMR_MODEL_PATH` | обязательна (`runtime-check.sh:24-26`) |

### 5.8. Выкладка и эксплуатация

- `deploy/nginx.conf`: TLS, `client_max_body_size 105m`, CSP, отдельный rate-limit
  `6 r/m` на POST `/api/jobs*` (`nginx.conf:25-33`).
- `deploy/deploy.sh`: `make check` → проверка ELF/`GOOS`/`GOARCH`/CGO_ENABLED →
  `ssh`/`scp` в `ROOT/incoming/stage.*` → `release.sh`.
- `deploy/release.sh`: атомарная замена `ROOT/current` (symlink), `previous` для
  откатa, проверка systemd-юнитов `dieza-omr-api.service`,
  `dieza-omr-worker.service`, `EnvironmentFile=ROOT/.env`.
- `deploy/runtime-check.sh`: под каждым сервисным пользователем проверяет env,
  ledger миграций, схему `public`, `ldd`, наличие `verovio`, модели и ORT,
  прогон `omr-bars` на пробном PDF, пустоту очереди.

## 6. Модель данных

Схема, миграции, соответствие таблиц коду и расхождения — в
[DATABASE.md](DATABASE.md).

### Файловое хранилище

Исходники лежат в `OMR_STORAGE_PATH` по content-addressed схеме
`sources/<sha[0:2]>/<sha[2:4]>/<sha><ext>`. Раскладку, определение формата по
сигнатуре и совместимость с именами старого вида задаёт `go/internal/filestore`
(`Path`, `ExtFor`, `TargetPath`, `EnsureFile`/`Ensure`, `Migrate`).

Записи, созданные до появления расширения, домигрируются лениво: worker перед
обработкой вызывает `filestore.Ensure` (`go/internal/worker/worker.go`),
переименовывает `<sha>` в `<sha><ext>` и обновляет `score.source_path` у всех
записей с этим путём — один файл может быть привязан к нескольким `score`.
Разовая миграция всего хранилища — `go run ./cmd/dieza-migrate-sources
[-dry-run]`; порядок описан в [release-readiness.md](release-readiness.md).
Превью страниц кэшируются рядом с исходником, результаты запусков — в `runs/<id>/`.

## 7. Проблемы

Найденные архитектурные проблемы, их факты, последствия и критерии закрытия
сведены в отдельный реестр — [trouble.md](trouble.md).

## 8. Мёртвый и дублирующийся код (сводка)

| Что | Где | Вызывается? |
|---|---|---|
| ~~`engine.ProcessToMusicXML` / `ProcessFile` / `RecognizePage`~~ | `go/internal/engine` | пакет удалён в `a021868` |
| `ORTPredictor` | `ml/ort_predict.go` | нет (используется `ONNXSession`) |
| `Server.verifySession` | `api/auth.go:46` | нет |
| `Server.getAccountFromRequest` | `api/server.go:156` | нет |
| `handleConfirm`, статус `confirm` | `api/edits.go:119`, схема, UI, приложение | переход в статус невозможен |
| `config.Config.ModelPath` | `config.go:16` | нет |
| `verifyAppStoreReceipt` | `billing.go:312` | нет (мёртвый, но описывает задуманный контракт) |
| `correction`, `piece`, `sample`, `dataset`, `model`, `model_set`, `eval_result` | миграции | нет запросов в коде |

## 9. Что не подтверждено кодом

- Работа `omr.dieza.net` на этом коде: выкладка не выполнялась, production-состояние
  не проверялось (см. [release-readiness.md](release-readiness.md)).
- Точность распознавания: baseline не измерен, проверенных эталонных пар нет
  ([quality-log.md](quality-log.md)).
- Обучение модели на Go: не реализовано (`train` проверяет данные и синтезирует
  страницы, `cmd/train/main.go:58-61`); оптимизатор существует только в
  изолированном модуле `go/cmd/train-spike` ([go-training.md](go-training.md)).
