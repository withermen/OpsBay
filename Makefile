# OpsBay Makefile — Day 1
# Usage: make <target>

SHELL := /bin/bash
.DEFAULT_GOAL := build

PORT ?= 2082
DATABASE_URL ?= postgres://opsbay:opsbay@localhost:5432/opsbay?sslmode=disable
MIGRATIONS_DIR := migrations

.PHONY: help build test web preview lint migrate-up migrate-down clean

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

build: ## Compile all Go packages
	go build ./...

test: ## Run the Go test suite
	go test ./...

web: ## Build the React frontend
	npm --prefix web run build

preview: ## Build + restart the preview server on :2082 and wait for /health
	./scripts/restart-preview.sh

lint: ## Vet all Go packages
	go vet ./...

migrate-up: ## Apply migrations/*.up.sql in order (best effort)
	@command -v psql >/dev/null 2>&1 || { \
		echo "psql not found; skipping migrate-up"; exit 0; }
	@set -e; \
	for f in $$(ls $(MIGRATIONS_DIR)/*.up.sql 2>/dev/null | sort); do \
		echo "applying $$f"; \
		psql "$(DATABASE_URL)" -v ON_ERROR_STOP=1 -f "$$f" \
			|| { echo "WARN: $$f failed (database unreachable?) — continuing"; exit 0; }; \
	done; \
	echo "migrations applied"

migrate-down: ## Revert migrations/*.down.sql in reverse order (best effort)
	@command -v psql >/dev/null 2>&1 || { \
		echo "psql not found; skipping migrate-down"; exit 0; }
	@set -e; \
	for f in $$(ls $(MIGRATIONS_DIR)/*.down.sql 2>/dev/null | sort -r); do \
		echo "reverting $$f"; \
		psql "$(DATABASE_URL)" -v ON_ERROR_STOP=1 -f "$$f" \
			|| { echo "WARN: $$f failed (database unreachable?) — continuing"; exit 0; }; \
	done; \
	echo "migrations reverted"

clean: ## Remove build artifacts and preview state
	rm -f opsbay opsbay-preview coverage.out /tmp/opsbay-preview /tmp/preview.log
	rm -rf web/dist
