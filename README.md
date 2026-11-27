# Dieza OMR

Распознавание нот: PDF и фотографии → MusicXML. Продукт — Go и PostgreSQL. Собственная U-Net в формате ONNX запускается через ONNX Runtime; сторонние предобученные веса не используются. Контур Go API → PostgreSQL → Go worker → MusicXML и просмотр проверен локально. Состояние production (`omr.dieza.net`) этим не подтверждено. Обучение на Go **не реализовано**.

## Структура

- `go/` — `cmd/api` (HTTP-сервер), `cmd/worker` (очередь распознавания), `cmd/evaluate` (сравнение двух MusicXML), `cmd/train` (только проверка данных); движок — `internal/engine/`.
- `migrations/` — SQL-миграции PostgreSQL.
- `app/static/` — фронтенд, отдаётся Go API.
- `models/` — веса моделей; `testsets/` — структура наборов оценки, пока без проверенных пар.
- `deploy/` — конфигурация nginx, локальная проверка Go API и worker, миграции и скрипты выкладки через systemd.

## Сборка и проверка

`make build` создаёт `bin/api` и `bin/worker` для текущей платформы. Для проверки перед выкладкой из корня репозитория:

```sh
OMR_TEST_DATABASE_URL='postgres:///dieza_omr_test?host=/tmp&port=5433' make check
```

Подставьте URL отдельной тестовой БД `dieza_omr_test` и роль с правом создавать в ней схемы. Не используйте БД приложения. Нужны Go с CGO, Poppler (`pdfinfo`, `pdftoppm`), Verovio и совместимая нативная библиотека ONNX Runtime. При необходимости задайте `ORT_SHARED_LIBRARY_PATH`. `make check` через `deploy/check.sh` выполняет `go build`, `go vet`, тесты Go и HTTP smoke с реальными API и worker на изолированной схеме и временном хранилище. Python и Docker не нужны. `make test` без `OMR_TEST_DATABASE_URL` пропускает PostgreSQL-интеграцию и не заменяет `make check`.

## Конфигурация и локальный запуск

- `OMR_DATABASE_URL`, `OMR_SESSION_KEY` — обязательны для обоих процессов.
- `OMR_STORAGE_PATH` — общее хранилище API и worker (по умолчанию `/var/lib/dieza-omr`), доступное на запись обоим.
- `OMR_PORT` — порт API (по умолчанию `8142`); `OMR_STATIC_DIR` — абсолютный путь к `app/static`. Без переопределения используется `/home/ubuntu/dieza-omr/app/static`, не каталог бинарника.
- `OMR_MODEL_PATH` — путь к собственной ONNX-модели; для запуска задайте абсолютный путь к `models/dieza-unet-v3.onnx`.
- `ORT_SHARED_LIBRARY_PATH` — абсолютный путь к совместимой библиотеке ONNX Runtime (`.so` на Linux, `.dylib` на macOS).
- `OMR_SECRET` — стабильный секрет подписи cookie; `OMR_SSO_SECRET` — общий секрет при использовании WordPress SSO; `OMR_DIEZA_URL` — адрес единого входа (по умолчанию `https://dieza.net`). Секреты на сервере хранятся только в `/opt/dieza-omr/.env`.

Для **новой локальной БД** задайте `OMR_DATABASE_URL` этой БД и запустите из корня репозитория:

```sh
make migrate mode=apply
make migrate mode=check
```

Для существующей БД без реестра миграций см. [порядок проверки и baseline](docs/release-readiness.md#миграции-отдельный-явно-разрешаемый-шаг). Запустите `bin/api` и `bin/worker` в отдельных процессах с настроенным окружением. Проверка API: `curl -fsS http://127.0.0.1:8142/health`.

## Качество и обучение

```sh
(cd go && go build -o ../bin/evaluate ./cmd/evaluate)
bin/evaluate -set choir
bin/evaluate -all
bin/evaluate ACTUAL.musicxml REFERENCE.musicxml
```

`-set` и `-all` из корня репозитория диагностируют наличие пар, не запускают распознавание и не считают метрики (текущая реализация завершает диагностику с кодом 1). Без аргументов программа печатает usage (код 2). Для измерения сначала распознайте исходник worker'ом, затем сравните результат с независимым полностью проверенным эталоном. В шести наборах пока нет проверенных пар, поэтому baseline не измерен; см. [журнал качества](docs/quality-log.md). Smoke проверяет работоспособность конвейера, а не точность нот.

`(cd go && go run ./cmd/train -check-data -data ../ml_data)` проверяет структуру данных, но не обучает, не обновляет веса и не экспортирует ONNX. См. [требования к обучению](docs/go-training.md).

## Выкладка

До выкладки выполните `make check` и локальный `deploy/deploy.sh --dry-run` по [инструкции выпуска и отката](docs/release-readiness.md). Реальная выкладка через SSH/SCP и systemd — только после отдельного одобрения. Бинарники `api`, `worker`, диагностический `omr-bars` и статика выпускаются вместе; миграции — отдельный шаг. Откат переключает весь комплект, не меняя схему или файлы пользователей. Выкладка и проверка production на этой фазе не выполнялись.
