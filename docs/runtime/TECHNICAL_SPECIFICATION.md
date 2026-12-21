# Technical Specification: Filesystem xDS with Domain-Specific HCMs

## 1. Scope

This design provides one public HTTP port and one Envoy process while assigning an independent HTTP Connection Manager (HCM) and HTTP filter stack to each domain.

> **This is effectively a hairpin/proxy-to-self architecture.** A request enters through Envoy's public listener, is proxied through a loopback cluster to another listener in the same Envoy process, and is then forwarded to the application backend. Each request traverses two HCMs.

```text
Client
  -> 0.0.0.0:8080, ingress HCM
  -> domain-specific loopback cluster
  -> 127.0.0.1:1000N, domain HCM
  -> application backend
```

Mappings in the example:

- `a.example.com` -> `tenant-a-gateway` -> `127.0.0.1:10001`
- `b.example.com` -> `tenant-b-gateway` -> `127.0.0.1:10002`
- `c.example.com` -> `tenant-c-gateway` -> `127.0.0.1:10003`

## 2. File layout

```text
envoy-filesystem-xds/
├── bootstrap.yaml
├── generate_xds.py
├── README.md
├── TECHNICAL_SPECIFICATION.md
├── domains/
│   ├── a.yaml
│   ├── b.yaml
│   └── c.yaml
└── generated/
    ├── lds.yaml
    ├── cds.yaml
    └── rds.yaml
```

Envoy does not merge `domains/*.yaml` itself. The generator converts the small per-domain source files into complete state-of-the-world LDS, CDS, and RDS filesystem snapshots.

## 3. Bootstrap contract

The stable bootstrap contains the node identity, filesystem subscriptions, and admin listener:

```yaml
node:
  id: multi-hcm-gateway-01
  cluster: multi-hcm-gateway

dynamic_resources:
  lds_config:
    resource_api_version: V3
    path: /etc/envoy/generated/lds.yaml
  cds_config:
    resource_api_version: V3
    path: /etc/envoy/generated/cds.yaml

admin:
  access_log_path: /tmp/envoy-admin.log
  address:
    socket_address:
      address: 0.0.0.0
      port_value: 9901
```

RDS subscriptions are declared inside the generated HCMs. Each HCM references a route name while all HCMs watch `/etc/envoy/generated/rds.yaml`.

## 4. Minimal domain source files

Example `domains/a.yaml`:

```yaml
id: tenant-a
host: a.example.com
listener_port: 10001
rate_limit: 10
backend_host: httpbin.org
backend_port: 80
```

Required validation:

- `id`, `host`, and `listener_port` are globally unique.
- `listener_port` is within `1024..65535` and does not collide with `8080` or `9901`.
- `rate_limit` is a positive integer.
- `backend_host` is non-empty and `backend_port` is valid.
- The generator rejects all input and publishes nothing if any domain is invalid.

## 5. LDS output

`generated/lds.yaml` is one xDS response with a top-level `resources` list containing:

1. `ingress`, bound to `0.0.0.0:8080`.
2. `tenant-a-listener`, bound to `127.0.0.1:10001`.
3. `tenant-b-listener`, bound to `127.0.0.1:10002`.
4. `tenant-c-listener`, bound to `127.0.0.1:10003`.

Resource type:

```text
type.googleapis.com/envoy.config.listener.v3.Listener
```

The ingress HCM contains only the router filter and subscribes to `ingress-routes`. Each internal listener contains its own HCM and filter chain and subscribes to `{id}-routes`.

## 6. CDS output

For each domain, `generated/cds.yaml` contains:

- `{id}-gateway`: a `STATIC` cluster targeting `127.0.0.1:{listener_port}`.
- `{id}-backend`: the application backend cluster.

Resource type:

```text
type.googleapis.com/envoy.config.cluster.v3.Cluster
```

Example:

```text
tenant-a-gateway -> 127.0.0.1:10001
tenant-a-backend -> httpbin.org:80
```

## 7. RDS output

`generated/rds.yaml` contains:

- `ingress-routes`, mapping each incoming HTTP Host to its `{id}-gateway` cluster.
- One `{id}-routes` resource per domain, routing from the internal HCM to `{id}-backend`.

Resource type:

```text
type.googleapis.com/envoy.config.route.v3.RouteConfiguration
```

