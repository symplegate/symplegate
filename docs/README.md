# Documentation

| Document | Content |
| --- | --- |
| [concept.md](concept.md) | feature wishlist, policy format, resource model, policy enforcement, API governance, delivery, components and repository structure, open decisions |
| [runtime/TECHNICAL_SPECIFICATION.md](runtime/TECHNICAL_SPECIFICATION.md) | runtime model: one Envoy, public listener, one HCM per domain via loopback (hairpin), file-based xDS |
| [runtime/envoy-two-stage-multi-hcm-example.yaml](runtime/envoy-two-stage-multi-hcm-example.yaml) | working example of the two-stage setup |
| [runtime/envoy-slots-example/](runtime/envoy-slots-example/README.md) | the same example in the design of spec 003: internal listeners, slots, one file per route configuration |

`concept.md` is the authoritative version of the concept. Changes are made here in the repository via pull request.

## Deviations in the older runtime document

`runtime/TECHNICAL_SPECIFICATION.md` predates the concept. Where the two disagree, `concept.md` applies:

- **Rendering:** the pipeline renders; the agent in the pod only inserts credentials and writes files. In the runtime document, a generator sidecar renders from `domains/*.yaml` itself.
- **RDS:** one file per RouteConfiguration instead of a shared `rds.yaml`. Envoy rejects RDS, ECDS and SDS files with more than one resource.
- **Admin interface:** only via a Unix socket, not on port 9901.
- **Groups:** the runtime document speaks of domains and one HCM per domain. The concept uses nested groups and one HCM per group that has APIs.
