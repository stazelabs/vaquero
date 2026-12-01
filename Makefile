GO          ?= go
BIN         := bin/vaquero
PKG         := github.com/stazelabs/vaquero
# VERSION is the v* tag on HEAD itself, without its "v": a release. Any
# other commit builds as 0.0.0-dev, which never claims to be a release (a
# describe-style 0.1.0-3-gabc would sort below 0.1.0 though it is newer).
VERSION     := $(or $(patsubst v%,%,$(shell git describe --tags --exact-match --match 'v*' 2>/dev/null)),0.0.0-dev)
COMMIT      := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE  := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS     := -s -w -X $(PKG)/internal/version.Version=$(VERSION) -X $(PKG)/internal/version.Commit=$(COMMIT) -X $(PKG)/internal/version.BuildDate=$(BUILD_DATE)
TAILWIND    := ./node_modules/.bin/tailwindcss
CSS_IN      := internal/web/static/css/input.css
CSS_OUT     := internal/web/static/css/tailwind.css
STATICCHECK_VERSION := 2026.2.1
# LINT_TOOLCHAIN is the Go staticcheck runs under. staticcheck 2026.2.1 can't
# read the export data newer Go writes (rechecked under go1.27.3 on
# 2026-11-17: "export data version 5"), so the pin stays until it can.
LINT_TOOLCHAIN      := go1.27.1
TEMPL_VERSION       := v0.3.1020
SQLC_VERSION        := v1.31.1

.DEFAULT_GOAL := help

.PHONY: help tools deps gen templ sqlc icons css notices dev build test test-changed e2e cover cover-check vet lint modernize-check modernize fmt migration db-reset ci clean fixture formula editor

help: ## Show this list (the default)
	@echo "usage: make <target>"
	@echo
	@awk 'BEGIN { FS = ":.*## " } /^[a-z][a-z0-9-]*:.*## / { printf "  %-16s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

tools: ## Install templ, sqlc, goose, air, staticcheck, and npm packages (one time)
	$(GO) install github.com/a-h/templ/cmd/templ@$(TEMPL_VERSION)
	$(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	$(GO) install github.com/pressly/goose/v3/cmd/goose@latest
	$(GO) install github.com/air-verse/air@latest
	$(GO) install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)
	npm install

# deps installs the npm packages the generators need (lucide-static,
# Tailwind) when node_modules is missing or older than package-lock.json, so
# make gen works in a new worktree, which holds none of the main checkout's
# ignored files (VAQ-286). --ignore-scripts runs no package's install script;
# --prefer-offline uses npm's cache first, and with no retries and a fetch
# timeout an offline machine fails in seconds with one line naming the fix.
# A node_modules that is a symbolic link belongs to another checkout and is
# left as it is.
deps: ## Install the npm packages (npm ci --ignore-scripts) when node_modules is missing or older than package-lock.json
	@if [ -L node_modules ]; then exit 0; fi; \
	if [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ]; then exit 0; fi; \
	command -v npm >/dev/null 2>&1 || { echo "make: node_modules is missing or out of date and npm isn't installed: install Node, then run npm ci (or make tools)" >&2; exit 1; }; \
	echo "npm ci --ignore-scripts (node_modules is missing or older than package-lock.json)"; \
	npm ci --ignore-scripts --no-audit --no-fund --prefer-offline --fetch-retries=0 --fetch-timeout=30000 >/dev/null || \
		{ echo "make: npm ci failed (offline?); run npm ci once the network is back (or make tools)" >&2; exit 1; }; \
	touch node_modules/.package-lock.json

templ: ## Generate Go from .templ files
	@out="$$(templ generate 2>&1)"; rc=$$?; printf '%s\n' "$$out"; \
	if [ $$rc -ne 0 ] || printf '%s\n' "$$out" | grep -qE 'parsing error|Command failed'; then \
		echo "ERROR: templ generate failed; generated code was NOT updated." >&2; exit 1; fi

sqlc: ## Generate Go from SQL queries
	cd internal/db && sqlc generate

css: deps ## Build the Tailwind stylesheet
	$(TAILWIND) -i $(CSS_IN) -o $(CSS_OUT) --minify

notices: ## Regenerate the open source notices (internal/legal/third_party.json)
	$(GO) run ./scripts/notices

