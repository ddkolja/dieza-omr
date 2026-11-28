# Реестр архитектурных проблем (tarable)

> Источник: анализ кода `go/` и `deploy/` на ветке `erik`. Факты — со ссылками
> `go/<файл>:<строка>` или `deploy/<файл>:<строка>`. Описание архитектуры —
> [ARCHITECTURE.md](ARCHITECTURE.md), схема БД — [DATABASE.md](DATABASE.md).
> Статус по умолчанию — `open`; закрывая пункт, указывайте дату и коммит.

## Сводка

| ID | Приоритет | Тема | Статус |
|---|---|---|---|
| P0-1 | P0 | Схема БД в миграциях не совпадает с кодом | open |
| P0-2 | P0 | Apple-вход: «зомби-аккаунт», склейка пользователей | open |
| P0-3 | P0 | Telegram Login: недетерминированная подпись | open |
| P0-4 | P0 | Мобильный клиент и сервер разошлись по контракту | open |
| P0-5 | P0 | Очередь без reclaim, одинаковый `workerID` | open |
| P0-6 | P0 | Ошибки БД в worker = «нет задач» | open |
| P0-7 | P0 | `OMR_SECRET` не валидируется; два формата токена | open |
| P0-8 | P0 | Manifest `migrate.sh` не знает `004`–`005` | решение принято: переход на Atlas |
| P1-1 | P1 | SQL размазан по HTTP-хендлерам | open |
| P1-2 | P1 | Второй (мёртвый) движок `internal/engine` | исправлено: пакет удалён в `a021868` |
| P1-3 | P1 | Дубли: PDF-детект, рендер, ORT-обёртки, путь модели | open |
| P1-4 | P1 | Этап «паспорт» (`confirm`) недостижим | open |
| P1-5 | P1 | `tiff`/`webp` принимаются, но не декодируются; `cp` | open |
| P1-6 | P1 | ML-вызов неотменяем, ORT не закрывается | open |
| P1-7 | P1 | Жёстко зашитые адреса и пути | open |
| P1-8 | P1 | Неполный контракт окружения (`.env.example`) | open |
| P1-9 | P1 | App Store webhook без проверки JWS | open |
| P1-10 | P1 | Сборка и выкладка рассинхронизированы | open |
| P1-11 | P1 | Мёртвые таблицы/поля, фиктивные метрики | open |
| P1-12 | P1 | Кроссплатформенность: симлинки, temp-пути, `cp` | частично закрыт: симлинки и `/tmp` убраны |
| P2-1 | P2 | Загрузка целиком в память, нет atomic rename/fsync | open |
| P2-2 | P2 | Download `OFFSET` по всем runs скора | open |
| P2-3 | P2 | Нет GC хранилища при soft delete | open |
| P2-4 | P2 | Логи `log.Printf` вместо `slog` | open |
| P2-5 | P2 | `verifyToken`: горутина на каждый запрос | open |
| P2-6 | P2 | nginx rate-limit 6 r/m на загрузку | open |
| P2-7 | P2 | `config.yaml` пуст, `.dockerignore` без Dockerfile | open |
| P2-8 | P2 | CORS шире необходимого | open |

## P0 — ломают корректность или безопасность

### P0-1. Схема БД в миграциях не совпадает с кодом

- **Факты:** код обращается к `stripe_subscription` (`go/internal/api/billing.go:144-151`,
  `157-170`, `202-204`), `appstore_receipt` (`billing.go:295-298`, `363-366`),
  `account.email` (`go/internal/api/admin.go:71-74`); в `migrations/001-003`
  таких объектов нет.
- **Почему не ловится:** fingerprint в `deploy/migrate.sh` считается только по
  таблицам из manifest (001–003), посторонние объекты он не видит.
- **Последствие:** на чистой базе billing и админка падают (ошибки частично
  подавлены `_ =`); окружение невоспроизводимо.
