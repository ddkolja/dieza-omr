.PHONY: build test check lint clean schema-diff schema-apply schema-verify schema-sql data-apply psql sql

# Сборка всех бинарников
build:
	cd go && go build -o ../bin/api ./cmd/api
	cd go && go build -o ../bin/worker ./cmd/worker
	cd go && go build -o ../bin/omr-bars ./cmd/omr-bars
	cd go && go build -o ../bin/omr-gc ./cmd/omr-gc

# Local pre-deploy gate; requires OMR_TEST_DATABASE_URL and OMR runtime tools.
check:
	./deploy/check.sh

# Статический анализ и проверка уязвимостей (блокировка новых находок относительно baseline)
lint:
	cd go && sh ../deploy/ci/staticcheck-gate.sh ../deploy/ci/staticcheck-baseline.txt go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
	cd go && sh ../deploy/ci/govulncheck-gate.sh ../deploy/ci/govulncheck-baseline.txt go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# Запуск тестов
test:
	cd go && go test ./...

# Очистка
clean:
	rm -rf bin/

# Декларативная схема Atlas; URL баз и dev-БД — только в .env.
schema-diff:
	@sh deploy/atlas-schema.sh diff

schema-apply:
	@sh deploy/atlas-schema.sh apply

schema-verify:
	@sh deploy/atlas-schema.sh verify

schema-sql:
	@sh deploy/atlas-schema.sh sql

# Одноразовые data-миграции (data/*.sql); на проде — через автовыкладку.
data-apply:
	@sh deploy/ci/data-migrate.sh "$${OMR_DATABASE_URL:-}"

# Произвольные SQL-запросы к БД OMR (OMR_DATABASE_URL): без q — интерактивный psql.
psql:
	@sh deploy/psql.sh $(if $(q),-c "$(q)")

sql:
	@test -n "$(f)" || { echo 'usage: make sql f=path/to/query.sql' >&2; exit 1; }
	@sh deploy/psql.sh -f "$(f)"
