# The Go version in .tool-versions; build, test and lint refuse any other.
GO_VERSION := $(shell awk '$$1 == "golang" { print $$2 }' .tool-versions)

# Never download a tool chain.
export GOTOOLCHAIN := local

STATICCHECK_VERSION := v0.8.2

.PHONY: go-version build test lint guard-imports golden-update check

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

# gwr must not reach the network or start programs, such as git (spec 001).
# The guard covers every package; narrow it to the packages behind validate
# once a later command, such as push, needs the network.
guard-imports: go-version
	@deps="$$(go list -deps ./...)" || exit 1; \
	bad="$$(printf '%s\n' "$$deps" | grep -x -E 'net/http|crypto/tls|os/exec' || true)"; \
	if [ -n "$$bad" ]; then echo "gwr depends on:"; echo "$$bad"; exit 1; fi

# Rewrites the expected files of the golden tests in testdata/validate.
golden-update: go-version
	GWR_UPDATE_GOLDEN=1 go test -count=1 -run TestGolden ./cmd/gwr

check: lint test guard-imports