- **Критерий закрытия:** `migrations/004_*.sql` создаёт недостающие объекты
  (идемпотентно), файл внесён в manifest `migrate.sh`; `migrate.sh check` на
  чистой базе проходит; `/billing/checkout` и `/admin/access` возвращают 200.
- **Решение:** отдельная миграция + запись в [DATABASE.md](DATABASE.md).

### P0-2. Apple-вход: «зомби-аккаунт», склейка пользователей

- **Факты:** `getOrCreateAccount(ctx, 0, name, "apple")` ищет по `dieza_uid=0`
  (`go/internal/api/auth_handlers.go:195`), затем пишет `dieza_uid=hashString(sub)`
  (`201-204`), игнорируя ошибку `UPDATE` (`_ =`). Второй вход того же
  пользователя создаёт новый аккаунт; `UPDATE` падает по UNIQUE, остаётся строка
  с `dieza_uid=0`, в которую попадает следующий Apple-вход.
- **Последствие:** чужой аккаунт, утечка проектов, неверные права.
- **Критерий закрытия:** идентичность Apple хранится в отдельном уникальном
  ключе (`apple_sub` или `(auth_provider, subject)`); повторный вход возвращает
  тот же `account.id`; тест «два Apple-пользователя → два аккаунта, повторный
  вход → тот же аккаунт».

### P0-3. Telegram Login: недетерминированная подпись

- **Факты:** `verifyTelegram` собирает data-check-string обходом map
  (`auth_handlers.go:398-404`); порядок полей случайный, Telegram подписывает
  отсортированный список.
- **Последствие:** вход через Telegram почти всегда отклоняется.
- **Критерий закрытия:** ключи сортируются (или берётся фиксированный список
  полей), тест на реальный sample из документации Telegram проходит.

### P0-4. Мобильный клиент и сервер разошлись по контракту

- **Факты:**

  | Ожидает клиент | Есть в Go-коде |
  |---|---|
  | `POST api/auth/apple` JSON `{identity_token, name}` → `{token}` (`apple/ScoreOMR/API.swift:111-115`) | только `POST /auth/apple` form_post → HTML (`go/internal/api/server.go:64`) |
  | `GET api/jobs/{id}/review/{index}` → JSON `{key, page_count}` (`API.swift:180-190`) | только `.../review/{key}/{page}.svg` |
  | `DELETE api/me` (`API.swift:117-119`) | маршрута нет |
  | `X-Dieza-AppStore` (`API.swift:95`) | заголовок не читается |
  | `GET /auth/login?app=1` → `scoreomr://auth?token=` (`apple/ScoreOMR/Account.swift:66-73`) | `app=1` игнорируется, редирект на `next` |

- **Последствие:** текущая пара клиент+сервер даёт нерабочий вход и просмотр.
- **Критерий закрытия:** выбран канонический контракт (веб или отдельный app
  API), клиент и сервер совпадают по всем вызовам; интеграционный тест на
  `api/auth/apple` (JSON) и `review/{index}` проходит.

### P0-5. Очередь без reclaim, одинаковый `workerID`

- **Факты:** `DequeueRun` берёт только `status='queued'`
  (`go/internal/db/db.go:172-186`), `locked_at` нигде не проверяется;
  `workerID` жёстко `"worker-1"` (`go/cmd/worker/main.go:41`).
- **Последствие:** задача после падения worker навсегда в `running`; UI висит;
  `runtime-check.sh` не может пройти (требует пустую очередь); несколько
  worker-копий неразличимы.
- **Критерий закрытия:** reclaim по `locked_at` (например, `> 30 min`) возвращает
  задачу в `queued`; `workerID` уникален (hostname+pid); тест с «убитым» worker
  проходит; в `locked_by` видны разные экземпляры.

### P0-6. Ошибки БД в worker = «нет задач»

- **Факты:** `processNext` возвращает `nil` на любую ошибку `DequeueRun`
  (`go/internal/worker/worker.go:67-71`); вызывающий только логирует и спит 1 с.
