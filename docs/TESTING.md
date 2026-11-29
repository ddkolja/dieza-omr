# Тестирование Dieza OMR

## Уровни проверки

| Проверка | Команда | Что подтверждает |
| --- | --- | --- |
| Сборка API и worker | `make build` | Код компилируется для текущей платформы |
| Тесты Go | `make test` | Юнит-тесты и доступные интеграционные тесты |
| Полный локальный gate | `OMR_TEST_DATABASE_URL=<URL отдельной test-БД> make check` | Build, vet, Go-тесты и HTTP smoke с реальными API и worker |
| Скрипты выкладки | `sh tests/deploy.sh` и `sh tests/migrate.sh` | Контракты shell-скриптов и миграций |
| Точность нот | `cd go && go run ./cmd/evaluate ACTUAL.musicxml REFERENCE.musicxml` | Музыкальное совпадение с эталоном |
| «Сосна»: эталон и музыкальные инварианты | `cd go && go run ./test/sosna_eval -actual out.musicxml` | Счёт по партиям, затакт, диапазон сопрано (нет ноты метронома), регистр текста, нумерация тактов; тесты `go test ./test/...` работают без ONNX на записанном выводе |

`make check` требует отдельную PostgreSQL БД, Poppler, Verovio и ONNX Runtime. Он не должен обращаться к production. `make test` без `OMR_TEST_DATABASE_URL` пропускает PostgreSQL-интеграцию. Успешный smoke модели доказывает только возможность инференса, а не точность нот.

## Локальный запуск `make check` (macOS)

```bash
brew install onnxruntime   # один раз; Poppler и Verovio тоже нужны
export ORT_SHARED_LIBRARY_PATH=/opt/homebrew/lib/libonnxruntime.dylib
export OMR_TEST_DATABASE_URL="postgres://omr_test@localhost:5433/dieza_omr_test?sslmode=disable"   # brew postgresql@19, trust-auth
make check
```

Без `ORT_SHARED_LIBRARY_PATH` смоук падает на загрузке библиотеки. На сервере (`sniper`) ONNX Runtime 1.32.0 уже стоит в `/usr/local/lib`, ничего ставить не нужно.

## Платформы

`go test ./...` из `go/` проходит на Linux, macOS и Windows: юнит-тесты не зависят от POSIX-shell и симлинков. Для `make check` нужны Go 1.27.4 с CGO и ONNX Runtime, Poppler (`pdfinfo`, `pdftoppm`), Verovio и `tesseract`; без них соответствующие тесты сами делают `t.Skip`, а проверка шапки остаётся без OCR.

- Тесты внешних движков запускают helper-process через `os.Executable()` с `-test.run=TestEngineHelperProcess`, а не `sh`/`.sh`-фикстуры.
- `OMR_ENGINE_<ID>_CMD` разбирается без оболочки: пути с пробелами заключать в двойные или одинарные кавычки.
- Фикстура загрузки — `testsets/fixtures/three-pages.pdf` (3 **пустые** страницы, без нотоносцев: годится только для загрузки, предпросмотра и выбора страниц). Распознавание на ней всегда падает с «не найдено систем (нотных станов)». Для `TestSmoke` используется `testsets/fixtures/smoke-score.pdf` (одна страница A4 с нотами, 149 нот; получена из корпуса `ml_data/lieder_mxl` через Verovio → SVG → печать в PDF в headless Chrome).
- PostgreSQL-тесты берут отдельную БД из `OMR_TEST_DATABASE_URL`.

## Измерение качества

1. Выбрать один и тот же проверенный исходник и версию ground truth, например `testsets/choir/scores/sosna-taneev.pdf` и `testsets/choir/ground_truth/sosna-taneev.musicxml`.
2. Получить вывод старой и новой версии одним способом при одинаковых параметрах. Не править ноты вручную в результате.
3. Выполнить `evaluate` для обоих результатов, сохранить числитель/знаменатель метрик, версию модели, коммит, параметры и происхождение файлов в [quality-log](quality-log.md).
4. Для смены модели или движка не полагаться на количество тактов в журнале worker и локальный взгляд на первые такты: это не метрика совпадения с эталоном.

Последняя записанная лучшая конфигурация в журнале — revert движка с моделью v6, 331/450 нот и 72/100 тактов на «Сосне». Это датированный результат, не утверждение о текущем состоянии сервера.

## Проверка интерфейса

На изолированном запуске пройти вход → загрузка → выбор страниц → запуск → прогресс → просмотр → скачивание MusicXML/MXL и вариант без размера → правка высоты и повторное открытие результата. Проверить ошибки HTTP и консоли браузера. Маршруты и ожидаемые ответы сверять с [UI](UI.md), `app/static/ui.js` и `go/internal/api/server.go`.

После фактической выкладки отдельно проверить `systemctl is-active` для API и worker, локальный и публичный `/health`, загрузку статики и журналы сервисов. Локальные тесты не заменяют эту проверку; порядок описан в [инструкции выпуска](release-readiness.md).
