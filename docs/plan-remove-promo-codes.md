# Убрать промокоды и закрыть запуск распознавания без права

Сохранён: 2026-12-04 18:14 (локальное время Mac).

## Goal

После выкладки ни один аккаунт без подписки/выдачи не может **запустить или возобновить** распознавание, а промокоды удалены из кода, админки, интерфейса и схемы БД.

## Что выяснено (факты, проверено на проде `dieza_omr` 04.12.2026)

**Проверка в коде есть.** `go/internal/api/runs.go:211` (`handleRecognize`) вызывает `s.svc.Entitled(...)` и отдаёт `403 {"error":"no_access"}`. Есть и зелёный тест на это: `go/internal/api/server_test.go:488` (`h.start(...).want(t, 403)`, проверка `error == "no_access"`, `url == "/subscribe"`, `run` не создан).

**Дыра — в окружении, а не в коде.** На проде в `/opt/dieza-omr/.env` стоит `OMR_OPEN_ACCESS=1`. `go/cmd/api/main.go:35` читает флаг и вызывает `database.SetOpenAccess(true)`; `go/internal/db/access.go:23` в этом режиме возвращает `true` любому аккаунту. Отсюда «любой может запустить».

Цифры на проде:

```
accounts 10 · admins 1 (dieza_uid=1) · entitlements 3 (все grant) · активных 1
runs 96: 71 у админа, 2 по grant, 23 у аккаунта без права (1 аккаунт)
promo_code 0 строк · promo_redemption 0 строк  → промокоды ни разу не создавались
QA-аккаунт dieza_uid=990001 имеет entitlement valid_until = infinity (разрешён владельцем)
constraint: entitlement_source_check CHECK (source IN ('stripe','appstore','grant','promo'))
```

**Вторая дыра.** `go/internal/api/edits.go:25` (`handleResume`) не проверяет право: прерванный запуск можно возобновить без подписки.

**Третья (UX).** `app/static/ui.js:11` уводит на `/subscribe` только по HTTP 402, а сервер отдаёт 403 с `error=no_access`, поэтому человек видит только всплывающее сообщение, а не страницу оплаты.

## Подход

Четыре независимые выкладки, каждая безопасно откатывается:

1. **Код:** удалить механизм `OMR_OPEN_ACCESS`, добавить проверку права в `handleResume`, поправить UX 403. Схема БД не меняется.
2. **Код:** удалить промокоды из API, админки, БД-слоя, интерфейса, тестов и документации. Таблицы пока остаются (старый код продолжает компилироваться при откате — expand/contract).
3. **Миграция:** `promo_code`, `promo_redemption` удаляются, `CHECK` на `entitlement.source` сужается до `('stripe','appstore','grant')`. Отдельная выкладка — только после того, как выкладка 2 уже на проде.
4. **Гигиена:** убрать `OMR_OPEN_ACCESS` из `/opt/dieza-omr/.env` (после выкладки 1 флаг уже игнорируется кодом, рестарт не обязателен).

## Шаги

### Шаг 1. Удалить `TestOpenAccessEntitlesEveryone` (тест снятого режима)

Файл `go/internal/db/db_test.go`, удалить целиком функцию (около строк 310–327):

```go
func TestOpenAccessEntitlesEveryone(t *testing.T) { ... }
```

Оставить `TestEntitled` (следующая функция) — он и доказывает, что без права доступа нет.

### Шаг 2. Убрать режим «открыто всем» из слоя БД

`go/internal/db/db.go`: удалить поле и метод, а также импорт `sync/atomic`, если он больше нигде не используется:

```go
	openAccess atomic.Bool // временный режим «распознавание открыто всем» (OMR_OPEN_ACCESS=1)
```

```go
// SetOpenAccess включает или выключает режим, при котором право на распознавание есть у любого аккаунта.
// Данные о правах (entitlement) режим не меняет: после выключения всё работает как раньше.
func (d *DB) SetOpenAccess(on bool) { d.openAccess.Store(on) }
```

`go/internal/db/access.go`: в `Entitled` удалить первые три строки:

```go
	if d.openAccess.Load() {
		return true, nil
	}
```

`go/cmd/api/main.go`: удалить блок (строки 35–39):

```go
	// Временное открытие распознавания всем аккаунтам; закрыть — убрать переменную и перезапустить api.
	if os.Getenv("OMR_OPEN_ACCESS") == "1" {
		database.SetOpenAccess(true)
		log.Printf("WARNING: OMR_OPEN_ACCESS=1 — recognition is open to every account")
	}
```

