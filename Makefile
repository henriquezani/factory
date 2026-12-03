BIN ?= $(HOME)/.local/bin
WEB := internal/dashboard/web

.PHONY: build install test lint web

# The dashboard's page (React + Vite) is built into $(WEB)/dist, which the Go
# binary embeds. Node is needed to build the engine, not to use it.
$(WEB)/node_modules/.package-lock.json: $(WEB)/package-lock.json
	cd $(WEB) && npm ci --no-audit --no-fund

web: $(WEB)/node_modules/.package-lock.json
	cd $(WEB) && npm run build

build: web
	go build -o bin/factory ./cmd/factory

# Installs factory on PATH. It finds a factory from the working directory
# (.factory/) or in the registry (factory factories add).
install: web
	go build -o $(BIN)/factory ./cmd/factory

test: $(WEB)/node_modules/.package-lock.json
	cd $(WEB) && npm test
	go test ./...

lint:
	test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)
	go vet ./...
