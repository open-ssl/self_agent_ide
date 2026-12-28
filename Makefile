.DEFAULT_GOAL := help
.PHONY: help deskdive setup dev run install test state-test race-test router-test typecheck lint build dmg windows ai-helper clean doctor wails-build wails-run wails-test wails-dmg release

WAILS_ENV = CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 MACOSX_DEPLOYMENT_TARGET=12.0

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

deskdive: ## Fetch the pinned DeskDive binary into bin/ (checksum-verified; GUI mode drives the desktop through it; NO_DESKDIVE=1 skips)
	@if [ -n "$(NO_DESKDIVE)" ]; then echo "skipping DeskDive (NO_DESKDIVE set)"; else ./scripts/fetch-deskdive.sh; fi

setup: ## Install dependencies (pnpm install, Go modules)
	pnpm install
	go mod download

build: deskdive ## Build UI (cmd/selfide/dist-web) + Go binary (bin/selfide) + bin/deskdive
	node --no-warnings scripts/gen-defaults.mjs
	npx vite build -c config/vite.config.ts
	$(WAILS_ENV) go build -tags production -trimpath -ldflags="-w -s" -o bin/selfide ./cmd/selfide

dev: build ## Build and run the app
	./bin/selfide

run: dev ## Same as dev

dmg: $(if $(SKIP_TESTS),,test) build ai-helper ## Package .app + .dmg (dist-wails/), reinstall /Applications/Self IDE.app and restart it (INSTALL=0: only open the folder; SKIP_TESTS=1 skips the tests)
	./scripts/wails-package.sh
	@if [ "$${INSTALL:-1}" = "0" ]; then cd dist-wails && open .; else ./scripts/install-app.sh; fi

release: ## Publish a GitHub release: test, build DMG, tag v<version> (build/wails/Info.plist), push, gh release create (SKIP_TESTS=1, NOTES="...")
	./scripts/release.sh

install: ## Reinstall the last build (dist-wails/Self IDE.app) into /Applications and restart it
	./scripts/install-app.sh

test: ## Run tests (vitest + Go vet and tests + chat-state checks)
	pnpm test
	$(WAILS_ENV) go vet ./... && $(WAILS_ENV) go test ./...
	@$(MAKE) --no-print-directory state-test

state-test: ## Chat state reaches the agent in every mode, after mode/model switches, cuts and pre-check blocks (deterministic, no CLI)
	$(WAILS_ENV) go test -v -count=1 ./internal/agent -run 'ChatState|PreCheck|BlockedRequest|ClipNever|AnalystReport|CheckAnswerBudget|KeepVerdict|CheckWithoutVerdict'
	$(WAILS_ENV) go test -v -count=1 ./internal/workspaces -run OutputCap

race-test: ## Parallel executors under the race detector (fake CLIs): no races, blocks or leaked processes
	$(WAILS_ENV) go test -race -count=1 ./internal/workspaces ./internal/agent -run 'Parallel|Stopped|Timeout|Huge|LineWriter|Dispatch|Trimmed|TaskStats|Executor'

router-test: ## Router backtest: routing and effort of every mode from ~/.self_ide (optional)
	@bash scripts/router-test.sh

typecheck: ## TypeScript type check
	pnpm typecheck

lint: typecheck ## Lint (= typecheck)

ai-helper: ## Build the Apple Intelligence Swift helper (requires macOS 26+)
	@echo "Note: Apple Intelligence (FoundationModels) requires macOS 26+ and Xcode 26+."
	-swift build -c release --package-path native/ai-helper

windows: ## Cross-build Windows x64 from macOS: dist-windows/SelfIDE.exe + SelfIDE-Setup.exe (needs makensis) or a zip fallback
	node --no-warnings scripts/gen-defaults.mjs
	npx vite build -c config/vite.config.ts
	./scripts/windows-package.sh

clean: ## Remove build artifacts (bin, cmd/selfide/dist-web, dist-wails, dist-windows, native/ai-helper/.build)
	rm -rf bin cmd/selfide/dist-web dist-wails dist-windows native/ai-helper/.build

doctor: ## Check the environment
	@check() { if eval "$$2" >/dev/null 2>&1; then echo "✓ $$1"; else echo "✗ $$1"; fi; }; \
	check "node $$(node -v 2>/dev/null)" "command -v node"; \
	check "pnpm $$(pnpm -v 2>/dev/null)" "command -v pnpm"; \
	check "go $$(go env GOVERSION 2>/dev/null)" "command -v go"; \
	check "git" "command -v git"; \
	check "claude CLI" "command -v claude"; \
	check "claude auth status" "claude auth status"; \
	check "xcode-select $$(xcode-select -p 2>/dev/null)" "xcode-select -p"; \
	check "macOS $$(sw_vers -productVersion 2>/dev/null)" "sw_vers -productVersion"; \
	v=$$(sw_vers -productVersion 2>/dev/null | cut -d. -f1); \
	if [ "$${v:-0}" -ge 26 ]; then echo "✓ Apple Intelligence: macOS 26+"; else echo "✗ Apple Intelligence: requires macOS 26+ (optional)"; fi; \
	if command -v makensis >/dev/null 2>&1; then echo "✓ makensis (Windows installer)"; else echo "✗ makensis: brew install makensis (optional; without it make windows makes a zip)"; fi; \
	true

# Old names, kept as aliases.
wails-build: build
wails-run: dev
wails-dmg: dmg
wails-test: test
