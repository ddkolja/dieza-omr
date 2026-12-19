# CI/CD: GitHub Actions → production (OMR)

Автоматическая цепочка: `git push origin main` → тесты и линтинг → smoke → сборка → выкладка на сервер → health-check → при сбое автоматический откат → уведомление в Telegram. Ручной путь (`deploy/prod-deploy.sh`) остаётся только как аварийный запасной.

## Схема

```
push → [test: shellcheck, schema-lint, gofmt, build, vet, go test + PG]
     → [smoke: реальные API + worker + модель на пустой БД]
     → [build: linux/amd64, CGO, пакет omr-bundle.tgz + MANIFEST]   (только main)
     → [deploy: ssh omr-deploy → ci-entry.sh → sudo ci-deploy.sh]   (только main, одна выкладка за раз)
     → [notify: Telegram]
```

Pull request и push в другие ветки проходят только `test` и `smoke`: на прод не выкладываются. Коммиты, меняющие только `docs/**`, `**/*.md` или `reference/**`, пайплайн не запускают.

## Что где лежит

| Что | Где |
|---|---|
| Пайплайн | `.github/workflows/ci-cd.yml`, откат вручную — `.github/workflows/rollback.yml` |
| Серверная часть | `deploy/ci/ci-deploy.sh`, `deploy/ci/ci-entry.sh`, одноразовая настройка `deploy/ci/setup-server.sh` |
| Проверка схемы | `deploy/ci/schema-lint.sh` (разрушающие изменения), `deploy/atlas-schema.sh` (`schema diff/apply/verify`) |
| Data-миграции | `deploy/ci/data-migrate.sh`, файлы `data/*.sql` |
| На сервере | `/opt/dieza-omr/deploy/{ci-deploy.sh,ci-entry.sh}` и `/opt/dieza-omr/deploy/ci/{schema-lint.sh,data-migrate.sh}` (root), `/opt/dieza-omr/deployed.log`, `/opt/dieza-omr/rollback.state`, резервные копии `/var/backups/dieza-omr/predeploy-<sha7>-<время>.dump` |
| Аварийный ручной путь | `deploy/prod-deploy.sh` (с машины владельца, тот же результат) |

## Безопасность доступа

- Отдельный пользователь **`omr-deploy`** без пароля. Его ключ в `~omr-deploy/.ssh/authorized_keys` принадлежит root и записан с `restrict,command="/opt/dieza-omr/deploy/ci-entry.sh"`: ни оболочки, ни проброса портов, ни произвольных команд.
- `ci-entry.sh` разбирает `SSH_ORIGINAL_COMMAND` по белому списку: `status`, `rollback`, `deploy <sha40>`.
- `sudo` для `omr-deploy` разрешён **только** на `/opt/dieza-omr/deploy/ci-deploy.sh deploy *|rollback|status` (`/etc/sudoers.d/omr-deploy`, проверен `visudo`).
- Скрипты на сервере принадлежат root: пользователь `omr-deploy` не может их изменить. Изменение серверных скриптов — только администратором (`setup-server.sh`, шаг ниже).
- Пакет передаётся по stdin того же ssh-соединения; на сервере проверяются: размер, отсутствие ссылок и путей с `..`, `VERSION == sha`, `sha256sum -c MANIFEST`, тип файлов (Linux x86-64 ELF).
- Хост сервера закреплён секретом `DEPLOY_KNOWN_HOSTS` (`StrictHostKeyChecking=yes`).

### Секреты GitHub (Settings → Secrets and variables → Actions)

