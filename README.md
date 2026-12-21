# Gatewright

A GitOps-driven API gateway built on Envoy. Domain teams describe APIs, clients, contracts and policies as YAML in Git. A pipeline validates and renders them into Envoy configuration, and an agent next to Envoy delivers it.

- [docs/](docs/) explains the concept, decisions and runtime model.
- [specs/](specs/) contains the specifications that implementation follows.
