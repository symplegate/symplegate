# Symplegate

A GitOps-driven API gateway built on Envoy. Teams describe APIs, clients, contracts and policies as YAML in Git. A pipeline validates and renders them into Envoy configuration, and an agent next to Envoy delivers it.

The page [Releases](https://github.com/symplegate/symplegate/releases) lists the versions of `spg`, each with notes. [Project status](https://symplegate.org/docs/overview/status/) says what works today and what is planned.

- [symplegate.org](https://symplegate.org/) is the documentation for users: install `spg`, run a gateway, look up policies and commands.
- [docs/](docs/) explains the concept, decisions and runtime model.
- [specs/](specs/) contains the specifications that implementation follows.
- [CONTRIBUTING.md](CONTRIBUTING.md) says how a change gets in, and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) how we treat each other.
- [SECURITY.md](SECURITY.md) says how to report a vulnerability. Do not open an issue for one.

## Development

The Go version is pinned in `.tool-versions`. With [asdf](https://asdf-vm.com):

```sh
asdf plugin add golang   # once
asdf install             # installs the Go version in .tool-versions
make check               # gofmt, go vet, staticcheck, go test, checks of imports and licenses
make envoy-validate      # Envoy checks the golden files of the renderer; needs Docker, or the binary in $ENVOY
make e2e                 # requests through a running Envoy; needs Docker on Linux, or the binary in $ENVOY
make e2e-validators      # both validators and the example policies behind Envoy; needs Docker
make fuzz                # every fuzz target for 5 s; FUZZTIME=30s for longer
make build               # writes bin/spg
```

The Makefile refuses to run with any other Go version and sets `GOTOOLCHAIN=local`, so no tool chain is downloaded.

## License

Symplegate is under the [Apache License 2.0](LICENSE). Copied code keeps its own license: see [third_party/](third_party/), [site/licenses/](site/licenses/) and [.claude/skills/](.claude/skills/).

Envoy is a trademark of The Linux Foundation.
