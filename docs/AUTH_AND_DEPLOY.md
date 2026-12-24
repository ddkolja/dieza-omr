# Схема авторизации и деплоя DIEZA.NET / OMR

Актуально на **2026-12-19** (проверено на прод-сервере `vps-2645b6d6`).  
Подробности CI/CD только для OMR — [CICD.md](CICD.md), схема БД OMR — [DATABASE.md](DATABASE.md), реестр проблем — [trouble.md](trouble.md).

> В этом документе намеренно нет секретов, токенов, паролей и значений `.env`. Все секреты хранятся только на сервере (файлы `.env` / `oidc.env` с правами `600`/`640`) и в GitHub Secrets.

---

## 1. Архитектура авторизации (единый вход OIDC)

Все веб- и мобильные сервисы экосистемы аутентифицируются через единый OIDC-брокер **`https://auth.dieza.net`** (`goauth`). Устаревшая система `dieza-sso` / `sso.dieza.net` и локальный вход через `goroda-web` (`/login`, cookie `sid`, `dn_sso`) выведены из эксплуатации **2026-12-19**.

```mermaid
flowchart LR
    User["Пользователь (браузер / iOS)"]
    CF["Cloudflare / nginx (443)"]

    subgraph Services["Сервисы-клиенты (RP)"]
        OMR["omr.dieza.net\n(dieza-omr-api :8142)\nclient_id: omr-web / omr-ios"]
        WP["dieza.net\n(WordPress + dn-oidc.php)\nclient_id: dieza-wp"]
        GAMES["games.dieza.net\n(Next.js goroda-web :3000)\nclient_id: games-web"]
        CRM["a-elita.dieza.net\n(CRM)\nclient_id: crm"]
    end

    subgraph Auth["Единый OIDC-брокер (IdP)"]
        GOAUTH["auth.dieza.net\n(dieza-auth.service :8161)\ngoauth"]
        AUTHDB[("PostgreSQL :5433\nБД dieza_auth (auth.*)")]
    end

    Ext["Внешние провайдеры:\nGoogle, Telegram, GitHub,\nFacebook, Apple"]

    User --> CF
    CF --> OMR
    CF --> WP
    CF --> GAMES
    CF --> CRM
    CF --> GOAUTH

    OMR -- "PKCE S256 (127.0.0.1 auth.dieza.net)" --> GOAUTH
    WP -- "PKCE S256 (127.0.0.1 auth.dieza.net)" --> GOAUTH
    GAMES -- "PKCE S256 (127.0.0.1 auth.dieza.net)" --> GOAUTH
    CRM -- "OIDC" --> GOAUTH

    GOAUTH --> AUTHDB
    GOAUTH --> Ext
```

### 1.1. OIDC-брокер `auth.dieza.net` (`goauth`)

- **Юнит / бинарник:** `dieza-auth.service`, `/opt/dieza-auth/dieza-auth` (`127.0.0.1:8161`), конфиг `/opt/dieza-auth/.env` (`root:dieza-auth 640`).
- **БД:** PostgreSQL 19 на `:5433`, база `dieza_auth` (схема `auth.*`: `users`, `clients`, `federated_identities`, `sessions`, `oauth_codes`, `oauth_ephemeral_states`, `oidc_runtime_states`, `refresh_tokens`, `signing_keys`, `email_tokens`, `totp_backup_codes`).
- **Включённые провайдеры:** `google,telegram,github,facebook,apple` (`PASSWORD_AUTH_DISABLED=true`, регистрация через OAuth — `google`).
- **Discovery:** `https://auth.dieza.net/.well-known/openid-configuration`:
  - `authorization_endpoint`: `https://auth.dieza.net/authorize`
  - `token_endpoint`: `https://auth.dieza.net/oauth/token`
  - `userinfo_endpoint`: `https://auth.dieza.net/userinfo`
  - `end_session_endpoint`: `https://auth.dieza.net/end_session`
  - `jwks_uri`: `https://auth.dieza.net/keys` (`RS256`)
  - `revocation_endpoint`: `https://auth.dieza.net/revoke`
  - Методы: `PKCE S256`, `token_endpoint_auth_methods_supported: ["none", "client_secret_basic"]`.
