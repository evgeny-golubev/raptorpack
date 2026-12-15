VERSION := 2.0.0-dev+$(shell git rev-parse --short HEAD)
LDFLAGS := -X github.com/evgeny-golubev/raptorpack/internal/cli.version=$(VERSION)

.PHONY: build check check-isolated

build:
	go build -ldflags '$(LDFLAGS)' -o bin/raptorpack ./cmd/raptorpack

check:
	go vet ./...
	golangci-lint run
	go test ./...

# HOME is root's, which a user can't read. -count=1, since a cached result
# proves nothing here.
check-isolated:
	GOENV="$$(go env GOENV)" GOCACHE="$$(go env GOCACHE)" \
	GOMODCACHE="$$(go env GOMODCACHE)" GOPATH="$$(go env GOPATH)" \
	GOLANGCI_LINT_CACHE="$$(golangci-lint cache status | sed -n 's/^Dir: //p')" \
	GOFLAGS=-count=1 REX_SERVER=unix:///nonexistent/rex.sock HOME=/var/root \
	$(MAKE) check
