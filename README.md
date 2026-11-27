# Dieza OMR

Dieza OMR преобразует PDF и фотографии нот в MusicXML/MXL. Сайт и очередь распознавания написаны на Go, состояние хранится в PostgreSQL, файлы — в общем хранилище API и worker. Основной движок использует собственную U-Net через ONNX Runtime.

## Требования

Основной модуль объявляет **Go 1.23 как минимальную версию** в `go/go.mod`; установленный и проверенный здесь компилятор — **Go 1.27.4** (27.11.2026, [официальный выпуск](https://go.dev/dl/)). Отдельный модуль `go/cmd/train-spike` требует Go 1.27.4. Также нужны CGO, PostgreSQL, ONNX Runtime, Poppler (`pdfinfo`, `pdftoppm`) и Verovio. Для полного локального `make check` нужна отдельная тестовая БД. Часть OCR-функций вызывает Tesseract; дополнительные языковые модели не входят в репозиторий.

## Быстрый старт

```sh
git clone https://github.com/ddkolja/dieza-omr.git
cd dieza-omr
cp .env.example .env
# Указать свою БД, ключ сессии и пути к хранилищу/ONNX Runtime.
set -a; . ./.env; set +a
export OMR_STATIC_DIR="$PWD/app/static"
export OMR_MODEL_PATH="$PWD/models/dieza-unet-v3.onnx"
export ORT_SHARED_LIBRARY_PATH=/absolute/path/to/libonnxruntime.so
make build
```

Создайте схему только в **новой или отдельно проверенной** БД: `make migrate mode=apply`. Затем запустите `bin/api` и `bin/worker` отдельными процессами. Проверка API: `curl -fsS http://127.0.0.1:8142/health`. Нельзя применять миграции к существующей production БД без сверки схемы по [инструкции выпуска](docs/release-readiness.md).

## Проверка

```sh
make test
OMR_TEST_DATABASE_URL='postgres:///dieza_omr_test?host=/tmp&port=5433' make check
```

`make test` без тестовой БД пропускает интеграционные проверки PostgreSQL. `make check` проверяет сборку, vet, тесты и HTTP smoke на изолированной схеме; он не измеряет точность нот. Для оценки используйте `go/cmd/evaluate` и проверенный эталон из `testsets/choir/` — порядок в [TESTING](docs/TESTING.md).

## Состав репозитория

- `go/` — API, worker, движок `internal/dieza` + `internal/ml`, оценка и инструменты; Go-модуль находится здесь, не в корне.
- `app/static/` — веб-интерфейс; `apple/` — приложение Apple.
- `migrations/` — схема PostgreSQL; `deploy/` — проверки и скрипты выпуска.
- `models/` — базовая ONNX-модель и словари; `testsets/` и `corpus/verified/` — небольшие проверочные материалы. Большие корпуса, старые веса и рабочие планы не входят в Git.

## Документация

| Документ | Содержание |
| --- | --- |
| [Архитектура](docs/ARCHITECTURE.md) | Компоненты, данные, пути выполнения и границы |
| [Тестирование](docs/TESTING.md) | Проверки продукта и качества распознавания |
| [UI](docs/UI.md) | Пользовательский поток и контракт интерфейса с API |
| [Задание](docs/TASK%20omr.md), [спецификация](docs/omr-spec.md), [музыкальные требования](docs/music-requirements.md) | Целевое поведение продукта |
| [Обучение](docs/go-training.md), [словари](docs/lexicons.md) | Состояние исследований и языковых ресурсов |
| [Выпуск](docs/release-readiness.md), [журнал качества](docs/quality-log.md) | Эксплуатация и измеренные результаты |
| [Правила агента](agent.md) | Короткие правила работы с репозиторием |
| [Go](go/AGENTS.md), [PostgreSQL](migrations/AGENTS.md) | Правила по коду и схеме БД |

Документы о production содержат дату последней проверки. Наличие записи о прежней выкладке не подтверждает состояние сервера сегодня.
