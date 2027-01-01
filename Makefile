# The Go version in .tool-versions; build, test and lint refuse any other.
GO_VERSION := $(shell awk '$$1 == "golang" { print $$2 }' .tool-versions)

# The Hugo version in .tool-versions; the site targets refuse any other.
HUGO_VERSION := $(shell awk '$$1 == "hugo" { print $$2 }' .tool-versions)
HUGO ?= hugo
# HUGO as an absolute path, also if it is given relative: the site targets
# run it in site/ and in test/site.
HUGO_BIN = $(abspath $(shell command -v $(HUGO)))

# Never download a tool chain.
export GOTOOLCHAIN := local

STATICCHECK_VERSION := v0.8.2

.PHONY: go-version build test lint sdk consumer wasm guard-imports licenses envoy-validate e2e e2e-validators fuzz cosign pod cluster compose demo release-test golden-update xsd-suite check hugo-version site site-serve site-data site-check

go-version:
	@test "$$(go env GOVERSION)" = "go$(GO_VERSION)" || { echo "need go$(GO_VERSION) from .tool-versions, have $$(go env GOVERSION)"; exit 1; }

# With the flags of a release (spec 015, Builds).
build: go-version
	sh scripts/build.sh bin/spg ./cmd/spg
	sh scripts/build.sh bin/spg-agent ./cmd/spg-agent

# The tests of internal/oas took 191 s under make check on an Apple M4
# (2026-12-30). A runner with two CPUs could reach the default limit of 10
# minutes per package.
test: go-version
	go test -timeout 20m ./...

lint: go-version
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

# The SDK and the Wasm policies are modules of their own, which the targets above
# do not reach (spec 019, The SDK).
sdk: go-version
	cd sdk && go vet ./...
	cd sdk && go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	cd sdk && go test ./...

# Uses the SDK as an author does: the five examples build outside the clone and pass
# their tests, three of them against a version of it (spec 019, The consumer check).
consumer: go-version
	@sh scripts/consumer.sh

# The tests of the Wasm policies run natively, on the emulator of the proxy-wasm
# SDK; every policy is then built once as Envoy loads it (spec 003, plan).
wasm: go-version
	cd wasm && go vet ./...
	cd wasm && go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	cd wasm && go test ./...
	@set -e; for p in $$(cd wasm && GOOS=wasip1 GOARCH=wasm go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...); do \
		echo "build $$p for wasip1"; sh scripts/build.sh /dev/null "./wasm/$${p#*/wasm/}"; done

# spg starts no program, such as git, and only spg push opens a socket: for
# linux, darwin and windows on amd64 and arm64, and as go install builds it
# here (spec 001, criteria 9 and 19; spec 005, plan, Network). The agent starts
# no program either (spec 004, plan).
guard-imports: go-version
	@sh scripts/guard-imports.sh

# Every module that a released binary links has a license of the allowed list, and
# a person has read its text (spec 013, Third-party code).
licenses: go-version
	@sh scripts/check-licenses.sh

# Lets Envoy check what the renderer writes. It is no part of check, because
# it needs the binary in $ENVOY, or Docker and the pinned image.
envoy-validate:
	@sh scripts/envoy-validate.sh

# Sends requests through an Envoy that runs what the renderer writes. Like
# envoy-validate it needs Envoy, and it takes about a minute.
e2e: go-version
	@sh scripts/e2e.sh

# Spec 010, plan, Testing: both validators behind Envoy in a container of the
# pinned image, and the trial of the example policies (spec 019). RUN picks the tests; the recipe passes it unexpanded, so a $
# in it stays. It needs Docker.
e2e-validators: go-version
	@RUN='$(value RUN)' sh scripts/e2e-validators.sh

# Runs every fuzz target for FUZZTIME (5s), or with FUZZ_BASE only those that
# the changes since that commit reach. FUZZ_PKGS narrows the packages.
fuzz: go-version
	@sh scripts/fuzz.sh

# Signs bundles with cosign and lets spg and the agent verify them. It needs the binary in
# $COSIGN, or downloads the pinned release.
cosign: go-version
	@sh scripts/cosign.sh

# Runs the agent as in a pod, with Envoy, a registry and Vault, and applies the
# largest bundles with the memory that it has there (spec 004). It needs Docker.
pod: go-version
	@sh scripts/pod.sh

# Checks the reference chart and runs what spg workload render writes in a kind
# cluster, with the agent, a registry, Vault, the OpenAPI validator and stand-ins
# for the other local services (specs 011 and 016). It needs Docker.
cluster: go-version
	@sh scripts/cluster.sh

# Runs the scripts of a release on clones of the working tree, against a
# registry on this machine (spec 015). It needs Docker.
release-test: go-version
	@sh scripts/release-test.sh

# Runs what spg workload render --format compose writes with Docker Compose,
# with the agent, stand-ins for the local services and a backend on the machine
# (spec 016). It needs Docker with Compose, and the ports 5002, 8081,
# 18080 and 18081.
compose: go-version
	@sh scripts/compose.sh

# The demo of spec 019: the example policies as their author publishes them, in a
# gateway with the published spg, agent and SDK. It needs Docker with Compose, the
# ports 5003, 8081 and 18080, and gh with a login at GitHub.
demo: go-version
	@sh scripts/demo.sh

# Rewrites the expected files of the golden tests below testdata.
golden-update: go-version
	SPG_UPDATE_GOLDEN=1 go test -count=1 -run 'Test(Catalog|Explain|GatewayList|Render|Workload)?Golden$$|^TestExamplePolicies$$' ./cmd/spg
	@# They pack what the tests above have written.
	SPG_UPDATE_GOLDEN=1 go test -count=1 -run 'Test(BundleGolden|BundleFindings|PushFindings)$$' ./cmd/spg

# Downloads the W3C suite for XSD 1.0 and runs the XSD library of the WSDL
# validator on it (spec 010, acceptance criterion 17). A run that passes
# records the library in internal/wsdl/testdata/w3c/library; go test fails
# while the build uses another one.
xsd-suite: go-version
	SPG_XSD_SUITE=1 go test -count=1 -run '^TestW3CSuite$$' ./internal/wsdl

check: lint test sdk consumer wasm guard-imports licenses

hugo-version:
	@v="$$($(HUGO_BIN) version 2>/dev/null)"; case "$$v" in "hugo v$(HUGO_VERSION)-"*) ;; *) echo "need hugo $(HUGO_VERSION) from .tool-versions, have: $${v:-none}"; exit 1;; esac

# The documentation site (spec 012), written to site/public. The theme lies
# in site/_vendor, so the build fetches nothing, and a warning fails it.
site: hugo-version
	cd site && HUGO_MODULE_PROXY=off GOPROXY=off $(HUGO_BIN) --gc --minify --panicOnWarning

# Shows the site with its drafts at http://localhost:1313/.
site-serve: hugo-version
	cd site && HUGO_MODULE_PROXY=off GOPROXY=off $(HUGO_BIN) server --buildDrafts --panicOnWarning

# Writes the generated data below site/data again. go test fails while a
# file differs from what this writes.
site-data: go-version
	SPG_UPDATE_GOLDEN=1 go test -count=1 -run '^TestSiteData' ./cmd/spg ./internal/sitedata

# Builds the site with Hugo and checks the result: drafts, links, hosts and
# the schemas. Without HUGO these tests are skipped.
site-check: go-version hugo-version
	HUGO="$(HUGO_BIN)" go test -count=1 ./test/site
