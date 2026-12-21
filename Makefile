LDFLAGS := -X github.com/evgeny-golubev/raptorpack/internal/version.Commit=$(shell git rev-parse --short HEAD)

.PHONY: build check check-isolated check-live check-lua snapshot

build:
	go build -ldflags '$(LDFLAGS)' -o bin/raptorpack ./cmd/raptorpack

check:
	go vet ./...
	go vet -tags live ./internal/rex
	go vet -tags pictures ./internal/pane ./internal/plugins/...
	golangci-lint run
	go test ./...
	sh plugins/raptorpack/test.sh
	@if command -v node >/dev/null; then node --test assets/hooks/hooks.test.mjs; \
	else echo "Skipped the tests in assets/hooks: node isn't installed"; fi

# HOME is root's, which a user can't read. -count=1, since a cached result
# proves nothing here.
check-isolated:
	GOENV="$$(go env GOENV)" GOCACHE="$$(go env GOCACHE)" \
	GOMODCACHE="$$(go env GOMODCACHE)" GOPATH="$$(go env GOPATH)" \
	GOLANGCI_LINT_CACHE="$$(golangci-lint cache status | sed -n 's/^Dir: //p')" \
	GOFLAGS=-count=1 REX_SERVER=unix:///nonexistent/rex.sock HOME=/var/root \
	$(MAKE) check

# Works in the real Rex, in a session it creates and destroys. Run by hand only.
check-live:
	go test -tags live -count=1 -timeout 3m -v -run '^TestLive$$' ./internal/rex

# Runs in the real Rex, with every call faked. Run by hand only.
check-lua:
	rex do "$(CURDIR)/assets/rex/test.lua"

# Builds the release into dist/ and publishes nothing.
snapshot:
	goreleaser release --snapshot --clean