- **Обход Cloudflare для server-to-server:** в `/etc/hosts` на сервере задано `127.0.0.1 auth.dieza.net`. Все запросы `/oauth/token`, `/userinfo`, `/keys` от `omr`, `wp` и `goroda-web` (работает в `NetworkMode=host`) идут локально через nginx на `127.0.0.1:8161`.
- **Заголовки безопасности / кэширования:** в `/etc/nginx/sites-available/auth.dieza.net` для `/login` и `/oauth/token` задано `Cache-Control: no-store, no-cache, must-revalidate, private` (и `limit_req zone=auth_login` 20 r/m), чтобы кнопка «Назад» не поднимала устаревший `request_id` (TTL `auth_request` — 10 минут).

### 1.2. Зарегистрированные клиенты (`auth.clients`)

Все клиенты используют Authorization Code + **PKCE S256** (публичные клиенты, без `client_secret`):

| `client_id` | Тип | `redirect_uris` | `post_logout_redirect_uris` | Сервис |
|---|---|---|---|---|
| `omr-web` | `web` | `https://omr.dieza.net/auth/callback` | `https://omr.dieza.net/` | Dieza OMR (веб) |
| `omr-ios` | `native` | `scoreomr://auth/callback` | — | ScoreOMR (iOS, Bearer JWT) |
| `crm` | `web` | `https://a-elita.dieza.net/auth/oidc/callback` | `https://a-elita.dieza.net/login` | CRM (`a-elita`) |
| `dieza-wp` | `web` | `https://dieza.net/auth/oidc/callback` | `https://dieza.net/` | Главный сайт (WordPress) |
| `games-web` | `web` | `https://games.dieza.net/api/auth/callback` | `https://games.dieza.net/` | Игры (`goroda-web`) |

### 1.3. Поток входа (Authorization Code + PKCE S256)

```mermaid
sequenceDiagram
    participant B as Браузер
    participant RP as Сервис (OMR / WP / Games)
    participant IdP as auth.dieza.net (goauth)
    participant G as Google / Telegram / Apple / ...

    B->>RP: GET /auth/oidc/login (или /auth/login, /api/auth/login)
    RP-->>B: 302 -> auth.dieza.net/authorize + PKCE S256 + state + nonce<br/>Set-Cookie: *_oidc_state (HttpOnly, Secure, SameSite=Lax, TTL 10m)
    B->>IdP: GET /authorize?...
    IdP-->>B: 302 -> /login?request_id=... (Cache-Control: no-store)
    B->>IdP: Выбор провайдера (/oauth/<provider>/begin?request_id=...)
    IdP->>G: Редирект к внешнему провайдеру
    G-->>IdP: Callback на /oauth/<provider>/callback
    IdP-->>B: 302 -> /authorize/callback -> redirect_uri?code=...&state=...
    B->>RP: GET callback?code=...&state=... (+ cookie *_oidc_state)
    RP->>RP: Сверка state, HMAC, TTL; очистка state-cookie
    RP->>IdP: POST /oauth/token (code + code_verifier, мимо Cloudflare)
    IdP-->>RP: id_token (RS256) + access_token
    RP->>IdP: GET /keys (JWKS, с кэшем) / при необходимости GET /userinfo
    RP->>RP: Проверка подписи RS256, iss, aud, azp, exp, nonce, sub;<br/>маппинг по sub или email_verified === true (с защитой от конфликта sub)
    RP-->>B: Set-Cookie сессии + id_token_hint (Path=logout)<br/>302 -> целевая страница (no-store)
```

### 1.4. Реализация в каждом сервисе

