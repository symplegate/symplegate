# The Go version in .tool-versions; build, test and lint refuse any other.
GO_VERSION := $(shell awk '$$1 == "golang" { print $$2 }' .tool-versions)

# Never download a tool chain.
export GOTOOLCHAIN := local

STATICCHECK_VERSION := v0.8.2

.PHONY: go-version build test lint check

go-version:
	@test "$$(go env GOVERSION)" = "go$(GO_VERSION)" || { echo "need go$(GO_VERSION) from .tool-versions, have $$(go env GOVERSION)"; exit 1; }

build: go-version
	go build -o bin/gwr ./cmd/gwr

test: go-version
	go test ./...

lint: go-version
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

check: lint test
