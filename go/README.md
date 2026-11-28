# Dieza OMR на Go

Исторические заметки о переводе проекта на Go + PostgreSQL. Актуальные команды запуска и проверки — в [README проекта](../README.md), порядок выпуска — в [инструкции выкладки](../docs/release-readiness.md).

## Структура

```
go/
├── cmd/
│   ├── api/          # HTTP API сервер
│   ├── worker/       # Обработчик задач распознавания
│   ├── evaluate/     # Сравнение MusicXML
│   ├── train/        # Проверка данных обучения (не обучение)
│   ├── omr-*/        # Диагностика и эксперименты
│   └── dieza-*/      # Импорт/дамп данных Dieza
├── internal/
│   ├── api/          # HTTP handlers, роутинг, аутентификация
│   ├── db/           # PostgreSQL подключение и запросы
│   ├── config/       # Конфигурация из переменных окружения
│   ├── engines/      # Внешние движки (OMR_ENGINE_*_CMD)
│   ├── filestore/    # Раскладка источников и домиграция имён
│   ├── omr/          # OMR-примитивы
│   ├── ml/           # Данные, аугментация, синтез для обучения
│   ├── dieza/        # SSO dieza.net
│   ├── worker/       # Логика воркера
│   ├── probe/        # Диагностические пробы
│   └── evaluate/
└── go.mod

migrations/
└── 001_initial.sql   # Начальная схема PostgreSQL
```

## Быстрый старт

### 1. PostgreSQL

```bash
# Создать базу данных
createdb dieza_omr

# Применить миграции
export OMR_DATABASE_URL="postgres://user:pass@localhost:5432/dieza_omr"
make migrate
```

### 2. Переменные окружения

```bash
export OMR_DATABASE_URL="postgres://user:pass@localhost:5432/dieza_omr"
export OMR_SESSION_KEY="your-secret-key-here"
export OMR_STORAGE_PATH="/var/lib/dieza-omr"
export OMR_PORT="8142"
export OMR_DIEZA_URL="https://dieza.net"
```

### 3. Сборка и запуск

```bash
# Сборка
make build

# Запуск API
./bin/api

# В другом терминале - запуск worker
./bin/worker
```

### 4. Проверка

```bash
curl http://localhost:8142/health
# {"ok":true,"service":"dieza-omr","version":"0.1.0"}
```

## Архитектура

См. [docs/ARCHITECTURE.md](../docs/ARCHITECTURE.md)

### Сервисы и единый вход

1. **API** (Go) — вход, проекты, оплата, промокоды
2. **Worker** (Go) — очередь задач, запуск распознавания
3. **Единый вход** (dieza.net) — аутентификация

### База данных

Одна PostgreSQL для всего:
- `account` — пользователи (связь с dieza.net)
- `score` — загруженные партитуры
- `run` — запуски распознавания (очередь)
- `run_page` — статус по страницам
- `export` — экспортированные файлы
- `correction` — правки пользователей (для обучения)
- `piece`, `sample`, `dataset` — данные для обучения
- `model`, `model_set`, `eval_result` — реестр моделей

### Очередь задач

PostgreSQL `SELECT ... FOR UPDATE SKIP LOCKED` — отдельный брокер не нужен.

Worker берёт задачу из очереди, обрабатывает, помечает как выполненную.

## Следующие шаги

1. **Загрузка файлов** — multipart upload, хранение в storage
2. **Интеграция с движком** — распознавание в Go worker
3. **Экспорт MusicXML** — генерация и отдача файлов
4. **Миграция данных** — перенос из SQLite/file-based storage в PostgreSQL
5. **Stripe/Apple Pay** — интеграция оплаты
6. **Промокоды** — генерация и применение

## Тестирование

```bash
make test
```