Если `go build ./...` сообщает `"os" imported and not used` — удалить `"os"` из блока импортов `main.go`.

Проверка:

```bash
cd /Users/nikolai/Coding/omr/go && go build ./... && go vet ./...
```

Ожидаемо: пустой вывод, код возврата 0.

### Шаг 3. Тест на возобновление без права (сначала красный)

Добавить в `go/internal/api/jobs_flow_test.go` (рядом с `TestRunLifecycleCancelResumeConfirm`):

```go
func TestResumeRequiresEntitlement(t *testing.T) {
	f := newFlow(t)
	f.h.start(t, f.owner, f.job.ID, selectPages).want(t, 202)
	f.setRun(t, f.runID(t), "interrupted")
	f.exec(t, `DELETE FROM entitlement`) // права снимаем у всех: в тестовой БД владелец один
	f.h.request(t, "POST", f.path+"/resume", f.owner, "application/json", nil).want(t, 403)
}
```

Запуск (ожидаемо — провал, 200 вместо 403):

```bash
cd /Users/nikolai/Coding/omr/go && OMR_TEST_DATABASE_URL="$OMR_TEST_DATABASE_URL" go test -count=1 -run TestResumeRequiresEntitlement ./internal/api
```

Ожидаемо: `--- FAIL: TestResumeRequiresEntitlement` и `want 403, got 200`.

### Шаг 4. Проверка права в `handleResume`

`go/internal/api/edits.go`, в начало `handleResume` (после `idParam := chi.URLParam(r, "id")`):

```go
	// Возобновление — такой же запуск: без права возвращаемся на страницу подписки.
	entitled, err := s.svc.Entitled(ctx, account.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !entitled {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{
			"error":  "no_access",
			"detail": "Распознавание доступно по подписке",
			"url":    "/subscribe",
		})
		return
	}
```

Внимание: ниже в функции уже есть `var err error` внутри ветки `else` — переименовать локальную переменную в этой ветке (`sErr`), иначе компилятор ругнётся на перекрытие; либо объявить `entitled` без `err`:

```go
	entitled, entErr := s.svc.Entitled(ctx, account.ID)
	if entErr != nil { ... }
```

Повторить прогон из шага 3 — ожидаемо `PASS`.

### Шаг 5. UX: 403 ведёт на страницу подписки

`app/static/ui.js`, в функции `api` после разбора тела (`let body; ...`) и до `if (!r.ok) throw ...`:

```js
    if (!r.ok && body && body.error === 'no_access') {
      location.href = '/subscribe';
      throw Error(typeof body.detail === 'string' ? body.detail : 'Распознавание — по подписке');
    }
```

### Шаг 6. Удалить маршруты промокодов

`go/internal/api/server.go` — удалить четыре строки:

```go
	s.router.Post("/admin/access/promo", s.withAuthPage(s.handleAdminPromo))
	s.router.Post("/admin/access/promo-toggle", s.withAuthPage(s.handleAdminPromoToggle))
	s.router.Get("/promo", s.withAuthPage(s.handlePromo))
	s.router.Post("/promo", s.withAuthPage(s.handlePromoPost))
```

### Шаг 7. Удалить страницы промокодов и ссылки на них

`go/internal/api/pages.go`:

- удалить функции `handlePromo` и `handlePromoPost` целиком (от `// handlePromo показывает форму...` до конца `handlePromoPost`);
- удалить строку `var _ = time.Now` и импорт `"time"`, если он больше не нужен (проверить `go build`);
- в `handleSubscribe` заменить блок ссылок

```go
<a class="link" href="/promo">Есть промокод</a><a class="link" href="/">← К моим нотам</a><a class="link" href="/auth/logout">Выйти</a>
```

на

```go
<a class="link" href="/">← К моим нотам</a><a class="link" href="/auth/logout">Выйти</a>
```

### Шаг 8. Удалить админку промокодов

`go/internal/api/admin.go`:

- удалить блок от комментария `// Promos table` до `fmt.Fprint(w, `</table></section>`)` включительно (таблица и форма создания);
- удалить вызов и разбор `promos, err := s.svc.PromoCodes(ctx)` с обработкой ошибки (если `err` больше не нужен — поправить сигнатуру использования);
- удалить функции `handleAdminPromo` и `handleAdminPromoToggle` целиком.

`go/internal/service/admin.go`: удалить методы `PromoCodes`, `CreatePromoCode`, `SetPromoActive` (импорт `time`/`errors` — если станут не нужны, убрать).

