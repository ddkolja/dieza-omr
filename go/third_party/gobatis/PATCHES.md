# Локальные правки gobatis (dieza-omr)

Исходник: github.com/gobatis/gobatis v0.0.0-20241217015933-f416b124896e (MIT, без релизов, не поддерживается с 2024-12).
Подключён через `replace` в `go/go.mod`.

## 1. SQL-инъекция: параметры подставлялись в текст SQL (executor.go, `defaultExecutor.f`)

`xsql.Parse(d.logger.Explain, ...)` включал подстановку значений `#{param}` клиентом: строки экранировались
как `\'` (стиль MySQL), что в PostgreSQL со `standard_conforming_strings=on` закрывает литерал.
Воспроизведение: значение `x\', chr(77)); INSERT INTO victim (v) VALUES (chr(80)); --` выполняло постороннюю вставку.

Правка: `xsql.Parse(nil, ...)` — штатный режим связывания (`#{p}` → `$n` + аргументы драйвера pgx).
Подставленный SQL для лога строится только при `trace/debug`.

Регрессионные тесты: `go/internal/db/inject_test.go`.

## Правила при обновлении
Не заменять каталог целиком новой версией без повторного прогона `inject_test.go`.
