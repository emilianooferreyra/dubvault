# Load local env vars (if present) and export them to every recipe.
-include .env
export

# Integration tests create a throwaway schema in this database (internal/platform/dbtest).
TEST_DATABASE_URL ?= $(DATABASE_URL)

MIGRATIONS_DIR := db/migrations

.PHONY: up down migrate migrate-down migrate-status sqlc seed transcode import run test lint check

up: ## Start Postgres and wait until it is healthy
	docker compose up -d --wait

down: ## Stop Postgres (data is kept in the pgdata volume)
	docker compose down

migrate: ## Apply all pending migrations
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

migrate-down: ## Roll back the last migration
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

migrate-status:
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" status

sqlc: ## Generate typed Go code from db/queries
	sqlc generate -f db/sqlc.yaml

seed: ## Wipe the database and load demo data
	go run ./cmd/seed

# Values reach the shell as exported variables ("$$IN"), not pasted into the
# command, so quotes and spaces in a title arrive as they are.
transcode: ## Transcode audio to HLS: make transcode ITEM=<uuid> IN=<file.mp3>
	go run ./cmd/transcoder -item "$$ITEM" -in "$$IN"

import: ## Import a song as a new item: make import IN=<file> [TITLE=] [ARTIST=] [KIND=episode] [COLLECTION=<uuid>]
	go run ./cmd/transcoder -in "$$IN" \
		$${TITLE:+-title "$$TITLE"} $${ARTIST:+-artist "$$ARTIST"} \
		$${KIND:+-kind "$$KIND"} $${COLLECTION:+-collection "$$COLLECTION"}

run: ## Run the HTTP API
	go run ./cmd/api

test:
	go test ./...

lint: ## Run the convention rules in .golangci.yml (golangci-lint 2.15+)
	golangci-lint run ./...

check: lint test ## Everything a change must pass before a commit