- **Последствие:** при потере БД worker деградирует молча, алертинга нет.
- **Критерий закрытия:** различаются «нет задач» (`pgx.ErrNoRows`) и ошибка
  (возвращается/логируется как ошибка, с backoff); тест с закрытым пулом.

### P0-7. `OMR_SECRET` не валидируется; два формата токена

- **Факты:** `config.Load` требует `OMR_SESSION_KEY` (`go/internal/config/config.go:45-47`),
  но ключ используется только мёртвым `verifySession` (`go/internal/api/auth.go:46`,
  0 вызовов). Cookie подписывается `OMR_SECRET` (`auth_handlers.go:540`) без
  проверки на пустоту. `newToken` — stateless HMAC (`auth_handlers.go:348`),
  `verifyToken` ищет `sha256(token)` в `api_token` (`auth.go:86`), куда никто не
  пишет.
- **Последствие:** при отсутствии `OMR_SECRET` HMAC считается с пустым ключом —
  подделка cookie для любого `accID`, включая администратора; Bearer-вход не
  работает.
- **Критерий закрытия:** один секрет, обязательный и проверяемый при старте;
  один формат токена (stateless HMAC **или** `api_token` с записью при выдаче);
  `verifySession` удалён; тест «пустой секрет → процесс не стартует».

### P0-8. Manifest `migrate.sh` не знает `004`–`005`

- **Факты:** в `migrations/` пять файлов — `001_initial.sql`, `002_support_promo.sql`,
  `003_edit_table.sql`, `004_score_passport.sql`, `005_run_engine.sql`; а
  `deploy/migrate.sh` перечисляет только первые три (`deploy/migrate.sh:13`,
  `:17-19`, `:47` содержит тот же список в проверке ledger).
- **Почему не ловится:** `mode=check` сверяет ledger с manifest, а не с каталогом,
  поэтому «лишние» файлы для него не существуют; fingerprint тоже считается только
  по таблицам manifest.
- **Последствие:** на базе, развёрнутой через `make migrate`, нет колонок паспорта
  партитуры и полей запуска (`004`/`005`), а код `main` их ожидает — запись
  распознавания и подтверждение паспорта падают на любой новой установке.
- **Критерий закрытия:** `004` и `005` внесены в manifest с контрольными суммами и
  в проверку ledger, `mode=check` на чистой базе проходит после `mode=apply`,
  повторный `apply` идемпотентен; изменение согласовано с владельцем, так как
  меняет порядок выкладки.
- **Решение:** отдельным решением от 28.11.2026 самописный runner заменяется на
  Atlas CLI: `atlas migrate diff/apply/lint`, ledger `atlas_schema_revisions`,
  существующие базы переводятся через `atlas migrate apply --baseline`. План,
  параметры подключения и фазы — [MIGRATIONS-PLAN.md](MIGRATIONS-PLAN.md).
  **Исполнено в репозитории:** `atlas.hcl`, `migrations/atlas.sum`, `deploy/atlas-migrate.sh`, `deploy/migrate.sh` удалён, `tests/migrate.sh` переписан на Atlas. Пункт закрывается после baseline на проде (фаза 2, прод).

## P1 — архитектурные дефекты

### P1-1. SQL размазан по HTTP-хендлерам

- **Факты:** прямые `s.db.Pool().Query/Exec` в `upload.go`, `runs.go`, `edits.go`,
  `nometer.go`, `billing.go`, `admin.go`; `internal/db` покрывает лишь часть.
- **Последствие:** бизнес-правила в SQL внутри HTTP-слоя; изменение схемы
  правится в N местах (см. P0-1).
- **Критерий закрытия:** все запросы к таблицам продукта — в `internal/db`
  (по агрегатам: scores, runs, exports, accesses, billing); хендлеры не
  импортируют `pgxpool`.

### P1-2. Второй (мёртвый) движок `internal/engine`

