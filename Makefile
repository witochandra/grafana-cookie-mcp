.PHONY: help build run test vet clean

help: ## Show this help.
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make <target>\n\nTargets:\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  %-14s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build the grafana-cookie-mcp binary into ./bin.
	@mkdir -p bin
	go build -o bin/grafana-cookie-mcp .

run: ## Run the MCP server in stdio mode (loads .env automatically).
	go run .

test: ## Run the test suite.
	go test ./...

vet: ## Run go vet.
	go vet ./...

clean: ## Remove ./bin and build artifacts.
	rm -rf bin
