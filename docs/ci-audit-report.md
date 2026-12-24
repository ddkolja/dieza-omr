# Отчёт аудита статического анализа и уязвимостей (P2-10)

Дата проверки: 2026-12-18 (модуль `go/`, `go 1.27.4`).

## 1. `govulncheck ./...` (`golang.org/x/vuln/cmd/govulncheck@v1.11.0`)

### Сторонние зависимости (исправлены обновлением `go/go.mod`)

До обновления обнаружены 5 достижимых уязвимостей в 3 модулях:

- `golang.org/x/text` `v0.21.0` → обновлена до `v0.45.0` (`GO-2026-6629`, `GO-2026-5970`)
- `github.com/go-chi/chi/v5` `v5.1.0` → обновлена до `v5.5.0` (`GO-2026-5777`, `GO-2026-5775`)
- `github.com/jackc/pgx/v5` `v5.7.2` → обновлена до `v5.13.0` (`GO-2026-5004`)
- `golang.org/x/image` (добавлена для TIFF/WebP) обновлена с `v0.26.0` до `v0.45.0` (`GO-2026-4815`, `GO-2026-4961`, `GO-2026-5032`, `GO-2026-5061`, `GO-2026-5062`, `GO-2026-5066`, `GO-2026-6222`)

После обновления и `go mod tidy`: **0 уязвимостей в сторонних модулях**.

### Стандартная библиотека Go `1.27.4`

В `go1.27.4` остаются 6 достижимых уязвимостей стандартной библиотеки (все исправлены в `go1.27.5`):

- `GO-2026-7037` (`net/http`, `mime/multipart`)
- `GO-2026-7038` (`encoding/json`)
- `GO-2026-7039` (`mime/multipart`)
- `GO-2026-7049` (`net/http`)
- `GO-2026-7051` (`net/http`)
- `GO-2026-7052` (`net/http/internal/http2`)

В `.github/workflows/ci-cd.yml` используется `go-version: '1.27.x'` (ставит `1.27.5`), а `deploy/ci/govulncheck-gate.sh` с `deploy/ci/govulncheck-baseline.txt` блокирует любые **новые** CVE при сохранении `go 1.27.4` в `go/go.mod`.

## 2. `staticcheck ./...` (`honnef.co/go/tools/cmd/staticcheck@v0.8.2` / 2026.2.2)

Проверена совместимость с Go 1.27 (`staticcheck 2026.2.2 (0.8.2)`). В текущем коде зафиксированы 29 находок (внесены в `deploy/ci/staticcheck-baseline.txt`; `deploy/ci/staticcheck-gate.sh` блокирует любые новые находки):

| Файл | Строка | Код | Сообщение |
|---|---|---|---|
| `internal/api/billing.go` | 301:18 | `U1000` | `func (*Server).verifyAppStoreReceipt is unused` |
| `internal/api/server.go` | 55:15 | `SA1019` | `github.com/go-chi/chi/v5/middleware.RealIP is deprecated` (IP spoofing, GHSA-3fxj-6jh8-hvhx и др.) |
| `internal/api/server.go` | 194:18 | `U1000` | `func (*Server).getAccountFromRequest is unused` |
| `internal/db/access.go` | 34:20 | `ST1005` | `error strings should not be capitalized` |
| `internal/db/access.go` | 34:20 | `ST1005` | `error strings should not end with punctuation or newlines` |
| `internal/db/access.go` | 35:20 | `ST1005` | `error strings should not be capitalized` |
| `internal/db/access.go` | 35:20 | `ST1005` | `error strings should not end with punctuation or newlines` |
| `internal/db/access.go` | 36:20 | `ST1005` | `error strings should not be capitalized` |
| `internal/db/access.go` | 36:20 | `ST1005` | `error strings should not end with punctuation or newlines` |
| `internal/db/db.go` | 63:7 | `U1000` | `const accountColumns is unused` |
| `internal/db/query.go` | 55:6 | `U1000` | `func stmtAll is unused` |
| `internal/dieza/meters.go` | 16:6 | `U1000` | `func rfInt is unused` |
| `internal/dieza/meters.go` | 17:6 | `U1000` | `func rfIsInt is unused` |
| `internal/dieza/meters.go` | 18:6 | `U1000` | `func rfIntVal is unused` |
| `internal/dieza/ml_adapter.go` | 111:4 | `S1011` | `should replace loop with barPositions = append(barPositions, res.Bars[st.ID]...)` |
| `internal/dieza/musicxml.go` | 40:6 | `U1000` | `func ratKey is unused` |
| `internal/dieza/pipeline_test.go` | 31:6 | `U1000` | `func mkHalfNote is unused` |
| `internal/ml/dyn_skel.go` | 22:7 | `U1000` | `type pt is unused` |
| `internal/ml/lyrics_lex.go` | 326:6 | `U1000` | `func plainLatin is unused` |
| `internal/ml/lyrics_ocr.go` | 539:5 | `U1000` | `var nonWordDigitRe is unused` |
| `internal/ml/ort_predict.go` | 106:8 | `U1000` | `const ClassHeadHalf is unused` |
| `internal/ml/staff.go` | 140:6 | `U1000` | `func abs is unused` |
| `internal/ml/staff.go` | 158:6 | `U1000` | `func min is unused` |
| `internal/ml/symbols_extract.go` | 392:5 | `S1011` | `should replace loop with res.Bars[s.ID] = append(res.Bars[s.ID], found...)` |
| `internal/ml/symbols_extract.go` | 603:4 | `S1031` | `unnecessary nil check around range` |
| `internal/ml/synthsvg.go` | 107:26 | `ST1005` | `error strings should not be capitalized` |
| `internal/ml/weights.go` | 88:6 | `U1000` | `func idx3 is unused` |
| `internal/omr/systems.go` | 159:6 | `U1000` | `func abs is unused` |
| `test/viewer_check/main.go` | 123:15 | `ST1005` | `error strings should not be capitalized` |
