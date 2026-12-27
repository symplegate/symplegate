# The Go version in .tool-versions; build, test and lint refuse any other.
GO_VERSION := $(shell awk '$$1 == "golang" { print $$2 }' .tool-versions)

# Never download a tool chain.
export GOTOOLCHAIN := local

STATICCHECK_VERSION := v0.8.2

.PHONY: go-version build test lint wasm guard-imports envoy-validate e2e cosign golden-update check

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

# The Wasm policies are a module of their own, which the targets above do not
# reach. Its tests run natively, on the emulator of the SDK; every policy is
# then built once as Envoy loads it (spec 003, plan).
wasm: go-version
	cd wasm && go vet ./...
	cd wasm && go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	cd wasm && go test ./...
	@cd wasm && set -e; for p in $$(GOOS=wasip1 GOARCH=wasm go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...); do \
		echo "build $$p for wasip1"; GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o /dev/null $$p; done

# gwr starts no program, such as git, and only gwr push opens a socket: for
# linux, darwin and windows on amd64 and arm64, and as make build builds it
# here (spec 001, criteria 9 and 19; spec 005, plan, Network).
guard-imports: go-version
	@sh scripts/guard-imports.sh

# Lets Envoy check what the renderer writes. It is no part of check, because
# it needs the binary in $ENVOY, or Docker and the pinned image.
envoy-validate:
	@sh scripts/envoy-validate.sh

# Sends requests through an Envoy that runs what the renderer writes. Like
# envoy-validate it needs Envoy, and it takes about a minute.
e2e: go-version
	@sh scripts/e2e.sh

# Signs bundles with cosign and lets gwr verify them. It needs the binary in
# $COSIGN, or downloads the pinned release.
cosign: go-version
	@sh scripts/cosign.sh

# Rewrites the expected files of the golden tests below testdata.
golden-update: go-version
	GWR_UPDATE_GOLDEN=1 go test -count=1 -run 'Test(Explain|GatewayList|Render)?Golden$$' ./cmd/gwr
	@# They pack what the tests above have written.
	GWR_UPDATE_GOLDEN=1 go test -count=1 -run 'Test(BundleGolden|BundleFindings|PushFindings)$$' ./cmd/gwr

check: lint test wasm guard-imports
