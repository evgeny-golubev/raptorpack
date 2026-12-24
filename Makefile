LDFLAGS := -X github.com/evgeny-golubev/raptorpack/internal/version.Commit=$(shell git rev-parse --short HEAD)

.PHONY: build check check-e2e check-flaky check-isolated check-live check-lua-lint check-release check-server check-setup pictures snapshot

build:
	go build -ldflags '$(LDFLAGS)' -o bin/raptorpack ./cmd/raptorpack

check: check-lua-lint
	go vet ./...
	go vet -tags live ./internal/rex
	golangci-lint run
	go test -race ./...
	sh plugins/raptorpack/test.sh
	@if command -v node >/dev/null; then node --test assets/hooks/hooks.test.mjs; \
	else echo "Skipped the tests in assets/hooks: node isn't installed"; fi

# HOME is root's, which a user can't read; the test scripts set their own.
# -count=1, since a cached result proves nothing here.
check-isolated:
	GOENV="$$(go env GOENV)" GOCACHE="$$(go env GOCACHE)" \
	GOMODCACHE="$$(go env GOMODCACHE)" GOPATH="$$(go env GOPATH)" \
	GOLANGCI_LINT_CACHE="$$(golangci-lint cache status | sed -n 's/^Dir: //p')" \
	GOFLAGS=-count=1 REX_SERVER=unix:///nonexistent/rex.sock HOME=/var/root \
	$(MAKE) check check-server check-e2e check-setup

# Works in the real Rex, in a session it creates and destroys. Run by hand only.
check-live:
	go test -tags live -count=1 -timeout 3m -v -run '^TestLive$$' ./internal/rex

# rokit's stylua shim fails outside a rokit project: pass STYLUA=<path> then.
STYLUA ?= stylua
LUACHECK ?= luacheck

check-lua-lint:
	@if $(STYLUA) --version >/dev/null 2>&1; then $(STYLUA) --check lua; \
	else echo "Skipped stylua: $(STYLUA) isn't installed or doesn't run"; fi
	@if $(LUACHECK) --version >/dev/null 2>&1; then cd lua && $(LUACHECK) .; \
	else echo "Skipped luacheck: $(LUACHECK) isn't installed"; fi

# Lua tests and smoke checks on a throwaway Rex Server, never the user's.
check-server: build
	sh tools/test-server.sh

# A real daemon and stub agents on a throwaway Rex Server; fails on any real agent.
check-e2e: build
	sh tools/test-e2e.sh

# The real setup, doctor and uninstall in a throwaway HOME, on a throwaway Rex
# Server. Builds its own binary from the worktree.
check-setup:
	sh tools/test-setup.sh

# Each server-side suite twice: any failure fails.
check-flaky: build
	sh tools/test-server.sh
	sh tools/test-e2e.sh
	sh tools/test-setup.sh
	sh tools/test-server.sh
	sh tools/test-e2e.sh
	sh tools/test-setup.sh

# Archives and cask of the last commit, built in a clone under /tmp; publishes nothing.
check-release:
	sh tools/test-release.sh

# The README's pictures, drawn into OUT from made-up data on a throwaway Rex Server.
pictures:
	sh tools/pictures.sh "$(OUT)"

# Builds the release into dist/ and publishes nothing.
snapshot:
	goreleaser release --snapshot --clean
