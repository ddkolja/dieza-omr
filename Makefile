.PHONY: build test check clean migrate

# Сборка всех бинарников
build:
	cd go && go build -o ../bin/api ./cmd/api
	cd go && go build -o ../bin/worker ./cmd/worker

# Local pre-deploy gate; requires OMR_TEST_DATABASE_URL and OMR runtime tools.
check:
	./deploy/check.sh

# Запуск тестов
test:
	cd go && go test ./...

# Очистка
clean:
	rm -rf bin/

# Explicit migration mode and connection; see docs/release-readiness.md.
migrate:
	@sh deploy/atlas-migrate.sh "$${mode:-}" "$${through:-}"

# Создание новой миграции (usage: make migration name=004_add_foo)
migration:
	@touch migrations/$(name).sql
	@echo "-- Migration $(name)" > migrations/$(name).sql
	@atlas migrate hash --dir file://migrations
	@echo "Created migrations/$(name).sql"