| Сервис | Реализация | Маршруты | Cookies / сессия | Правила привязки пользователя |
|---|---|---|---|---|
| **OMR** (`omr.dieza.net`) | Go (`go/internal/auth/oidc.go`, `go/internal/api/{oidc_handlers,sso}.go`), `OMR_SSO_MODE=oidc`, `OMR_SESSION_KEY` (≥ 32 байт) | `/auth/login`, `/auth/callback`, `/auth/logout`; iOS: `Bearer` JWT и `POST /api/auth/apple` | `omr_account`, `omr_id_token_hint` (`Path=/auth/logout`) | `account_identity ('sso', sub)`, затем подтверждённая почта (`userinfo` fallback при пустом email). Временный `OMR_OPEN_ACCESS` выключен 2026-12-19 |
| **WordPress** (`dieza.net`) | mu-plugin `/var/www/dieza.net/wp-content/mu-plugins/dn-oidc.php` (чистый PHP 8.5 cURL + OpenSSL); профиль — `dn-profile.php` (`/account`) | `/auth/oidc/login`, `/auth/oidc/callback`, `/auth/oidc/logout`; `/login` и `/login/` → `302 /auth/oidc/login`; аварийный вход админа — `/wp-login.php` | `dn_oidc_state` (`wp_salt('auth')`, `Path=/auth/oidc/`), стандартная WP-сессия, `dn_oidc_hint` (`Path=/auth/oidc/logout`) | `usermeta _dn_oidc_sub`, затем `get_user_by('email')` только при `email_verified === true` (конфликт `sub` → `403`). Кнопка входа в `tFI_snippets` `id=6` и `id=8` ведёт на `/auth/oidc/login`. Управление способами входа — `https://auth.dieza.net/profile` |
| **Игры** (`games.dieza.net`) | Next.js 15 (`/root/goroda-build`, контейнер `goroda-web`, `apps/web/lib/oidc.ts`, `lib/session.ts`, `lib/store.ts`), независимый `SESSION_SECRET` (64 hex) в `/root/goroda-build/oidc.env` | `/api/auth/login`, `/api/auth/callback`, `/api/logout`, `/api/me`; `/login` → `302 https://games.dieza.net/api/auth/login` | `games_oidc_state`, `games_sid`, `games_id_token_hint` (host-only, `HttpOnly; Secure; SameSite=Lax`) | `dieza_auth_sub` в `tFI_usermeta`, затем однозначный `email_verified === true` (конфликт `sub` → `409`). Все старые `/api/auth/{google,yandex,telegram,vk,vkid,facebook,apple,apple/native}` и `POST /api/auth/{login,register}` закрыты `410 Gone` |
| **CRM** (`a-elita.dieza.net`) | Отдельный сервис (`:8137`/`:8139`) | `/auth/oidc/callback` | Своя сессия CRM | Клиент `crm` в `auth.clients` |

### 1.5. Кэширование HTML в WordPress (`dieza.net`)

- Серверный `fastcgi_cache dieza_pages` в `/etc/nginx/conf.d/03-dieza-fastcgi-cache.conf` обходит кэш при `wordpress_logged_in_|comment_author_|wp-postpass_|woocommerce_|PHPSESSID` (legacy `sid=` удалён).
- Маршрут `location ^~ /auth/oidc/` в `/etc/nginx/sites-enabled/dieza.net` полностью отключает `fastcgi_cache` и отдаёт `Cache-Control: no-store, no-cache, must-revalidate, private, max-age=0`.
- В `/var/www/dieza.net/wp-config.php`:
  - для залогиненных (`wordpress_logged_in_*`), не-`GET` запросов, `/account`, `/auth/`, `/wp-login.php`, `/wp-admin` — `Cache-Control: private, no-store, no-cache, must-revalidate, max-age=0`;
  - для анонимного HTML — `Cache-Control: no-cache, must-revalidate` (браузер всегда перепроверяет страницу после входа/выхода, поэтому кнопка «Войти» не залипает в локальном кэше).
- В `dn-profile.php` перед `302` редиректом с `/account` вызывается `nocache_headers()`.

### 1.6. Удалённые компоненты старой авторизации (2026-12-19)

