# Envoy filesystem xDS multi-HCM design

This package documents one Envoy process with one public HTTP listener and separate domain-specific HCMs behind internal loopback listeners.

**This is effectively a hairpin/proxy-to-self architecture.** Requests enter the public listener, traverse a loopback gateway cluster to another listener in the same Envoy process, and then continue to the backend.

See [TECHNICAL_SPECIFICATION.md](TECHNICAL_SPECIFICATION.md) for the architecture, filesystem LDS/CDS/RDS contract, generator behavior, update semantics, Kubernetes deployment model, and acceptance criteria.