| Секрет | Значение |
|---|---|
| `DEPLOY_HOST` | адрес сервера |
| `DEPLOY_USER` | `omr-deploy` |
| `DEPLOY_SSH_KEY` | приватный ключ ed25519 (пара публичному ключу в `authorized_keys` omr-deploy) |
| `DEPLOY_KNOWN_HOSTS` | строка `host ssh-ed25519 AAAA…` — открытый ключ хоста сервера |
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID` | бот и чат уведомлений; если не заданы — шаг уведомления пропускается |

Ротация ключа: сгенерировать новую пару, `sudo sh deploy/ci/setup-server.sh НОВЫЙ.pub` на сервере, обновить `DEPLOY_SSH_KEY`.
Секреты в логи не попадают: URL БД маскируется, токены передаются только через `env`.

## Что делает выкладка на сервере (`ci-deploy.sh deploy <sha>`)

1. Блокировка `flock /var/lock/omr-deploy.lock`: **две выкладки одновременно невозможны** (в Actions то же через `concurrency: omr-production-deploy`, новая ждёт предыдущую).
2. Проверка пакета (см. выше) и свободного места (> 2 ГБ).
3. Ожидание завершения запусков распознавания (`run.status='running'`, до 10 минут; иначе выкладка отменяется, ничего не тронуто).
4. **Резервная копия БД всегда:** `pg_dump -Fc dieza_omr` → `/var/backups/dieza-omr/predeploy-<sha7>-<время>.dump` (хранятся последние 30).
5. **Схема (декларативный Atlas):** `atlas schema diff` целевой БД с `schema.hcl` → `deploy/ci/schema-lint.sh` (разрушающие операции без `deploy/atlas/ALLOW_DESTRUCTIVE` останавливают выкладку) → `atlas schema apply --auto-approve` → `deploy/ci/data-migrate.sh` (`data/*.sql`, один раз, с checksum). Только вперёд; реестр `atlas_schema_revisions` не обновляется.
6. Резервные копии бинарников `<имя>.pre-<sha7>` и статики `app/static.pre-<sha7>` (последние 3), запись точки отката в `rollback.state`.
7. Атомарная замена бинарников (`install` + `mv`), статика `rsync --delete`, перезапуск **только** `dieza-omr-api` и `dieza-omr-worker`. Остальные сервисы сервера (sellbuy, cheki, avito, WordPress, docker-проекты, MariaDB, второй PostgreSQL) не затрагиваются.
8. **Health-check:** локальный `127.0.0.1:8142/health` = 200, nginx+TLS+API через loopback (`curl --resolve omr.dieza.net:443:127.0.0.1 https://omr.dieza.net/health`) = 200, оба сервиса `active`, в журналах нет `panic`/`fatal error` с момента перезапуска (до 90 с). Прямой запрос к публичному адресу с самого сервера отдаёт 403 (обращение к собственному внешнему IP), а с адресов GitHub-раннеров внешний `/health` тоже отвечает не 200 — поэтому внешний код на раннере только информационный; после выкладки в Actions подтверждаются версия и состояние сервисов (`status`), а внешняя проверка выполняется отдельно (правило 10 в `AGENTS.md`: проверка на проде с обычного адреса).
9. **Автоматический откат при неудаче:** возвращаются бинарники и статика из `.pre-<sha7>`, сервисы перезапускаются, health проверяется снова; запись `auto-rollback` в `deployed.log`; выкладка помечается как провалившаяся (job `deploy` красный, Telegram: «выкладка НЕ прошла»).

## Схема, data-миграции и откат

Схема `public` описана декларативно в `schema.hcl`; на проде автовыкладка приводит БД к нему через `atlas schema apply`. Откат возвращает **код**, схема БД остаётся новой. Поэтому каждое изменение схемы обязано быть обратно совместимым с предыдущей версией кода (expand/contract):

- **добавлять** таблицы/колонки (nullable или с DEFAULT), индексы — за одну выкладку;
- **удаление/переименование/смена типа/`SET NOT NULL`/`TRUNCATE`/`DELETE`** — только двумя выкладками: сначала код перестаёт использовать объект, потом отдельная выкладка удаляет его;
- `deploy/ci/schema-lint.sh` блокирует разрушающий план `schema diff`; исключение — непустой `deploy/atlas/ALLOW_DESTRUCTIVE` с причиной в первой строке, добавленный в том же изменении;
- правки данных — `data/NNN_name.sql`; `deploy/ci/data-migrate.sh` применяет файл один раз, в одной транзакции с записью в `data_migration`, и отказывается применять изменённый файл (checksum не совпал);
- каталог `migrations/` удалён после выкладки `009`; история DDL — в git, новые DDL — только в `schema.hcl`/`schema.sql`;
- полное восстановление БД из дампа — **ручное** действие (потеряет данные, записанные после выкладки): `pg_restore` из `predeploy-*.dump`, только по решению владельца.

## Потеря данных и конфигураций

Выкладка не трогает: `/opt/dieza-omr/.env*`, `/var/lib/dieza-omr` (загрузки, результаты), `/opt/dieza-omr/models`, `/opt/dieza-omr/engines`, nginx и systemd-юниты, БД (кроме применения `schema.hcl` и data-миграций). Заменяются только `bin/{api,worker,omr-bars,omr-gc}` и `app/static`; перед этим всегда есть `.pre-<sha7>` и дамп БД.

## Тестовое окружение

- В CI: одноразовый PostgreSQL 19 (сервис-контейнер), пустая БД на каждый запуск; тесты не знают адреса прода и не имеют секретов (`test`/`smoke` работают без доступа к секретам деплоя).
- Smoke: реальные API и worker с моделью и ONNX Runtime на этой БД (`TestSmoke`), Verovio собирается из исходников и кэшируется.
- Локально: `OMR_TEST_DATABASE_URL=… make check` (см. `docs/TESTING.md`), тестовая БД отдельная, не боевая.
- Отдельного staging-сервера нет: изоляция — на уровне CI; после выкладки результат проверяется на проде (`docs/trouble.md`, «Как проверять»).

## Уведомления

Job `notify` пишет в Telegram на каждый push в `main`: успех, провал выкладки (с пометкой об откате) или «не выполнена» (тесты/сборка красные). Ссылка на запуск Actions прилагается. Настройка бота: создать бота у `@BotFather`, добавить в чат, положить `TELEGRAM_BOT_TOKEN` и `TELEGRAM_CHAT_ID` в секреты.

## Первичная настройка сервера (один раз, администратор)

```sh
# ключ сгенерирован отдельно; публичный — на сервер, приватный — в секрет DEPLOY_SSH_KEY
scp deploy/ci/{ci-deploy.sh,ci-entry.sh,setup-server.sh,schema-lint.sh,data-migrate.sh} KEY.pub ubuntu@СЕРВЕР:/tmp/omr-ci-setup/
ssh ubuntu@СЕРВЕР 'cd /tmp/omr-ci-setup && sudo sh setup-server.sh KEY.pub'
```

Скрипт идемпотентен и меняет только: пользователя `omr-deploy`, `/etc/sudoers.d/omr-deploy`, `/opt/dieza-omr/deploy/`, `/var/backups/dieza-omr` (права 700).

**Изменение серверных скриптов** (`deploy/ci/*.sh`): сначала коммит и merge, затем администратор повторяет команды выше — скрипт на сервере обновляется только так (автодеплой его не перезаписывает, это намеренно).

## Ручные операции

| Что | Как |
|---|---|
| Откат на предыдущую версию | Actions → `rollback` → Run workflow (или `ssh omr-deploy@СЕРВЕР rollback`) |
| Что на проде | `ssh omr-deploy@СЕРВЕР status`, `/opt/dieza-omr/deployed.log` |
| Аварийная выкладка с машины | `deploy/prod-deploy.sh api\|worker\|all\|static` (правила в `AGENTS.md`) |
| Разбор падения | вкладка Actions, лог шага «Выкладка»; на сервере `journalctl -u dieza-omr-api -u dieza-omr-worker` |

## Смена OIDC-провайдера

OMR входит через OIDC (`OMR_SSO_MODE=oidc`). Код умеет работать и со старым SSO (`sso.dieza.net`, конфиденциальный клиент), и с goauth (`auth.dieza.net`, публичный PKCE-клиент без секрета). Переключение — только правка `.env` на сервере; код менять не нужно.

**Что меняется** (`/opt/dieza-omr/.env`, строки `OMR_SSO_*`):

```
БЫЛО                                   СТАЛО
OMR_SSO_MODE=oidc                      OMR_SSO_MODE=oidc
OMR_SSO_CLIENT_SECRET=<секрет>         (строку УДАЛИТЬ)
                                       OMR_SSO_ISSUER=https://auth.dieza.net
                                       OMR_SSO_LEGACY_ISSUER=https://sso.dieza.net
```

`OMR_SSO_CLIENT_ID` (`omr-web`), `OMR_SSO_REDIRECT_URL`, `OMR_SSO_SCOPES` остаются на значениях по умолчанию; `OMR_SSO_SECRET` (ключ подписи cookie, другая переменная) и остальные строки не трогать.

**`OMR_SSO_CLIENT_SECRET` при переключении на goauth обязательно УДАЛИТЬ из `.env`** (не «можно оставить»): пока значение непустое, OMR остаётся конфиденциальным клиентом и шлёт на token endpoint goauth `Authorization: Basic`, а публичный клиент goauth его не принимает — вход ломается. Пустое или отсутствующее значение = публичный клиент (PKCE, `client_id` в теле запроса).

`OMR_SSO_LEGACY_ISSUER` оставляет принимаемыми Bearer-токены iOS от старого SSO на время миграции; значение, равное `OMR_SSO_ISSUER`, отключает это. **После вывода `sso.dieza.net` из эксплуатации строку `OMR_SSO_LEGACY_ISSUER` удалить** из `.env` и перезапустить `dieza-omr-api`, чтобы OMR перестал доверять второму issuer.

Bearer-токены дополнительно проверяются по клейму `client_id`: если он есть, допускаются только `omr-web` (`OMR_SSO_CLIENT_ID`) и `omr-ios`; токены без `client_id` (старый SSO) проходят по прежним правилам `aud`.

**Предусловия:**

- `auth.dieza.net` отвечает: `curl -fsS https://auth.dieza.net/.well-known/openid-configuration` возвращает `issuer` = `https://auth.dieza.net`;
- на сервере в `/etc/hosts` есть строка для `auth.dieza.net` (иначе запрос OMR → auth.dieza.net упирается в Cloudflare и получает 403);
- в goauth зарегистрированы клиенты `omr-web` и `omr-ios` с теми же redirect URI, что были в старом SSO, и перенесены пользователи (иначе аккаунты разойдутся).

**Порядок:**

1. Сначала влить код (merge в `main` → автовыкладка). Это безопасно со старым `.env`: режим oidc с секретом и issuer по умолчанию ведут себя как раньше.
2. Резерв: `sudo cp -p /opt/dieza-omr/.env /opt/dieza-omr/.env.pre-goauth`.
3. Править `.env` по таблице выше.
4. `sudo systemctl restart dieza-omr-api`; проверить `systemctl is-active dieza-omr-api`, `/health`, вход через браузер владельца и Bearer iOS.

**Откат:** `sudo cp -p /opt/dieza-omr/.env.pre-goauth /opt/dieza-omr/.env && sudo systemctl restart dieza-omr-api`. `omr-deploy rollback` и автооткат CI возвращают только бинарники и статику; `.env` CI не откатывает никогда.

**Заметка:** push, затрагивающий только `docs/**` или `*.md`, не запускает ни тесты, ни выкладку (`paths-ignore` в `ci-cd.yml`); а вот merge кода из этой ветки выкладывается на прод сразу.

## Известные ограничения

- Защита ветки `main` (обязательные проверки, запрет force-push) на бесплатном тарифе приватного репозитория недоступна: дисциплина держится правилами `AGENTS.md`.
- Deploy идёт без ручного подтверждения (environment с reviewers недоступен на бесплатном тарифе): любой push в `main` с зелёными проверками уходит на прод.
- Откат схемы и data-миграций автоматически не выполняется (см. «Схема, data-миграции и откат»).