- Сервис `dieza-sso` / `sso.dieza.net`: БД `dieza_sso`, `/opt/dieza-sso`, `/var/lib/dieza-sso`, `/var/backups/dieza-sso`, vhost `sso.dieza.net`, сертификат Let's Encrypt, строка `127.0.0.1 sso.dieza.net` в `/etc/hosts`, пользователь `sso-deploy`, `OAUTH_SSO_*` в `/opt/dieza-auth/.env`, `OMR_SSO_LEGACY_ISSUER` в `/opt/dieza-omr/.env`.
- В WordPress: удалены `mu-plugins/dn-sso-bridge.php` и `mu-plugins/dn-omr-access.php`, модалка `dz-modal-reg` (`social_login`) в `tFI_snippets id=6`, legacy-запросы в `dn-profile.php`.
- В `dieza.net` nginx: удалены все 6 прокси-блоков на `127.0.0.1:3000` (`/login`, `/_next/`, `/api/auth/*`, `/api/(logout|me|setup)`, `/api/account/*`).
- В `dieza-omr` `.env`: удалены `OMR_SECRET`, `OMR_OPEN_ACCESS`, `OMR_SSO_SECRET`, `DIEZA_SID_SECRET` (`OMR_MODEL_PATH` **сохранена** — используется `ml.ResolveModelPath` и `lyrics_lex.go`).
- Намеренно оставлены на 2-недельное окно стабильности: `goroda-web:rollback-20261219-233255` и `go/internal/api/legacy_sso.go` (в коде `dieza-omr`, на проде выключен).
- **Ручное действие владельца:** перевыпустить токен Telegram-бота в `@BotFather` (старый был захардкожен в удалённом `dn-sso-bridge.php`).

---

## 2. Схема деплоя

Сервер `vps-2645b6d6` общий (на нём работают другие проекты, MariaDB, два кластера PostgreSQL 19 на `:5433` и `:5434`, Docker). Каждая выкладка затрагивает только свой контур.

### 2.1. Автоматический CI/CD для `dieza-omr`

Источник правды — ветка `origin/main` в GitHub; сервер доступа к репозиторию не имеет. Коммиты, меняющие только `docs/**`, `**/*.md` или `reference/**`, пайплайн не запускают.

```mermaid
flowchart LR
    Push["git push origin main"]
    Test["lint + test\n(shellcheck, schema.hcl==schema.sql,\nschema-lint, gofmt, go build/vet,\nstaticcheck-gate, govulncheck-gate,\ngo test + PG 19)"]
    Smoke["smoke\n(реальные API + worker +\nONNX Runtime + Verovio)"]
    Build["build (linux/amd64, CGO)\napi, worker, omr-bars, omr-gc\n+ app/static + schema.hcl/sql + data/\n+ MANIFEST sha256"]
    Deploy["deploy (flock, omr-deploy)\nожидание active runs -> pg_dump ->\nAtlas diff/lint/apply + data-migrate ->\nбэкап .pre-sha7 -> атомарная замена ->\nrestart dieza-omr-{api,worker}"]
    Health{"Health-check\n127.0.0.1:8142/health\n+ loopback HTTPS\n+ active + journal clean"}
    OK["deployed.log + Telegram OK"]
    RB["Автоматический откат\nбинарников и статики\n(схема не откатывается)"]

    Push --> Test --> Smoke --> Build --> Deploy --> Health
    Health -- "OK" --> OK
    Health -- "Сбой" --> RB
```

- **Ограниченный доступ:** отдельный пользователь `omr-deploy` (`restrict,command="/opt/dieza-omr/deploy/ci-entry.sh"`), разрешены только команды `deploy <sha40>`, `rollback`, `status`.
- **Что обновляет автодеплой:** `/opt/dieza-omr/bin/{api,worker,omr-bars,omr-gc}`, `/home/ubuntu/dieza-omr/app/static`, схему БД `dieza_omr` (expand/contract через Atlas `schema apply` + `data/*.sql`).
- **Что автодеплой намеренно НЕ трогает:** `/opt/dieza-omr/.env`, `/etc/nginx/*`, systemd-юниты, `/var/lib/dieza-omr`, `/opt/dieza-omr/models`, `/opt/dieza-omr/engines`, а также соседние проекты (`dieza-auth`, `dieza.net`, `goroda-web`).
- **Откат `dieza-omr`:** Actions → `rollback` или `ssh omr-deploy@СЕРВЕР rollback` (возвращает бинарники и статику из `.pre-<sha7>`; схему БД откатывают только вручную из `predeploy-*.dump` по решению владельца).
- **Аварийный ручной путь (только при недоступности GitHub Actions):** `deploy/prod-deploy.sh api|worker|all|static` (требует `HEAD == origin/main`).

### 2.2. Деплой остальных компонентов