`go/internal/db/admin.go`: удалить `PromoRow`, `ListPromoCodes`, `CreatePromoCode`, `SetPromoActive`.

### Шаг 9. Удалить промокоды из слоя БД

`go/internal/db/access.go`: удалить `promoRow`, `ErrPromoUnknown`, `ErrPromoUsed`, `ErrPromoLimit`, `RedeemPromo` целиком. Комментарий к `Entitled` сократить до `// Entitled сообщает, открыто ли распознавание: администратор или действующее право (подписка, выдача).`

`go/internal/db/queries/mappers/access.xml`: удалить элементы `lock_promo`, `insert_redemption`, `bump_used`, `grant_promo`, `list_promo_codes`, `create_promo_code`, `set_promo_active`; в шапке файла убрать упоминания промокодов и абзац про порядок блокировок в redeem.

### Шаг 10. Удалить тесты промокодов

- `go/internal/db/db_test.go`: удалить хелпер `promo(...)`, `TestRedeemPromo`, `TestRedeemPromoExtendsFromCurrentEnd`, `TestRedeemPromoConcurrentLimit`.
- `go/internal/db/admin_billing_test.go`: `TestAdminGrantsAndPromos` переименовать в `TestAdminGrants` и удалить всё от строки `if err := d.CreatePromoCode(ctx, "SPRING", ...)` до конца проверок промо (grant-часть оставить).
- `go/internal/api/jobs_flow_test.go`: удалить строку `h.request(t, "POST", "/admin/access/promo", userCookie, "application/x-www-form-urlencoded", strings.NewReader("code=X&days=1")).want(t, 403)` и блок `// Промокоды: создание и отключение.` с проверками `promo_code`; удалить импорт `strings`, если он больше не используется.

### Шаг 11. Документация

- `docs/DATABASE.md`: убрать `promo` из `source in (...)` (строка ~79), удалить строки таблиц `promo_code` (80) и `promo_redemption` (124), строки 146–147 про использование; раздел про `002_support_promo.sql` пометить: «таблицы `promo_*` удалены миграцией `009_drop_promo.sql`».
- `docs/ARCHITECTURE.md`: убрать `/promo` и `/admin/access/promo*` из таблиц маршрутов (строки 124–125), `promo` из перечня `source` (169), абзац «Промокоды:» (176).
- `docs/UI.md`: убрать `/promo` из таблицы (13), в абзаце (5) заменить «путь к подписке или промокоду» на «страницу подписки».
- `docs/trouble.md`, `docs/quality-log.md` — историю НЕ править; добавить новую запись о закрытии открытого доступа.

### Шаг 12. Полный локальный прогон

```bash
cd /Users/nikolai/Coding/omr
export OMR_TEST_DATABASE_URL="postgres://omr_test@localhost:5433/dieza_omr_test?sslmode=disable"
cd go && go build ./... && go vet ./... && OMR_RUN_SMOKE=0 go test -count=1 ./internal/db ./internal/api ./internal/service
```

Ожидаемо: три строки `ok dieza-omr/internal/...`, ни одного `FAIL`.

```bash
cd /Users/nikolai/Coding/omr && make check
```

Ожидаемо: `CHECK OK` (нужны Poppler, Verovio, ONNX Runtime).

Проверка, что промокодов в коде не осталось:

```bash
cd /Users/nikolai/Coding/omr && grep -rni 'promo' --include='*.go' --include='*.js' --include='*.xml' go/ app/ | grep -v '_test.go' | wc -l
```

Ожидаемо: `0`.

### Шаг 13. Выкладка 1+2 (код) и проверка прода

```bash
cd /Users/nikolai/Coding/omr
git add -A && git commit -m "fix(access): запуск и возобновление только по праву; убраны промокоды"
git push origin main
gh run watch
```

Ожидаемо: job `deploy` зелёный.

Проверка прода:

```bash
curl -s https://omr.dieza.net/health
# {"ok":true,"service":"dieza-omr","version":"0.1.0"}

ssh sniper 'journalctl -u dieza-omr-api -n 50 --no-pager | grep -c "OMR_OPEN_ACCESS" || true'
# 0 — предупреждение о режиме «открыто всем» больше не печатается

ssh sniper "sudo -n -u postgres psql -d dieza_omr -tAc \"select count(*) from entitlement where valid_until > now()\""
# 2 (grant + infinity QA-аккаунта) — права не тронуты

curl -s -o /dev/null -w '%{http_code}\n' https://omr.dieza.net/promo
# 404 (маршрут удалён)
```