- **Факты:** `engine.RecognizePage` вызывается только из `engine.ProcessFile`,
  а тот — из `engine.ProcessToMusicXML`, у которого ноль вызывающих
  (`go/internal/engine/engine.go:27,162,188`). Внутри — эвристика «каждые 4 ноты
  = такт» (`engine.go:71-99`). Реальный движок — `internal/dieza` + `internal/ml`.
- **Последствие:** два конвейера с одинаковыми именами модулей; правки не туда.
- **Исправлено:** пакет `go/internal/engine` и каталог `engine/{ingest,layout,reader,
  theory,assemble,export}` удалены в `a021868` вместе с прочим мёртвым кодом. В
  `go/internal/` остались `engines` (внешние движки по `OMR_ENGINE_*_CMD`), `dieza`
  и `ml` — продуктовый путь один, дублей `layout`/`reader`/`export` нет (проверено
  по дереву `go/internal` и CodeGraph). Статус в реестре — закрыт.
- **Критерий закрытия:** `internal/engine` удалён или вынесен в
  `internal/engineprototype` без сборки в процессы; grep/CodeGraph не находит
  двух `layout`/`reader`/`export` в продуктовом пути.

### P1-3. Дубли инфраструктурного кода

- **Факты:** `isPDFByMagic` — две копии (`worker.go:263`, `runs.go:370`);
  рендер страницы — `worker.renderPage` (`worker.go:277`) и
  `api.generatePreview` (`runs.go:384`); ORT — `ONNXSession` (`ml/onnx.go:19`,
  ставит `ORT_SHARED_LIBRARY_PATH`) и `ORTPredictor` (`ml/ort_predict.go:17`, не
  ставит); путь модели — `worker.checkModelAvailable` (`worker.go:107`),
  `ml.getONNXSession` (`segment.go:18`), неиспользуемое `config.ModelPath`
  (`config.go:16`).
- **Последствие:** несовместимые настройки, расхождение поведения превью и
  обработки.
- **Критерий закрытия:** одна реализация каждого (общий пакет), одна функция
  резолва модели; `ORTPredictor` и `config.ModelPath` удалены.

### P1-4. Этап «паспорт» (`confirm`) недостижим

- **Факты:** статус `confirm` понимают схема (`migrations/001_initial.sql`),
  UI (`app/static/ui.js`), приложение и `handleConfirm`
  (`go/internal/api/edits.go:119`), но ни worker, ни API его не выставляют;
  `run.passport`/`passport_confirmed` не заполняются.
- **Последствие:** мёртвая ветка в четырёх местах, пользователь не получает
  этап проверки.
- **Критерий закрытия:** либо worker выставляет `confirm` и заполняет паспорт,
  либо `confirm`/`passport` удалены из схемы, API, UI и приложения.

### P1-5. `tiff`/`webp` принимаются, но не декодируются; `cp`

- **Факты:** upload допускает `.tiff/.webp` (`upload.go:76-85`); импортируются
  только `image/jpeg` и `image/png` (`worker.go:8-10`); для не-PDF worker
  вызывает `cp` (`worker.go:285`).
- **Последствие:** `image: unknown format` на обещанных форматах; поломка на
  Windows-хосте разработки.
- **Частично исправлено:** симлинк на источник убран, worker получает обычный
  `source_path` (см. P1-12); `cp` пока остался (`worker.go:386`).
- **Критерий закрытия:** либо импорт `golang.org/x/image/tiff|webp` и рендер
  без `cp`, либо сузить список форматов в upload и UI.

### P1-6. ML-вызов неотменяем, ORT не закрывается

- **Факты:** `PredictONNX` без `context.Context` (`ml/segment.go:35`); singleton
  без `Close` (`segment.go:11-32`); отмена проверяется только на границе страниц
  (`worker.go:168-171`).
- **Последствие:** отмена на большой странице ждёт минуты; shutdown не
  освобождает ORT.
