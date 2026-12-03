# Load local env vars (if present) and export them to every recipe.
-include .env
export

MIGRATIONS_DIR := db/migrations

.PHONY: up down migrate migrate-status sqlc run test

up: ## Start Postgres and wait until it is healthy
	docker compose up -d --wait

down: ## Stop Postgres (data is kept in the pgdata volume)
	docker compose down

migrate: ## Apply all pending migrations
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

migrate-status:
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" status

sqlc: ## Generate typed Go code from db/queries
	sqlc generate -f db/sqlc.yaml

run: ## Run the HTTP API
	go run ./cmd/api

test:
	go test ./...
