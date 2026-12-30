.PHONY: help build build-debug run run-server run-no-email test test-v test-coverage bench bench-e2e bench-docker docker-build fmt vet lint vulncheck gitleaks release-snapshot setup-hooks clean

export PATH := $(HOME)/go/bin:$(PATH)

# Default target
.DEFAULT_GOAL := help

help: ## Show this help message
	@echo "Available commands:"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

## Development & Building
build: ## Build the production binary (no debug helpers)
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/zotero-arxiv-daily ./go/cmd/zotero-arxiv-daily

build-debug: ## Build the debug/dry-run binary (-tags debug)
	@mkdir -p bin
	go build -tags debug -o bin/zotero-arxiv-daily-debug ./go/cmd/zotero-arxiv-daily

run: ## Run once locally using environment variables from .env (if present)
	@set -a; [ -f .env ] && . ./.env; set +a; go run ./go/cmd/zotero-arxiv-daily -once

run-server: ## Run the Scaleway-compatible HTTP server locally on :8080
	@set -a; [ -f .env ] && . ./.env; set +a; go run ./go/cmd/zotero-arxiv-daily

run-no-email: ## Run dry-run once (-tags debug, NO_EMAIL=true, saves email_output.html)
	@set -a; [ -f .env ] && . ./.env; set +a; DEBUG=true NO_EMAIL=true SAVE_EMAIL_PATH=email_output.html go run -tags debug ./go/cmd/zotero-arxiv-daily -once

docker-build: ## Build the production scratch Docker image (linux/amd64)
	docker build -t zotero-arxiv-daily:latest .

## Testing, Benchmarking & Quality
test: ## Run all unit tests (production and -tags debug builds)
	go test -race ./...
	go test -tags debug -race ./...

test-v: ## Run all unit tests with verbose output
	go test -v -race ./...
	go test -tags debug -v -race ./...

test-coverage: ## Run unit tests and generate HTML coverage report
	@mkdir -p coverage
	go test -coverprofile=coverage/coverage.out ./...
	go tool cover -html=coverage/coverage.out -o coverage/coverage.html
	@echo "Coverage report generated at coverage/coverage.html"

bench: ## Run Go microbenchmarks for reranker and email rendering
	go test -run='^$$' -bench=. -benchmem ./go/internal/reranker/... ./go/internal/email/...

bench-e2e: ## Benchmark the -tags bench binary under host cgroup v2 caps (no Docker needed)
	./scripts/bench/run_host_bench.sh

bench-docker: ## Benchmark the scratch container across Scaleway vCPU/vRAM tiers
	./scripts/bench/run_docker_bench.sh

fmt: ## Format Go source code with gofmt
	find go scripts -name "*.go" -exec gofmt -s -w {} +

vet: ## Run go vet across default, debug, and bench build tags
	go vet ./...
	go vet -tags debug ./...
	go vet -tags bench ./...

lint: ## Run golangci-lint on codebase
	golangci-lint run ./...

vulncheck: ## Run govulncheck vulnerability scanner
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

gitleaks: ## Run gitleaks secret detection locally
	gitleaks detect --config .gitleaks.toml --verbose

## Release & Packaging
release-snapshot: ## Test GoReleaser build without publishing
	goreleaser release --snapshot --clean

## Git & Tooling
setup-hooks: ## Configure git hooks path to .githooks
	git config core.hooksPath .githooks
	chmod +x .githooks/*
	@echo "Git hooks configured to .githooks"

clean: ## Clean built binaries, test artifacts, and coverage reports
	rm -rf bin/ coverage/ ./artifacts/ dist/ email_output.html outputs/