- **Критерий закрытия:** `ctx` прокинут в инференс (проверка между тайлами),
  `Close` вызывается на shutdown, graceful shutdown тестируется.

### P1-7. Жёстко зашитые адреса и пути

- **Факты:** `https://omr.dieza.net` (`auth.go:122`, `auth_handlers.go:35,39`,
  `login.go:14`), `https://games.dieza.net/api/me` (`auth_handlers.go:482`),
  `/home/ubuntu/dieza-omr/app/static` (`pages.go:20`).
- **Последствие:** смена домена/каталога = правки в коде; ошибки на локальном
  окружении.
- **Частично исправлено:** временные пути (`/tmp/omr-dbg`, `/tmp/omr-debug-out.musicxml`)
  заменены на `os.TempDir()` (`37cd7a6`); литералы доменов и каталога статики
  остались.
- **Критерий закрытия:** базовый URL и каталог статики — из конфига с валидацией;
  литералов в коде нет.

### P1-8. Неполный контракт окружения

- **Факты:** `.env.example` описывает 6 переменных; читаются ещё
  `OMR_SECRET`, `OMR_SSO_SECRET`, `DIEZA_SID_SECRET`, `TELEGRAM_BOT_TOKEN`,
  `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET`, `APPSTORE_SHARED_SECRET`,
  `OMR_APPLE_CLIENT_ID`, `OMR_MODEL_PATH`, `ORT_SHARED_LIBRARY_PATH`,
  `OMR_STATIC_DIR`; часть — `os.Getenv` в хендлерах.
- **Последствие:** «забытая» переменная = отказ или тихая деградация (см. P0-7).
- **Критерий закрытия:** все переменные собраны в `config` и `.env.example`,
  обязательные валидируются при старте.

### P1-9. App Store webhook без проверки JWS

- **Факты:** `/api/appstore/notify` декодирует JWS и доверяет claims
  (`billing.go:224-266`).
- **Последствие:** подделка уведомления для чужого `originalTransactionId`.
- **Критерий закрытия:** цепочка подписи Apple проверяется (ключи Apple),
  неподписанные/невалидные уведомления отклоняются 4xx; тест с поддельным JWS.

### P1-10. Сборка и выкладка рассинхронизированы

- **Факты:** `deploy/deploy.sh:16-18` требует `api`, `worker`, `omr-bars`;
  `release.sh:60` ставит те же три; `Makefile:5-6` собирает только `api` и
  `worker`. `stripe-go`/`onnxruntime_go` помечены `// indirect` в `go.mod`.
- **Последствие:** собранный «по инструкции» комплект не проходит выкладку.
- **Критерий закрытия:** `make build` собирает ровно `api worker omr-bars`;
  `go.mod` после `go mod tidy` без ложных `// indirect`.

### P1-11. Мёртвые таблицы/поля, фиктивные метрики

- **Факты:** `correction`, `piece`, `sample`, `dataset`, `model`, `model_set`,
  `eval_result` не используются запросами; `api_token` только читается;
  `run_page.bad_measures` всегда `0` (`worker.go:213,235`); `audit_log` пишется
  только при загрузке (`upload.go:163`).
- **Последствие:** схема вводит в заблуждение, метрика бесполезна.
- **Критерий закрытия:** неиспользуемое удалено или помечено как «на будущее» в
  отдельной миграции; `bad_measures` либо считается, либо удалён.

### P1-12. Кроссплатформенность: симлинки, temp-пути, `cp`

- **Факты (было):** worker создавал симлинк `input<ext>` на сохранённый источник
  (`os.Symlink`), отладочные кропы и промежуточный MusicXML писались в `/tmp`;
  тесты внешних движков требовали POSIX-shell (`eng.sh`, `/bin/true`), а
  `verovio` искался без суффикса `.exe`.