icons: deps ## Generate the UI glyphs (internal/web/icons/ui_gen.go) from ui.json and lucide-static
	$(GO) run ./internal/web/icons/gen

gen: deps templ sqlc icons css notices ## Run every generator (templ, sqlc, icons, css, notices), installing the npm packages first when needed; generated files are committed

editor: ## Rebuild the vendored editor bundle (needs npm and the network)
	./scripts/editor/build.sh

dev: ## Run the server with hot reload on 127.0.0.1:7879 (logs to tmp/dev.log)
	@# Only the listener on the dev port: 7878 belongs to a real vaquero, and a
	@# plain tcp: match would also signal clients (browsers) holding a connection.
	@lsof -ti tcp:7879 -sTCP:LISTEN | xargs kill 2>/dev/null || true
	@mkdir -p tmp
	@# .air.toml builds with VQ_LDFLAGS, the same -X values as make build, so the
	@# footer shows the commit.
	VQ_LDFLAGS="$(LDFLAGS)" air 2>&1 | tee tmp/dev.log

build: gen ## Generate, then build bin/vaquero for this machine
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build -ldflags="$(LDFLAGS)" -o $(BIN) ./cmd/vaquero

test: ## Run all tests
	CGO_ENABLED=0 $(GO) test ./...

# BASE is the branch test-changed compares against, from its merge base.
BASE ?= main

test-changed: ## Test the packages changed against BASE (main) and their importers; e2e too when templates, CSS or app.js changed
	@mb=$$(git merge-base HEAD $(BASE)) || { echo "test-changed: no merge base with $(BASE)" >&2; exit 1; }; \
	{ git diff --name-only "$$mb"; git ls-files --others --exclude-standard; } | sort -u | CGO_ENABLED=0 $(GO) run ./scripts/testchanged

e2e: ## Run the browser tests in headless Chrome, in E2E_SHARDS processes (4); VQ_E2E_ALL_SIZES=1 runs every size (they skip when no Chrome is installed)
	./scripts/e2e.sh

cover: ## Run tests and list coverage by function
	CGO_ENABLED=0 $(GO) test -coverprofile=coverage.out ./... >/dev/null && $(GO) tool cover -func=coverage.out | sort -k3 -n

cover-check: ## Fail if a package is under its floor in coverage-floors.txt
	./scripts/cover-check.sh

vet: ## Run go vet (the browser tests too, under their e2e tag)
	$(GO) vet ./...
	$(GO) vet -tags e2e ./internal/e2e/

modernize-check: ## Fail if go fix would change anything
	@out="$$($(GO) fix -diff ./... 2>/dev/null)" || true; \
	if [ -n "$$out" ]; then printf '%s\n' "$$out"; echo "modernize-check: run 'make modernize' and commit" >&2; exit 1; fi

modernize: ## Apply go fix modernizations
	$(GO) fix ./...

lint: modernize-check ## Run modernize-check and staticcheck (under LINT_TOOLCHAIN)
	GOTOOLCHAIN=$(LINT_TOOLCHAIN) staticcheck -tags e2e ./...

fmt: ## Format all Go code
	gofmt -w $$(find . -name '*.go' -not -path './node_modules/*' -not -path './.claude/*')

migration: ## Create a migration: make migration name=add_thing
	@test -n "$(name)" || (echo "usage: make migration name=add_thing" && exit 1)
	goose -dir internal/db/migrations create $(name) sql

db-reset: ## Delete the dev data directory (./data)
	rm -rf data

fixture: ## Write the upgrade fixture for a release: make fixture VERSION=X (commit it; never replace one)
	@test "$(origin VERSION)" = "command line" || { echo "usage: make fixture VERSION=X (the release, like 0.1.0)" >&2; exit 2; }
	CGO_ENABLED=0 $(GO) run ./scripts/fixture -version $(VERSION)

formula: ## Print the Homebrew formula for a release from dist/checksums.txt: make formula VERSION=X
	@test "$(origin VERSION)" = "command line" || { echo "usage: make formula VERSION=X (the release, like 0.1.0)" >&2; exit 2; }
	@CGO_ENABLED=0 $(GO) run ./scripts/formula -version $(VERSION)

ci: gen fmt vet lint test cover-check ## The full local gate: gen, fmt, vet, lint, test, cover-check

clean: ## Remove build output
	rm -rf bin tmp coverage.out