Отрицательная проверка доступа на проде выполняется вручную владельцем: зайти аккаунтом **без** права, нажать «Запустить» → должно увести на `/subscribe`. SQL-подтверждение, что право действительно только у двух аккаунтов, — команда выше.

### Шаг 14. Миграция `009_drop_promo.sql` (выкладка 3)

Создать `migrations/009_drop_promo.sql` ровно с таким содержимым:

```sql
-- ci:allow-destructive промокоды удалены из продукта; на проде 0 строк в promo_code и promo_redemption (проверено 04.12.2026), функциональность выложена в выкладке 1+2
DROP TABLE IF EXISTS promo_redemption;
DROP TABLE IF EXISTS promo_code;

ALTER TABLE entitlement DROP CONSTRAINT IF EXISTS entitlement_source_check;
ALTER TABLE entitlement ADD CONSTRAINT entitlement_source_check
  CHECK (source IN ('stripe','appstore','grant'));
```

```bash
cd /Users/nikolai/Coding/omr
atlas migrate hash --dir file://migrations
sh deploy/ci/migration-lint.sh HEAD~1
# migration-lint: migrations/009_drop_promo.sql содержит allow-destructive с причиной
git add migrations/009_drop_promo.sql migrations/atlas.sum
git commit -m "migrations(009): удалены promo_code и promo_redemption, source без promo"
git push origin main
gh run watch
```

Проверка на проде после деплоя:

```bash
ssh sniper "sudo -n -u postgres psql -d dieza_omr -tAc \"select count(*) from information_schema.tables where table_name like 'promo%'\""
# 0
ssh sniper "sudo -n -u postgres psql -d dieza_omr -tAc \"select pg_get_constraintdef(oid) from pg_constraint where conname='entitlement_source_check'\""
# CHECK ((source = ANY (ARRAY['stripe'::text, 'appstore'::text, 'grant'::text])))
```

### Шаг 15. Убрать флаг из `.env` (гигиена)

```bash
ssh sniper 'sudo cp -a /opt/dieza-omr/.env /var/backups/dieza-omr/env-pre-openaccess.$(date +%F-%H%M).bak && sudo sed -i "/^OMR_OPEN_ACCESS=/d" /opt/dieza-omr/.env && (sudo grep -c OMR_OPEN_ACCESS /opt/dieza-omr/.env || echo "флаг удалён")'
```

Ожидаемо: `флаг удалён` (grep возвращает 1 при отсутствии совпадений). Рестарт не нужен: после выкладки 1 код не читает переменную.

## Тесты / валидация

| Что | Команда | Ожидаемо |
|---|---|---|
| Без права нет доступа | `go test -run TestEntitled ./internal/db` | PASS |
| Запуск без права | `go test -run TestStartRequiresEntitlement ./internal/api` (существующий, `server_test.go:488`) | PASS |
| Возобновление без права | `go test -run TestResumeRequiresEntitlement ./internal/api` (новый) | PASS |
| Промокоды удалены | `grep -rni promo go/ app/ --include='*.go' --include='*.js' --include='*.xml' \| wc -l` | 0 |
| Схема без промо | SQL-проверка из шага 14 | 0 таблиц, CHECK из 3 значений |
| Доступ на проде | SQL `count(*) from entitlement where valid_until>now()` | 2 |

## Риски и как их снимаем

- **Аккаунт с 23 историческими запусками после выкладки 1 получит 403.** Это цель задачи, но историю не удаляем: run и результаты остаются читаемыми. Владелец предупреждён в этом плане.
- **Миграция destructive.** Падение отката: старый код с `/promo` упадёт с 500 на отсутствующей таблице. Поэтому drop — отдельной выкладкой и только после подтверждения, что промо не нужны. Автодеплой сам делает `predeploy-*.dump` перед миграцией.
- **Правка `.env` руками на проде** — исключение из правила «прод руками не менять»; безопасно, потому что код уже не читает флаг, и делается с бэкапом.
- **Мобильное приложение** ожидает 403 — код ответа не меняем (не переводим на 402), правим только веб-клиент.
- **`infinity` у QA-аккаунта 990001** остаётся: он и дальше видит всё; проверять отрицательный сценарий на нём нельзя.

## Открытые вопросы (нужен ответ владельца)

1. Подтвердить удаление таблиц `promo_code` и `promo_redemption` миграцией 009 (данных нет, потерь не будет, откат к промо после этого невозможен).
2. Подтвердить, что аккаунту с 23 запусками доступ не выдаётся — он переходит на подписку.