| Компонент | Где живёт на проде | Как обновляется | Бэкапы и откат |
|---|---|---|---|
| **`dieza-auth` (`goauth`)** | `/opt/dieza-auth/dieza-auth`, `dieza-auth.service`, `.env` (`root:dieza-auth 640`) | Свой пайплайн/деплой (записи в `/opt/dieza-auth/deployed.log`) | Копии `dieza-auth.pre-*`, `.env.pre-*`, дампы `/var/backups/dieza-auth/daily-*.dump` |
| **`dieza.net` (WordPress)** | `/var/www/dieza.net/wp-content/mu-plugins/{dn-oidc,dn-profile}.php`, `wp-config.php`, БД `dieza_wp` (`tFI_snippets`) | Правка через SSH с бэкапом → `php -l` → сброс `/var/cache/nginx/dieza` | Бэкапы в `/var/backups/dieza-auth-migration-*` |
| **`games.dieza.net` (`goroda-web`)** | `/root/goroda-build`, Docker Compose (`docker-compose.override.yml`, `oidc.env` `600`, `NetworkMode=host`) | Тегирование текущего образа в `goroda-web:rollback-<ts>` → `docker compose build && up -d` | Возврат тега `goroda-web:rollback-20261219-233255` или распаковка `/root/goroda-build.bak-20261219-233255.tgz` |
| **Nginx** | `/etc/nginx/sites-available/{omr,dieza,auth,games}.*`, `/etc/nginx/conf.d/03-dieza-fastcgi-cache.conf` | Вручную по SSH: бэкап → правка → `sudo nginx -t` → `sudo systemctl reload nginx` | Восстановление `.bak-*` + `nginx -t && systemctl reload nginx`. Репозиторий `deploy/nginx.conf` синхронизирован с боевым `omr.dieza.net` (включая `omr_upload`/`omr_job`, `'wasm-unsafe-eval'` и `location ^~ /static/vendor/`) |
| **iOS (`ScoreOMR`)** | `apple/ScoreOMR/` | Отдельно через Xcode / App Store | Версионирование App Store |

### 2.3. Резервные копии БД

- **Ежедневный cron:** `/etc/cron.d/dieza-backup` (03:17) → `/usr/local/bin/dieza-backup.sh` (починен 2026-12-19: убран удалённый `dieza_sso`, который обрывал цикл под `set -eu`):
  - `dieza_omr` → `/var/backups/dieza-omr/daily-YYYYMMDD.dump` (хранятся 14 дней, права `600`);
  - `dieza_auth` → `/var/backups/dieza-auth/daily-YYYYMMDD.dump` (хранятся 14 дней, права `600`).
- **Перед каждой автовыкладкой OMR:** `/var/backups/dieza-omr/predeploy-<sha7>-<время>.dump` (хранятся последние 30).
- **Снимок перед миграцией авторизации (2026-12-19):** `/var/backups/dieza-auth-migration-20261219-233105/` (`dieza_auth.dump`, `dieza_wp.sql`, копии nginx, `mu-plugins/`, `.env`, `wp-config.php`, `tFI_snippets_{6,8}`).

---

## 3. Оперативные правила и быстрая диагностика

- **SSH:** не допускать серий неудачных попыток входа (`fail2ban` банит IP ≈ на 10 минут).
- **Секреты:** никогда не читать значения `.env` в вывод и не коммитить их (проверять только имена ключей через `grep -oE '^[A-Z0-9_]+='`).
- **Сверка сервисов:**
  - `systemctl is-active dieza-auth dieza-omr-api dieza-omr-worker nginx`
  - `docker ps --filter name=goroda-web`
  - `curl -fsS https://omr.dieza.net/health` → `200`
  - `curl -fsS https://auth.dieza.net/.well-known/openid-configuration` → `200`
  - `curl -sI https://dieza.net/login` → `302 /auth/oidc/login`
  - `curl -sI https://games.dieza.net/login` → `302 https://games.dieza.net/api/auth/login`
- **Утилита очистки хранилища OMR:** `/opt/dieza-omr/bin/omr-gc -dry-run` (приходит автодеплоем вместе с `api`, `worker`, `omr-bars`; по умолчанию ничего не удаляет при `-dry-run`).
