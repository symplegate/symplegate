# Gatewright

A GitOps-driven API gateway built on Envoy. Teams describe APIs, clients, contracts and policies as YAML in Git. A pipeline validates and renders them into Envoy configuration, and an agent next to Envoy delivers it.

- [docs/](docs/) explains the concept, decisions and runtime model.
- [specs/](specs/) contains the specifications that implementation follows.

## Development

The Go version is pinned in `.tool-versions`. With [asdf](https://asdf-vm.com):

```sh
asdf plugin add golang   # once
asdf install             # installs the Go version in .tool-versions
make check               # gofmt, go vet, staticcheck, go test
make envoy-validate      # Envoy checks the golden files of the renderer; needs Docker, or the binary in $ENVOY
make e2e                 # requests through a running Envoy; needs Docker on Linux, or the binary in $ENVOY
make build               # writes bin/gwr
```

The Makefile refuses to run with any other Go version and sets `GOTOOLCHAIN=local`, so no tool chain is downloaded.