- **Исправлено на main:** симлинк удалён — источник хранится сразу как
  `<sha256><ext>` (расширение по сигнатуре), домиграция ленивая плюс разовая
  команда (`a1ac4a8`, `d7af4a9`, `3f78a6c`); вызовов `os.Symlink`/`os.Readlink`
  в `go/` не осталось ни на одной платформе. Temp-пути — через `os.TempDir()`
  (`37cd7a6`). Тесты: `internal/testutil.ExeSuffix`, helper-process через
  `os.Executable` вместо shell-скрипта, версионированная фикстура
  `testsets/fixtures/three-pages.pdf` (`cf811f9`).
- **Остаток:** для не-PDF worker по-прежнему вызывает `cp`
  (`go/internal/worker/worker.go:386`); на хосте без POSIX-утилит это ломается
  (см. P1-5). macOS-совместимость подтверждена по конструкции, реального прогона
  на macOS или CI не было.
- **Критерий закрытия:** `cp` заменён копированием средствами Go (`io.Copy` после
  `os.MkdirAll`) либо декодированием через `x/image`; `go test ./...` зелёный на
  Windows и macOS без WSL.

## P2 — гигиена и эксплуатационные риски

### P2-1. Загрузка целиком в память, нет atomic rename/fsync

`r.ParseMultipartForm(100<<20)` + `io.ReadAll` (`upload.go:44,89`), запись
`os.WriteFile` напрямую (`upload.go:128`). Критерий: потоковая запись во временный
файл + `rename`, лимит размера/памяти.

### P2-2. Download `OFFSET` по всем runs скора

`SELECT e.path ... ORDER BY e.id LIMIT 1 OFFSET $3` (`download.go:81-91`) —
в отличие от review (последний run). Критерий: выбор по `run_id` или
фиксированный «последний экспорт» с явным контрактом.

### P2-3. Нет GC хранилища при soft delete

`score.deleted_at` ставится, файлы в `OMR_STORAGE_PATH` остаются. Критерий:
периодическая (cron/команда) очистка осиротевших файлов с логом и dry-run.

### P2-4. Логи `log.Printf` вместо `slog`

Нарушает AGENTS.md; нет request-id в worker. Критерий: `log/slog` с полями
`run_id`, `page`, `worker_id`.

### P2-5. `verifyToken`: горутина на каждый запрос

`go func(){ UPDATE api_token ... }()` без ограничения и контекста
(`auth.go:103-107`). Критерий: пакетное/дебаунс-обновление или отказ от записи
на каждом запросе.

### P2-6. nginx rate-limit 6 r/m на загрузку

`limit_req_zone ... rate=6r/m` для `POST /api/jobs*` (`deploy/nginx.conf:25-33`).
Критерий: отдельные лимиты для upload и управления задачами; проверка на
ретраях клиента.

### P2-7. `config.yaml` пуст, `.dockerignore` без Dockerfile

Пустой `config.yaml`, `.dockerignore` при отсутствии `Dockerfile`. Критерий:
либо наполнить/удалить файлы, либо добавить Dockerfile.

### P2-8. CORS шире необходимого

`AllowedOrigins` включает `cfg.DiezaURL` при cookie-аутентификации
(`server.go`). Критерий: только реально нужные origin (omr-домен), покрыть тестом.

## Порядок исправления (предложение)

1. P0-7, P0-2, P0-3 — аутентификация (один секрет, `apple_sub`, сортировка
   Telegram, единый формат токена).
2. P0-1 — миграции для `stripe_subscription`, `appstore_receipt`,
   `account.email` (или удалить использующий их код).
3. P0-5, P0-6 — reclaim очереди, уникальный `workerID`, различение ошибок БД,
   backoff.
4. P0-4 — канонический контракт клиент↔сервер.
5. P1-1 — вынести SQL в `internal/db`.
6. P1-2, P1-3 — удалить мёртвый движок, свести ORT и резолв модели.
7. P1-4, P1-11 — достроить или удалить паспорт и неиспользуемые таблицы.
8. P1-10 — синхронизировать `make build` и `release.sh`, `go mod tidy`.