Unknown hosts are not matched and normally receive Envoy's no-route HTTP `404` response.

## 8. Naming rules

| Object | Name |
|---|---|
| Internal listener | `{id}-listener` |
| Loopback cluster | `{id}-gateway` |
| Backend cluster | `{id}-backend` |
| Tenant RouteConfiguration | `{id}-routes` |
| Ingress RouteConfiguration | `ingress-routes` |

## 9. Generator requirements

The generator shall:

1. Read all `domains/*.yaml` files in lexical order.
2. Parse and validate every domain before writing output.
3. Build complete LDS, CDS, and RDS snapshots in memory.
4. Write each snapshot to a temporary file in the same directory.
5. Flush and `fsync` the temporary file.
6. Publish using atomic rename or `os.replace`.
7. Leave the last generated files unchanged on failure.

Publication order for additions:

1. `cds.yaml`
2. `rds.yaml`
3. `lds.yaml`

This reduces missing-reference windows but is not a transaction across xDS types.

## 10. Update semantics

Envoy's filesystem subscription reacts when the watched file is replaced by a file move. Touching a path or editing a watched file in place is not the supported publication mechanism.

- **RDS:** changes routes without replacing listeners.
- **CDS:** changes clusters. Do not remove a cluster while an accepted route still references it.
- **LDS:** changes listeners and HCM/filter stacks. Changed listener configurations can cause connection drainage.

Filesystem xDS has no management-server ACK/NACK exchange. Inspect Envoy logs, `/config_dump`, and xDS update-rejection counters. Envoy retains the last accepted configuration when an update is rejected.

For removals, use two phases:

1. Remove ingress routing and listener references and verify acceptance/drainage.
2. Remove now-unused route configurations and clusters.

## 11. Hairpin/proxy-to-self implications

This is effectively a **hairpin/proxy-to-self architecture**:

- Every request is parsed and processed by two HCMs.
- Envoy creates an internal upstream connection to its own loopback listener.
- Access logs, traces, request IDs, and metrics can be generated twice unless deliberately configured.
- Coordinate timeouts and retries between ingress and tenant routes.
- Preserve client information through an explicit trusted `X-Forwarded-For` policy.
- The original `Host` header is preserved unless the ingress route rewrites it.
- CPU, memory, connection count, and latency are higher than with one HCM.
- Test HTTP/2, gRPC, WebSocket, SSE, large bodies, and long-lived connections during LDS updates.

The benefit is complete HCM and filter-stack isolation per domain while retaining one public port and one Envoy process.

## 12. Kubernetes deployment

Recommended pod layout:

```text
Pod
├── Envoy container
│   ├── reads bootstrap.yaml
│   ├── reads generated/*.yaml
│   └── exposes 8080 and 9901
└── Generator sidecar
    ├── reads domains/*.yaml
    └── writes generated/*.yaml to shared emptyDir
```

Requirements:

- Mount domain fragments read-only into the generator.
- Use a shared writable `emptyDir` for generated snapshots.
- Generate the initial files before Envoy becomes ready.
- Internal listeners bind only to `127.0.0.1`.
- Do not expose ports `10001..10003` through the Kubernetes Service.
- Treat projected ConfigMap files as source input only. Publish generated files into `emptyDir` using atomic replacement.

## 13. Validation and acceptance

Validation gates:

- Pin the Envoy image version.
- Run the generator in CI and parse all generated YAML.
- Start that Envoy version with the bootstrap and generated files in a disposable container.
- Verify `/config_dump` contains all expected listeners, routes, and clusters.
- Alert on rejected LDS, CDS, and RDS updates.
- Smoke-test every host.

```bash
curl -i -H 'Host: a.example.com' http://127.0.0.1:8080/get
curl -i -H 'Host: b.example.com' http://127.0.0.1:8080/get
curl -i -H 'Host: c.example.com' http://127.0.0.1:8080/get
```

Acceptance criteria:

- One Envoy process and one public port.
- One independent internal HCM per domain.
- Complete generated `lds.yaml`, `cds.yaml`, and `rds.yaml` snapshots.
- Atomic file publication without Envoy restart.
- Invalid input cannot overwrite the last valid snapshots.
- Internal listener ports are inaccessible outside the pod/process network namespace.
