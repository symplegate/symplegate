# 003 Renderer

Status: implemented

`spg render` turns the resolved model of one gateway in one environment into Envoy configuration: the directory that `spg bundle` packs and the agent writes to disk. This spec defines which listeners, routes, filters and clusters are generated from which resources, how policies become Envoy filters, how the result is validated with Envoy before it is pushed, and which errors stop it.

Background: [docs/concept.md](../../docs/concept.md), sections "Delivery" and "Custom Policy Contract". Input is the resolved model of [spec 002](../002-policy-resolution/spec.md) together with the resources it refers to (the merged API entries, the policy definitions, the `Environment` and the `Gateway`), output is the rendered directory of [spec 005](../005-bundle-format/spec.md).

Statements about Envoy are marked: **tested** means tried with throwaway configurations on the official 1.40.2 binary while this spec was written, **documented** refers to Envoy's documentation or API definitions, **assessed** is neither. The end-to-end tests in `test/e2e/render` repeat what the acceptance criteria state, on every pull request that changes more than documents. Everything else marked as tested was tried once; whoever changes the pinned version of Envoy tries it again (decided, Andreas, 2026-12-27).

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| C-02 | `render` | command, output, findings | MVP |
| R-01 | Separate filter chain per group | one HTTP connection manager (HCM) per group with APIs | MVP |
| R-05, R-06 | Last valid configuration stays active, changes without restart | policies change through route files only, no listener update | MVP |
| R-08 | Client IP behind load balancers | trusted proxies on both levels | MVP |
| A-01, A-05, T-01, T-05, V-05, V-07, V-08, X-01, X-02 | Built-in policies | one adapter per Envoy filter or route feature | MVP |
| O-09 | Error responses as SOAP faults | policy `spg-soap-fault`, see Error format | MVP (proposal) |
| E-14 | Uniform, complete logs of all custom policies | see Logging of custom policies | MVP (decided) |
| A-02, A-03, S-05 | Client ID and secret, contracts | contracts and hashes passed to the `spg-client-contract` module, limits per contract | MVP |
| E-01 | Custom policies as Wasm | generic Wasm adapter | MVP |
| E-02, E-11, E-12 | Custom policies as external or local services | generic `ext_proc` and `ext_authz` adapters | MVP for `ext_proc` services, in the pod, which the OAS and WSDL validators need (decided, open decision 3), and outside it (decided, Andreas, 2026-12-31; spec 019); V1 for `ext_authz` |
| O-01, O-04, O-08 | Access log, correlation ID, uniform errors | HCM settings | MVP |
| P-08, P-12 | Lifecycle headers, `410` after the sunset (spec 008) | public virtual host | V1 |
| S-01, S-06 | References instead of values | placeholders | MVP |
| S-07 | Client certificates towards backends | cluster with SDS secret | V1 |

## Scope

In scope: selecting the APIs of a gateway, all xDS resources, the adapters for built-in filters and for custom policies, resource names, placeholders, all time slices, the manifest fields `render` fills, and a variant of the configuration that `envoy --mode validate` can check.

Out of scope:

- Which policies apply, in which order and with which configuration (spec 002).
- Layout of the bundle, digests, schedule format, OCI (spec 005). Writing files on the gateway (spec 004).
- The Envoy bootstrap and the pod (`spg workload render`, [spec 011](../011-workload/spec.md)). This spec only lists what it needs from the bootstrap.
- The content of single policies: options, defaults and error codes belong to the policy catalog.
- Rulesets of spec 008: `render` never evaluates them.
- Upgrades to HTTP/2 or gRPC towards backends, WebSocket (X-07), weighted routing (T-08), circuit breakers (T-06), limits across instances (T-02, T-03). The structure below leaves room for them.

## Overview

```text
load balancer (TLS)
   │ HTTP, X-Forwarded-For
   ▼
listener spg---ingress  0.0.0.0:8080             one HCM, router only
   │ virtual host per API host: lifecycle headers, 410 after sunset, 404 for unknown hosts
   │
   ├─► cluster hcm---billing ───────► internal listener billing         HCM with slots
   │                                    virtual host billing---invoices ─────► cluster upstream---billing---invoices
   └─► cluster hcm---sales--orders ─► internal listener sales--orders   HCM with slots
                                        virtual host sales--orders---orders ─► cluster upstream---sales--orders---orders
```

| File | Content | Changes when |
| --- | --- | --- |
| `envoy/lds.yaml` | public listener, one internal listener per group | a group with APIs is added or removed, a slot count or a log format changes, `spg` changes |
| `envoy/cds.yaml` | hairpin clusters, upstreams, JWKS hosts, policy services | upstreams or services change |
| `envoy/rds/spg---ingress.yaml` | hosts, lifecycle headers | APIs, hosts, lifecycle, `spg-soap-fault` on a default route |
| `envoy/rds/<group>.yaml` | routes of the group **with all policies and contracts** | policies, contracts, routes, credentials, the cluster name and the `authority` of an external service |
| `envoy/sds/<name>.yaml` | client certificates towards backends and external services | certificates |

ECDS files are not generated; the reason is under Policy chains.

## Envoy version

The renderer targets **Envoy 1.40** and needs at least **1.40.0**. Three things need it (documented, release notes of 1.40.0): `LocalResponsePolicy` can set `response_code_details`, which tells a replaced backend error from others (see SOAP faults); `omit_empty_values` also works for `json_format`, before a field without a value was written as `null`; and a race is fixed in which the configuration of a `filter_chain` in a route was destroyed on a worker thread when the route file changed, which is what every policy change does. 1.39.4 has only the last of the three (decided, Andreas, 2026-12-27). The `filter_chain` filter exists since 1.39 (decided, Andreas, 2026-12-23, open decision 25), and since 1.39.1 Envoy ignores path parameters in every segment, also in `/..;x/` (documented, [release notes](https://www.envoyproxy.io/docs/envoy/latest/version_history/v1.39/v1.39.1); see Routes, Path parameters). Links to Envoy's source code in the other specs point to v1.36.2, the version they were written against. Envoy 1.36 has been out of support since October 2026; 1.40 is supported until October 2027 (documented, [RELEASES.md](https://github.com/envoyproxy/envoy/blob/main/RELEASES.md)). `Gateway.spec.envoy.image` with an older version, or with a tag that is no version, is `RENDER_ENVOY_VERSION`; the version is read from the image tag, as for the agent (spec 004). Spec 011 states the form of the tag.

## Selecting the APIs

```yaml
apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata: { name: main }
spec:
  envoy: { image: envoyproxy/envoy:v1.40.2, digest: sha256:... }
  agent: { image: registry.internal/gateway-agent:0.1.0, digest: sha256:... }
  listener: { port: 8080, trustedProxies: 1 }     # defaults (decided)
  apis:
    selector: { exposure: "In [external, partner]" }
    groups: [billing, sales/orders]
```

The excerpt shows the fields that decide about listeners and APIs. `render` also reads `bundles`, `policyContainers`, `logging`, `bundle.repository`, `bundle.allowedSources`, `envoy.maxSubscriptions` and `resources`. The full kind, its values per environment and bundle (`GatewayOverride`) and the findings about both are defined in [spec 011](../011-workload/spec.md).

- A gateway **selects** an API in an environment if the API exists and is resolved there (spec 002) and its effective labels match `apis.selector`. It **serves** a selected API if `apis.groups` is missing or an item of it names the API's group or a group above it. A selected API that it does not serve is an error (`GATEWAY_GROUP_NOT_LISTED`) (decided, Andreas, 2026-12-26).
- An API that no gateway selects is a warning of `spg validate` (`GATEWAY_API_UNSERVED`), so an API gets at most one of the two findings for the same gateway. It is judged over all environments together, like `BINDING_NO_MATCH` (spec 002): one warning per API that no gateway selects in any environment in which the API exists, without environments in the message (decided, Andreas, 2026-12-26). It is not reported
  - if no `Gateway` is among the inputs, because the configuration then describes no gateway;
  - if the API exists in no environment, or if one of its environments does not exist or is not checked, or the API is not resolved in one of them;
  - if in one of its environments a file or document that cannot be read could hold a `Group` or a `GroupOverride` of the API's group or of one above it, because the API might have other labels there (spec 002, Findings in explain) (decided, Andreas, 2026-12-26);
  - if an unknown gateway might select the API: a `Gateway` that the load stage leaves out, not a mere copy of one that is used, or that states no identity, one whose `apis.selector` is unknown or has a finding, or a file or document that cannot be read and could hold a `Gateway` (spec 002, Findings in explain).

  It is reported with `--context platform` as well, because the platform is always complete. A selector of a `Gateway` that matches no API or names a group that does not exist is no finding of its own: unlike a binding it leaves nothing unprotected, and an API that no gateway selects gets this warning.
- An API with `afterSunset: gone` counts in all of this, because the gateway still answers for it.
- A `Gateway` can split its APIs into several `bundles` by their groups ([spec 011](../011-workload/spec.md), Several bundles). `--bundle <name>` renders one of them (both decided, Andreas, 2026-12-23), as a complete bundle. Everything else in this spec applies to it as it does to the bundle of a whole gateway.
- Only groups with at least one served API get a listener. APIs with `gone: true` count for the public virtual host only.
- A gateway or bundle without a served API is rendered as well: `lds.yaml` with the public listener, `cds.yaml` with an empty list and `rds/spg---ingress.yaml` without virtual hosts. These three files always exist. Every request gets `404 unknown_host`. This is no finding (decided, Andreas, 2026-12-26).
- `trustedProxies` is the number of proxies in front of Envoy that append to `X-Forwarded-For`, usually one load balancer.

## Listeners and hairpin

**Public listener `spg---ingress`.** One HCM without policies. It selects the group by `Host` and passes the request on. It has no timeout and no retries of its own, so the settings of the group's HCM apply alone. There is no virtual host for all other hosts: if none fits, Envoy answers `404` itself (detail `route_not_found`), and the error table gives it the code `unknown_host` (decided, Andreas, 2026-12-26).

**One internal listener per group**, reached through an *internal address* instead of a loopback port (decided, Andreas, 2026-12-23, open decision 26):

```yaml
# envoy/cds.yaml, excerpt
- "@type": type.googleapis.com/envoy.config.cluster.v3.Cluster
  name: hcm---billing
  type: STATIC
  circuit_breakers:
    thresholds: [{ max_connections: 4294967295, max_pending_requests: 4294967295, max_requests: 4294967295 }]
  load_assignment:
    cluster_name: hcm---billing
    endpoints:
      - lb_endpoints:
          - endpoint: { address: { envoy_internal_address: { server_listener_name: billing } } }
```

| Transport | Tested | Assessment |
| --- | --- | --- |
| internal listener | works | **chosen**: no ports, not reachable from other containers of the pod, only through the public listener |
| loopback port `127.0.0.1:<port>` | works | needs a stable port per group; every container of the pod could call a group's HCM directly and fake the client IP |
| Unix socket | works | path limit of about 100 characters, needs a writable directory in the Envoy container |

- The bootstrap needs the extension `envoy.bootstrap.internal_listener` (tested). [Spec 011](../011-workload/spec.md) adds it.
- Envoy states that this extension "is intended to be robust against both untrusted downstream and upstream traffic" (documented, [internal_listener.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/bootstrap/internal_listener/v3/internal_listener.proto)).
- **Large bodies pass.** The buffer of an internal connection (`buffer_size_kb`, 1 MiB by default, documented on the same page) is flow control, not a size limit: uploads of 5, 50 and 200 MB, with `Content-Length` and chunked, and a download of 50 MB arrive unchanged (tested). With 300 MB uploads the internal listener reached about 1 GB per second, the limit of the test client, with 64 KiB, 1 MiB and 8 MiB, and loopback TCP reached the same (tested). The bootstrap therefore keeps the default.
- **Envoy touches only the listeners that changed.** `lds.yaml` holds all listeners. A stream of one group continues while the listener of another group is added, removed or changed, e.g. by 8 more slots, and a new `version_info` with unchanged content modifies nothing (tested; `listener_modified` counts only the changed listener). Long-lived streams therefore end only in the group whose own listener changed.
- Envoy limits every cluster to 1024 connections and 1024 parallel requests by default (documented; seen in `/clusters`). The hairpin clusters and those of all services raise these limits, so that only the limits of the upstream cluster count.

**Settings of the two HCMs:**

| Setting | Public | Group | Why |
| --- | --- | --- | --- |
| client address | `use_remote_address: true`, `xff_num_trusted_hops: <trustedProxies>` | `use_remote_address: false`, no `xff_num_trusted_hops`, `original_ip_detection_extensions` with `custom_header`: `header_name: x-envoy-external-address`, `allow_extension_to_set_address_as_trusted: true` | the public listener alone decides which address is the client's and hands it on in this header, replacing what the client sent; policies and the access log of the group see exactly this address (tested) |
| `normalize_path`, `merge_slashes` | `true` | `true` | `/x/../health` and `//health` are normalized before the route is chosen (tested) |
| `path_with_escaped_slashes_action` | `REJECT_REQUEST` | the same | `%2F` could otherwise bypass a route's policies; answer `400` (tested) |
| `strip_any_host_port` | `true` | `true` | `Host: invoices.example.com:443` finds its virtual host (tested); the port is removed from the header itself |
| HTTP/2 | accepted without TLS, 100 parallel streams, 64 KiB window per stream, 1 MiB per connection, `override_stream_error_on_invalid_http_message: true` | not used | edge best practices; a load balancer may speak HTTP/1.1 or HTTP/2 |
| request headers | Envoy's defaults, at most 100 headers and 60 KiB | at most 110 headers and 64 KiB | the public listener adds up to four headers; it alone decides whether a request is too large (tested) |
| response headers | up to 1000 headers and 8 MiB from a group, set in the clusters `hcm---<group>` | Envoy's defaults for a backend, at most 100 headers and 80 KiB | the group adds headers to the answer that it accepted; with one limit for both, the client would get a `502` for an answer that the access log shows as `200` (tested; decided, Andreas, 2026-12-27) |
| request ID | generated, replaces the value of an external client (tested) | kept | one ID per request (O-04) |
| `server_header_transformation` | `PASS_THROUGH` | `PASS_THROUGH` | the gateway does not name itself |
| router `suppress_envoy_headers` | `true` | `true` | clients cannot set timeouts or retries with `x-envoy-*` headers, because the public listener removes them (tested with `x-envoy-upstream-rq-timeout-ms`); a policy could, so `header_mutation` does not accept these names |
| timeouts | request headers 10 s, idle connection 1 h, no stream timeout, 5 min for a client that does not read its response | stream idle 5 min, otherwise per route | 1 h and 5 min follow Envoy's [edge best practices](https://www.envoyproxy.io/docs/envoy/latest/configuration/best_practices/edge) (documented); 10 s is our own value (decided, Andreas, 2026-12-23) |
| buffer per connection | 32 KiB | default | edge best practices |
| access log | none | see Access log | one entry per request |

A platform cannot change a value of this table. [Spec 020](../020-envoy-settings/spec.md) proposes fragments in the `Gateway` for it (V1), and names the settings that stay fixed then, such as the client address and the handling of paths.

**Client address** (decided, Andreas, 2026-12-27). If `X-Forwarded-For` has fewer entries than `trustedProxies`, or the entry that counts is no address, the client's address is the peer of the connection, i.e. the last proxy. A network list must therefore not contain the address of a proxy, and only the proxies may reach the gateway.

**Timeouts** (decided, Andreas, 2026-12-26). The public HCM has `request_headers_timeout: 10s`, an `idle_timeout` of `3600s` for connections, `stream_idle_timeout: 0s` and `stream_flush_timeout: 300s`; its routes have `timeout: 0s` and no `retry_policy`. The zeros are necessary, because Envoy's defaults are 5 minutes and 15 seconds, and without the third value a client that never reads its response would hold the stream forever (documented). The HCM of a group has `stream_idle_timeout: 300s`; its routes have `timeout: 15s`. `spg.route` can set `timeout`, `idle_timeout` and retries of a route (see Adapters); without it a route has no `idle_timeout`, and the 5 minutes of the group's HCM apply. `request_timeout` and `max_stream_duration` are never set.

**HTTP/2** (decided, Andreas, 2026-12-26). `codec_type` is not written: Envoy recognizes the protocol itself. The connection to a group's listener uses HTTP/1.1.

**Malformed HTTP/2 requests** (decided, Andreas, 2026-12-27). `override_stream_error_on_invalid_http_message: true` limits a malformed request to its own stream. Without it Envoy closes the whole connection and with it the requests of other clients behind the same load balancer (tested). A malformed HTTP/2 request therefore gets a stream reset (`RST_STREAM`) and no JSON body. Envoy still closes a connection on which very many streams end with a reset in a short time, e.g. about 2000 uploads that are answered before their body is complete at 1000 per second (tested).

**Request ID.** `generate_request_id` is not written: Envoy generates the ID by default, and the HCM of a group keeps the one it gets.

Headers with underscores stay allowed, contrary to the edge best practices, because clients of other gateways often send `client_id` and `client_secret` as headers (decided, Andreas, 2026-12-23).

## Routes

Each served API becomes one virtual host in `rds/<group>.yaml`, with its `host` as the only domain. The routes follow the order of the resolved model, most specific first, and Envoy takes the first match:

| Resource | Envoy |
| --- | --- |
| `path: /invoices` | `path_separated_prefix: /invoices`, matches `/invoices` and `/invoices/7`, not `/invoicesx` |
| `path: /` and the default route | `prefix: /` |
| `methods: [POST, PUT]` | header match on `:method` with the regular expression `POST\|PUT` |
| upstream `https://invoices.internal/api/v1` | `regex_rewrite` that replaces the pattern `^/` by `/api/v1/` |
| `hostHeader: rewrite`, the default | `host_rewrite_literal` with the upstream's host and its port if it is not the default of the scheme, original host in `x-forwarded-host` (decided, Andreas, 2026-12-23) |
| `hostHeader: preserve` | no host rewrite: the backend gets the `Host` the client sent, without a port (decided, Andreas, 2026-12-23) |
| no timeout policy | Envoy's default of 15 s, written explicitly |

- **`hostHeader`.** An API has the optional field `apis.<name>.hostHeader` next to `upstream`, with the values `rewrite` (default) and `preserve`; any other value is `SCHEMA`. An override can change it per environment if `group.yaml` sets it, as for every value (merge rules of spec 001). `preserve` is for backends that need the original host name and do not read `x-forwarded-host`, e.g. to tell tenants apart or to check a signature that covers the host. It changes only the header: with an `https` upstream, SNI and the certificate check still use the upstream's host (see Clusters). Not rewriting is Envoy's behaviour without a rewrite action (assessed, not tested here). A port in the client's `Host` does not reach the backend, because both HCMs remove it before they choose the virtual host (decided, Andreas, 2026-12-26).
- **`x-forwarded-host`** (decided, Andreas, 2026-12-26). The public listener removes the header `x-forwarded-host` of the client (`request_headers_to_remove` in `rds/spg---ingress.yaml`), because Envoy would append the original host to it (documented). With `rewrite` the backend therefore gets exactly one value, the original host. With `preserve` it gets no `x-forwarded-host`, unless a policy sets `rewrite.host` (see `spg.route`).
- **Order** (decided, Andreas, 2026-12-26). Routes stand in the order of the resolved model (spec 002, Resolved model), the default route last. In front of them stands the route for empty segments. `methods` keep the order of the resource, in the route name joined with `,` and in the regular expression joined with `|`; a single method is a regular expression as well. Resources in `lds.yaml` and `cds.yaml` and the virtual hosts of a route configuration are sorted by `name`, byte by byte. All other lists have the order this spec states, because Envoy evaluates them in order.
- **Path format** (decided, Andreas, 2026-12-26). `path` is `/`, or one or more segments that each start with `/` and hold one or more of the characters `A-Z a-z 0-9 - . _ ~`. No segment is `.` or `..`. Anything else is `API_ROUTE_PATH`: a `/` at the end, `//`, `%`, `?`, `#`, `;`, a wildcard or a template such as `{id}`. These are the unreserved characters of RFC 3986. Envoy decodes them before it compares a path (`%41` becomes `A`). It leaves other characters as the client sent them, plain or encoded, or it encodes them. A route with such a character would never match, or a client could avoid its policies by writing `%3A` instead of `:`. A route is a prefix, so `/invoices` also covers `/invoices/7`. A path has at most 200 characters, because Envoy limits the size of the regular expression that a rewrite needs, and refuses the routes of the whole group above it (tested; decided, Andreas, 2026-12-27). The list can be widened later without breaking a configuration.
- **Path parameters** (decided, Andreas, 2026-12-26). Every route configuration of a group sets `ignore_path_parameters_in_path_matching: true`. In each segment, Envoy ignores `;` and everything behind it when it chooses the route, so `/admin;x=1` uses the route `/admin` with its policies. The backend gets the path as the client sent it. The public route configuration does not need the setting, because it has only the prefix `/`.
- **Empty segments** (decided, Andreas, 2026-12-27). A path in which a segment in front of a `/` holds only parameters, e.g. `/;x/admin`, gets `400 gateway_error`: Envoy would compare it as `//admin` and choose the default route, while many backends read `/admin`, so a client could avoid the policies of a route (tested). The first route of every virtual host of a group does this, with the regular expression `.*//.+|.+//` and a `direct_response`. It has no name, and the policies of the default route run before it answers. It has the metadata of the default route, so the access log and the format of its error are the same. A `//` that the client sent is no such path, because Envoy has already merged it. It leaves only a path of nothing but slashes as `//`; this path, and `/;x/`, which Envoy compares like it, use the default route, because no path of a route can be behind them (tested). `/admin/;x` is no such path either.
- **Rewrites** happen in the router, after all policies. Policies therefore always see the path the client sent. A policy with `spg.route` can replace the path of the route as well (see Adapters). All `/` at the end of the upstream's path are removed. If nothing is left, there is no rewrite. Otherwise `/api/v1` turns `/invoices/7` into `/api/v1/invoices/7`. The rest of the upstream's path stays as it is written in the resource, and the query string does not change (decided, Andreas, 2026-12-26).
- **Route name.** `<group-path>:<api> <methods> <path>`, e.g. `billing:invoices POST /invoices` or `billing:invoices default`, the notation of `spg explain`. It appears in the access log as `%ROUTE_NAME%` and for custom policies as `xds.route_name` (tested). Routes of the public listener have no name.
- **Route metadata.** Namespace `symplegate` with `api`, which is `<group-path>:<api>`, e.g. `sales/orders:orders`, and `log` (see Access log), `policies` (see If a policy cannot run at all) and `soap` (see SOAP faults).
- **CORS.** The filter `cors` in a slot is named `<id>/cors`. It reads its settings from the route, under its name, so every route whose chain has the policy carries a `CorsPolicy` under this key in `typed_per_filter_config`: declared routes, their preflight routes and the default route. The route for empty segments carries none, because no page needs to read its error. The virtual host never carries it, because Envoy fills fields that a route leaves out from the virtual host. `allow_credentials` and `forward_not_matching_preflights: false` are always written (decided, Andreas, 2026-12-27).
- **CORS preflight** (decided, Andreas, 2026-12-27). A browser asks with `OPTIONS`, which a route with `methods: [POST]` does not match. If a chain of an API contains a policy with the filter `cors`, every route of the API, also the default route, gets a second Envoy route `<route name> preflight` with the same path. It matches `:method` `OPTIONS` and the headers `origin` and `access-control-request-method`, neither of them empty, the latter with one of the methods if the route has `methods`, and is otherwise a copy of the route with the same policies. All copies stand in front of all routes, in the same order. So a preflight always uses the chain of the method it asks for, also if a route lists `OPTIONS`: such a route gets only the other `OPTIONS` requests, and its policies do not apply to a preflight (tested). The copies also exist for routes without a `cors` policy, so that no other route allows a request that such a route does not allow; their preflights go to the backend, with the policies of this chain.

## Policy chains

Every route can have its own chain of policies (spec 002), but Envoy's HCM has one fixed list of filters. The renderer bridges this with **slots** (decided, Andreas, 2026-12-23, open decision 25).

The renderer never writes a route for which it has not turned every policy instance of the chain into a filter or a setting of the route. If it cannot, it writes nothing (decided, Andreas, 2026-12-26).

### Slots

The HCM of every group has the same kind of list: empty placeholders `slot-01`, `slot-02`, … and the router. A slot is Envoy's `filter_chain` filter, which runs the filters that the current route or virtual host configures for it.

```yaml
# envoy/rds/billing.yaml, excerpt
name: billing
virtual_hosts:
  - name: billing---invoices
    domains: [invoices.example.com]
    typed_per_filter_config:                 # chain of the default route, applies to every route
      slot-01: { ...filter_chain.v3.FilterChainConfigPerRoute, filter_chain: { filters: [{ name: spg-client-contract, typed_config: ... }] } }
      slot-02: { ..., filter_chain: { filters: [{ name: spg-jwt, typed_config: ... }] } }
      slot-03: { ..., filter_chain: { filters: [{ name: spg-contract-rate-limit, typed_config: ... }] } }
      slot-04: { ..., filter_chain: { filters: [{ name: slot-04, typed_config: ... }] } }          # spg-oas-validation, ext_proc
    routes:
      - name: billing:invoices POST /invoices
        match: { path_separated_prefix: /invoices, headers: [...] }
        typed_per_filter_config:
          slot-05: { ..., filter_chain: { filters: [{ name: spg-rate-limit, typed_config: ... }] } }   # only here
      - name: billing:invoices GET /health
        match: { path_separated_prefix: /health, headers: [...] }
        typed_per_filter_config:             # drops spg-jwt
          slot-02: { "@type": type.googleapis.com/envoy.config.route.v3.FilterConfig, disabled: true }
      - name: billing:invoices default
        match: { prefix: / }
```

The example is `billing:invoices` of spec 001 with a second route `GET /health` that has `drop: [spg-jwt]`; the logging policy is left out.

- **One slot holds one policy instance.** The filter in it is named by the id from the resolved model: `<id>`, `<id>/request` or `<id>/response` for one that is split, and `<id>/cors` for the filter `cors` (see Routes, CORS). Only an `ext_proc` filter is named like its slot (see Logging of custom policies). The virtual host carries the chain of the default route, and the filter of `spg.contract_rate_limit` also if only other routes have it (see Limits and counters) (decided, Andreas, 2026-12-27).
- Two filters are the same slot of an API only if they have the same id, the same part (`request`, `response` or both) and the same definition in the same version. Envoy merges the entry of the route and that of the virtual host in a slot by the name of the filter: the same name replaces, another name runs in addition. A slot of an API therefore never holds two names (decided, Andreas, 2026-12-27).
- A route states a slot only if its filter differs from that of the virtual host. Two filters are equal if their packed messages have the same bytes (decided, Andreas, 2026-12-27).
- **Fail closed.** A route without own settings has the full chain of the API.
- **All policy changes are route changes.** A new contract, another limit or a new policy changes only `rds/<group>.yaml`, and `cds.yaml` if the policy needs a cluster that did not exist yet, e.g. for a JWKS host. Running requests and long-lived streams continue (tested), while a changed listener ends streams after the drain time (tested).
- **Slot count.** Every group has 32 slots (decided, Andreas, 2026-12-23). A group needs as many as the longest merged chain of one of its APIs; slots are assigned per API, so two APIs use the same slot for different policies. If a group needs more than 32, its list grows to the next multiple of 8, and its route configuration gets another name: `<group>---<number of slots>`, e.g. `billing---40` in `rds/billing---40.yaml`. The listener and its `stat_prefix` keep the name of the group. The reason is the order in which the agent writes files (spec 004): route files before `lds.yaml`. Envoy ignores an entry for a slot that the listener does not have yet, so for a moment the routes would run without the policies in the new slots (tested). With a new name the old listener keeps its old routes until it is replaced (decided, Andreas, 2026-12-27). Requests on connections that the public listener still has to the old listener keep the old policies until these connections are drained, at most for `drainTime`; none runs without policies (tested). Besides a new list of headers in the access log (see Access log), this is the only case in which a policy change also changes the listener of this group.
- **Empty slots.** A slot without an entry on the route and on the virtual host passes the request on unchanged and counts it in `pass_through` (documented, [filter chain](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/filter_chain_filter)). Chains may be shorter than the list and may have gaps (tested with 50 slots, 9 of them in use). Empty slots have no measurable cost: with 0, 16, 32 and 50 empty slots one worker served between 8,300 and 10,200 requests per second, apart from one run with 6,100 at 16 slots, and the runs differed more than the slot counts (tested, small test machine, three runs, routes that answer directly).
- **Errors stay local.** If Envoy rejects a filter configuration, it rejects this one route file and keeps the previous one (tested). Other groups are not affected.

**Risk**, accepted with the decision for slots. Envoy describes `filter_chain` as "a general solution for route level filter chains" (documented, [filter chain](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/filter_chain_filter)), but it is new since 1.39, and its API page warns (documented, [filter_chain.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/filter_chain/v3/filter_chain.proto)):

- It "has not had substantial production burn time".
- It has "an unknown security posture and should only be used in deployments where both the downstream and upstream are trusted". The clients of this gateway are not trusted (open decision 2). Envoy says the same about its Wasm extension, whose risk was accepted. `filter_chain` itself reads no request data, it only creates the configured filters, so the risk is smaller than with Wasm (assessed).
- `set_filter_state`, which keeps the path for the access log, is marked as alpha; it copies one text (assessed).
- "Not all HTTP filters are compatible". The end-to-end tests therefore run every adapter inside a slot. Tested so far: `jwt_authn`, `rbac`, `local_ratelimit`, `cors`, `header_mutation`, `buffer`, `compressor`, `wasm`, `ext_proc`, and `ext_authz` with an unreachable service; only loaded: `ratelimit`, `csrf`, `fault`.

### Assigning slots

Per API, deterministic, without state from earlier runs:

1. **Filter sequence.** The list of a route contains each of its filters once. The filters that act in both directions stand in their common order. Before the first of them, between two of them and behind the last one stand first the filters that act on the request only, in the order in which they run, then the filters that act on the response only, in the reverse of the order in which they run. Instances of `spg.route` and `spg.access_log` have no filter and are left out (decided, Andreas, 2026-12-27).
2. **One slot per filter.** Two filters of a route have an order if they act in a common direction. The routes are taken one after another, first the default route, then the others in the order of the resolved model. A filter gets the slot that a filter with the same id, direction and version of its definition already has, unless its order on this route contradicts the order of the routes before it, directly or through other filters. Only then does it get another slot, and each route uses the one that fits. This can happen when an exemption changes the position of an instance on one route only (decided, Andreas, 2026-12-27).
3. **Who gives way.** On each route the filters of `spg.contract_rate_limit` are placed first, then those of `local_ratelimit`, then the others in the order of the sequence. A contradiction therefore costs a filter without a counter its common slot, and the limit of the clients stands in one slot on all routes of an API; only of two such limits in opposite order can one get a second slot (decided, Andreas, 2026-12-27).
4. **Order of the slots.** Of the filters that no other one has to precede any more, the one comes next that appears first, counted over the routes in the order of step 2 and then by the sequence of the route (decided, Andreas, 2026-12-27).

### Request and response order

Envoy runs filters in list order for requests and in reverse order for responses (tested inside slots). Spec 002 gives one order per direction.

- Instances whose positions agree in both directions become **one** filter.
- Otherwise some instances become **two** filters, `<id>/request` and `<id>/response`, each active in one direction only. This is decided for every route on its own, among the instances that run in both directions:
  1. An instance whose filter cannot be split stays whole. Of the built-in filters this is only `cors`, and a chain holds at most one instance with it (see Adapters, `cors`).
  2. An instance that stands before one of these on the request and behind it on the reversed response, or the other way round, is split.
  3. Of the others, a longest common subsequence of the request order and the reversed response order stays whole, and the rest is split. If several are equally long, the one is taken that contains the first instance, in request order, in which they differ.
- Two instances whose filters cannot be split never stand in one chain, so every order can be built (proposal).
- An instance that runs in one direction only is one filter with the name `<id>`.
- An instance whose filter cannot be split must run in both directions. If the `directions` of its entries or an exemption leave it only one, this is `RENDER_ORDER`; the message names the policy and the direction that is missing (decided, Andreas, 2026-12-27).
- If a `header_mutation` instance runs in one direction only, its configuration for the other direction has no effect; this is no finding, because an exemption can skip one direction (decided, Andreas, 2026-12-27).

**Self-check.** After building a route configuration, the renderer computes from the messages of `lds.yaml` and of the route file which filters Envoy runs on every route. For each slot in the list of the listener these are none if the route disables the slot, otherwise the filters of the virtual host whose names the route does not repeat, and those of the route. They must be exactly the filters built for the instances of the resolved chain, compared with their whole configuration, each once. Those that act on the request must stand in the order `request`, those that act on the response in the reverse of `response`; an instance without a filter is left out. A filter that reads a message of its own from the route, today only `cors`, must find it on the route itself, except on the route for empty segments. Every other key in `typed_per_filter_config` must name a slot of the listener. A preflight route is compared with the chain of the route it copies. Every cluster that a filter names must be in `cds.yaml`. The check does not use the table of slots that the renderer assigned. Envoy does not find such errors: a per-route entry for a slot that does not exist passes `--mode validate`, and so does a JWKS cluster that does not exist (tested) (decided, Andreas, 2026-12-27).

A difference is a bug in `spg`, and so are a message that violates the rules of Envoy's API and two resources with the same name but different content. `render` then writes nothing and ends with exit code 2 as an internal error (spec 001). The message names the file and the resource, never a value from a resource or a text of the Protobuf library (decided, Andreas, 2026-12-26).

### Limits and counters

- A route whose limit has the same values as that of its API states nothing and shares the counter of the virtual host, also if it lists the policy itself; `60s` and `1m` are the same value. A route with other values has its own counter, and its requests do not count towards the shared one (tested). So has a route on which the limit stands in another slot (see Assigning slots). To count separately with equal values, or to apply both limits, the team adds a second instance with `id` (spec 002) (decided, Andreas, 2026-12-27).
- A content change of a group's route file resets the `local_ratelimit` counters of this group (tested). For limits per second or minute this does not matter; daily quotas need a service (T-04).
- **Limits per client count per API.** The filter of `spg.contract_rate_limit` stands at the virtual host also if the default route lacks the policy. The default route, the route for empty segments and every other route without it then disable its slot. So the requests of a client count for all routes of the API together, also if only some routes have the policy. Its slot is the same on all routes, whatever other policies they have (see Assigning slots). Only a route on which the policy has another id or another version of its definition counts on its own (tested) (decided, Andreas, 2026-12-27).
- Limits count per gateway instance (T-01), so an API on two gateways has separate counters.

### Request bodies

- **Streamed by default.** Without a policy that reads the body, both HCMs pass it on as it arrives, and the gateway sets no size limit (tested up to 200 MB). The timeout of a route starts when the request is complete: an upload that lasts 6 s passes a route with a timeout of 2 s (tested).
- **Policies that read the body buffer it themselves** (decided, Andreas, 2026-12-23): Envoy keeps streaming before and after the policy. `extProc` with `requestBody` uses the mode `FULL_DUPLEX_STREAMED` with `request_trailer_mode: SEND`. Envoy passes the body to the service in pieces and keeps none of it while the service collects; "the server may choose to buffer any number of chunks of data before processing them" (documented, [processing_mode.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto)), and it returns the body in pieces, which Envoy sends to the backend. The pieces must stay small, or the body would lie in Envoy's memory again: "the individual response chunk size is recommended to be no greater than 64K bytes" (documented, same page). The helper code for `ext_proc` services collects the body and returns it in pieces of 64 KiB, so a validator still checks one complete body. Without trailers, the end of the body follows as an empty piece of its own: Envoy's `buffer` filter does not check its limit on a piece that arrives together with the end of the stream, so a size limit behind the policy would otherwise let a body of up to 64 KiB pass whatever its limit (tested) (decided, Andreas, 2026-12-27).
- **Tested** with bodies of 48 and 200 MB, three uploads each: the body arrives unchanged, and with one upload at a time and a backend that reads at once, Envoy's peak memory rises from 62 to about 95 MB for both sizes. The test service, which copies naively, needed about three times the body. A rejection reaches the client with the status and code of the service; the backend sees the headers of a request that is then aborted, and no byte of the body. An upload that lasts 6 s passes with a `message_timeout` of 2 s. The throughput was about 190 MB per second, against 600 to 900 without a policy (small test machine).
- **On the way back Envoy holds what the backend has not read yet** (tested): with a backend that reads 20 MB per second, an upload of 100 MB raised Envoy's peak memory by 108 MB, i.e. by the whole body, while the same upload without a policy raised it by 5 MB. Envoy does not slow the service down to the pace of the backend, and no setting tried changes that (tested): the service had returned the 100 MB within 0.2 to 0.4 s, also with HTTP/2 windows of 65535 bytes on the service's cluster, with `per_connection_buffer_limit_bytes` of 32 KiB on the backend's cluster, and with both. Only the service can slow the return: when it returned at 20 MB per second, Envoy's memory rose by 26 MB, but a service does not know the pace of the backend.
- **Towards the service Envoy does slow down** (tested): a service that reads only 20 MB per second made an upload of 100 MB last 6.5 s, and Envoy's peak memory rose by 26 MB instead of by the body. A service that stops reading therefore holds the client back without filling Envoy.
- **The service answers the headers only with its verdict** (decided, Andreas, 2026-12-23). In this mode a service may buffer the entire message, including the headers, before it sends back any response (documented, [processing_mode.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto)). Tested: when the service holds its answer to the request headers until the body is checked, a rejected request opens no connection to the backend, while otherwise the backend gets the headers of a request that is then aborted. An accepted request arrives unchanged, with `Content-Length` and chunked, and an upload that lasts 6 s still passes. The helper code does this for every policy with `requestBody`.
- **The service enforces its own `timeout`** (decided, Andreas, 2026-12-23). `message_timeout` does not apply when the body mode is `FULL_DUPLEX_STREAMED` (documented, [ext_proc.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/ext_proc.proto), field `message_timeout`). Tested: a service that never answered after the body was ended neither by a `message_timeout` of 2 s nor by a route timeout of 30 s within 45 s, because the route timeout starts only when the request has reached the router completely. An `idle_timeout` of 3 s on the route ended it with `504` and the detail `stream_idle_timeout`; without `spg.route` the renderer sets none, so the 5 minutes of the group's HCM apply as the backstop (decided, Andreas, 2026-12-23; documented, [http_connection_manager.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto), field `stream_idle_timeout`). The renderer therefore writes the definition's `timeout` into the document as `context.timeoutMs`. It limits the time from the last piece of the body to the verdict, and when it passes, the helper code answers by itself according to `onFailure`: `503 policy_unavailable`, or it lets the request pass.
- **A bound for what a service collects** (decided, Andreas, 2026-12-23; the sizing is assessed). The size limit bounds one body, not the sum of all bodies. Every service therefore has a budget of bytes it may hold at the same time. For a request with `Content-Length` it reserves the size before it reads; without one it reserves piece by piece. When the budget is used up, the service stops reading, which holds the client back (see above), and if no budget becomes free within `timeout` it answers `503` with the code `policy_overloaded` and `Retry-After`. As a starting point the budget is a quarter of the container's memory limit: the naive test service needed 1.3 to 1.6 times the collected bodies, and parsing comes on top. With a limit of 1 GiB that is 256 MiB, i.e. 32 bodies of 8 MiB at the same time. In the worst case Envoy holds the same bytes again on the way back, so Envoy's memory limit has to include the budgets of the services. The numbers are in [spec 011](../011-workload/spec.md), the metric that counts refusals belongs to the validator spec. A route whose size limit, or `context.maxRequestBytes` without one, exceeds the budget of a service it uses could never be served completely and is `RENDER_SERVICE_BUDGET`. `RENDER_SERVICE_BUDGET` compares `context.maxRequestBytes` of a policy that reads request bodies with the budget of its service on the gateway, a quarter of the memory of spec 011; an equal value passes. It runs per gateway, environment, bundle and slice like `GATEWAY_SERVICE_MISSING`, and is not reported for a service that the pods do not run or whose memory is not known because of a finding, nor for a route whose size limits are not all known: its chain is incomplete (spec 002), a size limit has a finding on its configuration or its definition, or `RESOLVE_AMBIGUOUS` or `RESOLVE_VERSION_CONFLICT`, or a policy names no filter that has an adapter. It points to the `ref` or `policy` of the entry that sets the smallest size limit of the route, or, without a size limit, of the first entry of the policy that reads the body. Further places are the value of `resources.services.<name>.memory`, without it the key `apis` of the gateway, and the key of the API (decided, Andreas, 2026-12-27).
- **Under load** (tested; 50 uploads at the same time, Envoy with two workers, peak memory in MB; the backend of the test is slow, and the test service copies naively):

  | | 50 × 10 MB: Envoy | service | 50 × 40 MB: Envoy | service |
  | --- | --- | --- | --- | --- |
  | no policy that reads the body | 200 | | 262 | |
  | the service buffers (chosen) | 315 | 814 | 855 | 2560 |
  | Envoy buffers (`BUFFERED`) | 1051 | 136 | 4137 | 591 |

  Without such a policy Envoy needs 3 to 4 MB per running upload, whatever its size. If the service buffers, most of the memory moves to the service, and Envoy's share depends on how fast the backend reads. If Envoy buffers, it holds about twice the sum of the bodies. For 2 GB of bodies, Envoy and the service together used 12 s of CPU time when the service buffers, 8 s when Envoy buffers, and 2 s without a policy.
- **Why not Envoy's own buffering** (`BUFFERED`, measured as the alternative): Envoy's peak memory rose to 234 MB for a body of 48 MB. Envoy buffers at most the buffer limit of the group's listener, 1 MiB by default (documented, [listener.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/listener/v3/listener.proto)), so 2 MB got `413` before the service saw them, unless a `buffer` filter earlier in the chain or the route field `per_request_buffer_limit_bytes` raised the limit (tested with 8 MiB). The body is then one gRPC message, and a gRPC server accepts 4 MiB by default (tested with a Go server: 6 MB gave `503`). In the chosen mode Envoy sends pieces as they arrive, up to about 1 MiB (tested). Behind a size limit policy, however, the whole body is one piece, because the `buffer` filter releases it at once: with the default of a gRPC server, 4 MiB, a body of 6 MB gets `503` (tested). A service therefore has to accept messages of any size; its `context.maxRequestBytes` and its budget are the limits that count. The `buffer` filter also gives a chunked request a `Content-Length` (tested), so behind a size limit the service can reserve the size before it reads (decided, Andreas, 2026-12-27).
- **One place for the limit** (decided, Andreas, 2026-12-23): the size limit policy of the route (V-05). A route with neither a size limit nor a policy that reads the body stays unlimited.
- **The limit reaches the policy** (decided, Andreas, 2026-12-23): the renderer writes the `maxRequestBytes` of the route's size limit into the document of every policy with `requestBody`, as `context.maxRequestBytes`. The service stops collecting at this size and answers `413` with the code `request_too_large`. Without a size limit on the route the value is 1048576, so that a service never collects without a bound; a route that sends larger bodies to such a policy needs a size limit that states the maximum. A validator with `mode: report` never rejects: above the limit, or when its budget or `timeout` is exhausted, it logs this and passes the body on unchecked (proposal, [spec 010](../010-validators/spec.md); tested with 20 MB and a limit of 1 MiB).
- **The size limit itself** is Envoy's `buffer` filter, which waits "for a fully buffered complete request" (documented, [buffer](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/buffer_filter)). On a route with a size limit Envoy therefore still holds up to `maxRequestBytes` in memory for every running upload, and about three times as much if a policy that reads the body stands behind the limit: one upload of 96 MiB raised its memory by 101 MiB with a limit, by 34 MiB with such a policy, by 291 MiB with both and by 3 MiB with neither (tested on macOS) (decided, Andreas, 2026-12-27). A larger body gets `413 request_too_large`, with `Content-Length` and chunked (tested with 10 MiB: 5 MB pass, 12 MB do not). This standard behaviour stays for now (decided, Andreas, 2026-12-23). A limit that only counts bytes while streaming would keep Envoy's memory free, but it would again require backends to cope with aborted requests: a body without `Content-Length` is cut off after its start has reached the backend (assessed). It is noted as a later custom policy (V-11).
- **Upper bound.** The platform caps `maxRequestBytes` through the `configSchema` of its size limit definition, because a collected body is held in memory.
- **Passing pieces on before the end is possible, but it aborts instead of rejecting.** Not needed for now (decided, Andreas, 2026-12-23): validation against a specification assumes the whole request body is buffered. With the `ext_proc` mode `STREAMED`, the service gets the body "in pieces as they are seen" (documented, [processing_mode.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto)) and Envoy passes each piece on after the service answered. Tested: uploads of 50 and 300 MB pass unchanged in pieces of about 0.5 MB at roughly half the throughput of a route without policies, and the backend gets the body chunked, without `Content-Length`. When the service rejects after 20 MiB, the client gets the status and code of the service and the connection is closed, but the backend has already received 19 MB of a request that never ends.


### Response bodies

Only policies with `responseBody` in `needs` are concerned. Response validation (V-04) is planned for later, so this section fixes the mode and records what was tested (Envoy 1.40.2). The price is accepted with the decision: such a response has no `Content-Length`, and its first byte reaches the client only after the check.

- **Same mode as request bodies** (decided, Andreas, 2026-12-23): `FULL_DUPLEX_STREAMED` with `response_trailer_mode: SEND`. The service collects the response, checks it and returns it in pieces.
- **Tested:** responses of 20 and 48 MB arrive unchanged, and for 48 MB Envoy's peak memory rose by 23 MB. The client gets the response chunked, without `Content-Length`. With a client that reads 20 MB per second Envoy held the body (plus 50 MB for 48 MB), as on the request side.
- **The service must hold its answer to the response headers until its verdict** (tested). Otherwise the client has already received `200` and the headers when the service rejects, and the connection is closed without a body. With the answer held, the client gets the status and code of the service, e.g. `502`. A policy that reads the response therefore delays the first byte until the whole response is there; it does not fit event streams or large downloads.
- **Why not `BUFFERED`** (tested): 0.5 MB pass with `Content-Length`, and a rejection reaches the client cleanly, because Envoy holds the headers itself. But 2 MB give `500` with the detail `response_payload_too_large`, since Envoy buffers at most 1 MiB; `per_request_buffer_limit_bytes` on the route raises the limit (with 8 MiB, 6 MB pass and 9 MB do not). For 48 MB Envoy's peak memory rose by 146 MB.
- **`context.maxResponseBytes`** is always 1048576. A service that would have to collect more treats this like a failure, according to `onFailure`. A larger limit comes with the first policy that needs one (decided, Andreas, 2026-12-27).
- **Answers of the gateway.** An `extProc` policy for responses also gets the answers that the gateway or another policy made, even if the request never reached it; if it fails with `deny`, its `503` replaces them. The exception is the fault with which `spg-soap-fault` replaces an error of the backend: policies that act on the response after it do not see it and do not run (tested; see SOAP faults). A Wasm policy gets them only if the request had reached it (tested) (decided, Andreas, 2026-12-27).

## Adapters

An adapter turns one resolved instance into Envoy configuration. It is Go code in `spg` (decided, open decision 11), chosen by `implementation.type` and, for `type: envoy`, by `implementation.filter`. Names starting with `spg.` stand for features that are not an HTTP filter of their own.

| `filter` | Policies | Accepted configuration (excerpt) | Generates |
| --- | --- | --- | --- |
| `envoy.filters.http.jwt_authn` | A-01 | `issuer`, `audiences`, `jwksUri`, `forward` | filter, cluster for the JWKS host |
| `envoy.filters.http.rbac` | A-05, V-07 | `allow`, `deny` (CIDR), `requireHeaders` | filter |
| `envoy.filters.http.local_ratelimit` | T-01 | `requests`, `per`, `burst` | filter |
| `spg.contract_rate_limit` | T-01 per contract | none, uses the plans and contracts of the API | `local_ratelimit` filter, see Contracts |
| `envoy.filters.http.cors` | V-08 | `allowOrigins`, `allowMethods`, `allowHeaders`, `exposeHeaders`, `maxAge`, `allowCredentials` | filter, policy per route, preflight route |
| `envoy.filters.http.header_mutation` | X-01, V-07 | `request` and `response` with `set`, `append`, `remove` | filter, splittable |
| `envoy.filters.http.buffer` | V-05 | `maxRequestBytes` | filter |
| `spg.route` | T-05, X-02 | `timeout`, `idleTimeout`, `retries`, `rewrite`, `redirect` | fields of the route |
| `spg.access_log` | O-01 | `includeHeaders`, `headers` | route metadata and log format |
| `spg.soap_fault` | O-09 | none | `custom_response` filter and route metadata, see SOAP faults |

Rules for every adapter:

- **Published configuration.** An adapter has a JSON Schema of the configuration it accepts; `spg schema export` writes it. The `configSchema` of a definition may offer fewer properties or stricter rules, e.g. only `allow` for an `spg-ip-allow-list`. What does not fit is `DEF_ADAPTER_SCHEMA`, and an unknown `filter` is `DEF_ADAPTER_UNKNOWN`. The schema is a JSON Schema draft 2020-12 without `$id` and without references to other files, and it is itself a valid `configSchema`, so a definition can start from a copy of it (decided, Andreas, 2026-12-27).
- **What `DEF_ADAPTER_SCHEMA` compares** (decided, Andreas, 2026-12-27). `DEF_ADAPTER_SCHEMA` compares the `configSchema` with the adapter's schema as merging reads both (spec 002): through `properties`, `additionalProperties`, `items`, `$ref` and `allOf`. It reports:
  - a property the adapter does not know, at its key. A property with the schema `false` is not offered;
  - a property the adapter requires that is neither in `required` nor has a `default`, one finding per property, at the key of the map that lacks it, for the configuration itself at the key `configSchema`;
  - a `type` that allows a type the adapter does not accept, at its value;
  - `x-type: credential` or `x-type: file` where the adapter has no such mark, at its value. No built-in adapter has one.

  Limits, `enum`, `pattern`, `patternProperties`, an open `additionalProperties` and names that occur only in `anyOf`, `oneOf`, `if` or `not` are not compared; the check of the merged configuration finds what they let through (spec 002, `RESOLVE_CONFIG`). The comparison applies to `type: envoy`; for `type: wasm` see below. It is left out for a definition with `DEF_ADAPTER_UNKNOWN`, `DEF_SCHEMA_INVALID` or `DEF_MERGE` and for a `configSchema` that is unknown because of a `SCHEMA` finding; its directions are checked also then, except with `DEF_ADAPTER_UNKNOWN`. The rule runs once per version, used or not, without environments.

  For `type: wasm` one thing is reported: every `x-type: file` in the `configSchema`, wherever the mark stands, also below `anyOf` or in `$defs`, at its value, because a module cannot read files (decided, Andreas, 2026-12-27). For `type: extProc` the same holds for a definition without `local`, because a service outside the pod cannot read the files of the gateway (spec 019); while a `SCHEMA` finding leaves `local` unknown, nothing is reported. With `local`, `extProc` takes every `configSchema`. The exceptions of the comparison apply to both types (decided, Andreas, 2026-12-27).

  A definition with the filter `spg.contract_rate_limit` needs an `spg-rate-limit` definition whose highest version has the filter `envoy.filters.http.local_ratelimit`, because that one describes the limits of plans and contracts. With another adapter it is `DEF_ADAPTER_SCHEMA` at the value of `filter` of the first definition; the finding belongs to both definitions. It is not reported if there is no `spg-rate-limit` definition (`PLAN_NO_DEFINITION`), if the load stage leaves it out, or if it has `DEF_ADAPTER_UNKNOWN` (decided, Andreas, 2026-12-27).
- **Whatever the schema of an adapter accepts can be rendered, and Envoy accepts it.** An adapter therefore reports no findings of its own. A message that violates the rules of Envoy's API is a bug in `spg` (see Self-check) (decided, Andreas, 2026-12-27).
- **Directions** (decided, Andreas, 2026-12-27). What an adapter can do:

  | Filter or type | Directions | Can run in one direction only |
  | --- | --- | --- |
  | `jwt_authn`, `rbac`, `local_ratelimit`, `buffer`, `spg.contract_rate_limit`, `spg.route`, `extAuthz` (V1) | `request` | – |
  | `spg.soap_fault`, `spg.access_log` | `response` | – |
  | `cors` | `request` and `response` | no |
  | `header_mutation`, `wasm`, `extProc` | `request` and `response` | yes |

  `directions` of a definition may contain only directions of its adapter, and for `cors` it must contain both. Otherwise it is `DEF_ADAPTER_SCHEMA`, at the item that the adapter does not have or, for `cors`, at the key `directions`.
- **Typed.** Adapters build the Go types of `go-control-plane` and call their `Validate`, so a wrong field name does not compile.
- **Escaping.** Envoy reads `%` in header values as the start of a variable. Every value from a resource is escaped there (`%%`), and values in regular expressions are quoted (tested for route headers, `header_mutation` and `ext_proc` metadata). `%` is doubled only where Envoy reads a format string: values of headers in `request_headers_to_add`, `response_headers_to_add` and `header_mutation`, `initial_metadata` of a gRPC service, and texts inside a format. All other fields hold the value as it is, e.g. `host_rewrite_literal`, `substitution` of `regex_rewrite`, prefixes, names, metadata and addresses. The formats of the error answers and of the access log contain no value from a resource except the header names of `spg.access_log` and the names of the gateway, the environment and the group, whose form allows no `%` (decided, Andreas, 2026-12-26).
- **Route features** are settings of the whole route, wherever their policy stands in the chain; only `spg.soap_fault` also has a filter in a slot. Their fields are `timeout`, `idleTimeout`, `retries`, `rewrite.path`, `rewrite.host` and `redirect` of `spg.route`, the access log line of `spg.access_log` and the format of errors of `spg.soap_fault`. If two instances of a chain set the same field, this is `RENDER_CONFLICT`, also with equal values and also if a value comes from a `default`. There is one finding per pair of instances and set of fields (see Findings); the message names the fields. The renderer's own defaults, e.g. `timeout: 15s`, are no conflict. `redirect` next to other fields is none either: they have no effect on a route without a backend (decided, Andreas, 2026-12-27).
- **CORS headers.** The filter `cors` has a slot, but what it writes belongs to the whole route as well: an answer has one set of CORS headers. Two instances with this filter in one chain are `RENDER_CONFLICT` with the field `the CORS headers`, whatever each of them sets and in whatever order they run (see Adapters, `cors`) (proposal).
- **Enforced limits.** `local_ratelimit` always sets `filter_enabled` and `filter_enforced` to 100 %, because both default to 0 % (documented).
- `stat_prefix` of `spg.contract_rate_limit` is `contracts---<group>---<api>`, shortened like a name, so that its counters are separate from those of `spg-rate-limit` (decided, Andreas, 2026-12-27).

HTTP Basic with client ID and secret (A-02) does not use Envoy's `basic_auth` as the concept planned: that filter supports only SHA-1 hashes, all users in one string (documented, [basic_auth.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/basic_auth/v3/basic_auth.proto)), and knows no contracts. The `spg-client-contract` module reads both forms, custom headers and Basic.

### Built-in adapters in detail

What the schema of an adapter cannot say, and what Envoy gets (decided, Andreas, 2026-12-27).

#### `jwt_authn`

**Required.** `issuer`, `audiences` with at least one entry and `jwksUri` are required. `spg` never derives `jwksUri` from `issuer`: the address differs between identity providers, and `spg` does not use the network. A platform with one provider sets `default`s in its definition. `jwksUri` is an `http` or `https` URL without user information and fragment, with a host of at most 253 characters.

**Keys.** Envoy fetches the keys itself (`remote_jwks`): `timeout: 5s`, `cache_duration: 300s` and `async_fetch` with `failed_refetch_duration: 5s`; there is no `retry_policy`. The values are fixed. Consequences (tested): while Envoy has keys, no request fetches them or waits for them, also not for a token with an unknown `kid`. A changed key works after at most 5 minutes. While Envoy has no keys, every request with a token of the right `iss` fetches them itself, waits for the answer for at most 5 s and then gets `503 policy_unavailable`; Envoy itself tries again every 5 s. A provider that does not answer therefore holds requests, and clients multiply the load on one that has problems. Envoy keeps the keys it has while the provider does not answer, but only until the route file of the group changes. Every change of this file, also one for another API of the group, starts without keys and fetches them again, once per place where the policy is configured; requests use the old file until then. If the provider does not answer, the new file takes effect after 5 s, and every API of the group with this policy answers `503 policy_unavailable` until the provider is back.

**Token.** The token is read only from `Authorization: Bearer <token>`: the header must occur once and hold nothing else, and `Bearer` is compared with its letter case. Anything else is `401 token_invalid`. Envoy alone would find `Bearer ` anywhere in the value, so with `forward: true` the backend could read another token than the one that was checked (tested). The filter therefore has two rules: the first asks for the token if the header matches `Bearer +[A-Za-z0-9_.-]+`, the second, for all other requests, asks for a token in the header `:none`, which no client can send (decided, Andreas, 2026-12-27). A token in the query parameter `access_token` is ignored and passed on like every other parameter. A token must have `exp` (`require_expiration: true`); `exp` and `nbf` may differ by 60 s from Envoy's clock (`clock_skew_seconds: 60`). `iss` must equal `issuer` exactly, and `aud` must contain one of `audiences`; Envoy compares audiences without `http://` or `https://` in front and without one `/` at the end.

**Header.** After the check the header `Authorization` is removed. With `forward: true` it stays for later policies and the backend. No claim is passed on in a header. A route with two instances accepts only a token that satisfies both, and the first needs `forward: true`.

#### `rbac`

The filter has the action `DENY` and one policy per option, all with the id of the instance in front: `<id>/allow` applies to every client outside the networks of `allow`, `<id>/deny` to every client inside those of `deny`, and `<id>/requireHeaders` to every request that lacks one of the headers. So all options must be satisfied, and `deny` wins over `allow`. The answer is `403 access_denied` for each of them; the access log names the policy, e.g. `rbac_access_denied_matched_policy[spg-ip-allow-list/allow]`.

- The address is the client's address (see Internal listeners, `trustedProxies`), compared as `remote_ip`. Every IPv4 network is written twice, plain and as `::ffff:<address>/<96 + length>`, because a load balancer may write an IPv4 address in that form. For the same reason an IPv6 network that holds these addresses, such as `::/0`, is written without `::ffff:0.0.0.0/96`, so it fits IPv6 clients only.
- A client without a known address never passes a policy with `allow` or `deny`.
- `requireHeaders`: names are compared without regard to case and are written in lower case, each once, in the order of the configuration. A header with an empty value counts as missing, also if it occurs a second time with a value (tested).

#### `local_ratelimit`

`requests` and `per` are required, `burst` is optional. `per` is a number of whole seconds, minutes or hours, e.g. `1s`, `5m`, `1h`. The bucket holds `burst` tokens, or `requests` without it, and gets `requests` tokens per `per`, which Envoy adds evenly over the period. After a pause a client can therefore send `burst` requests at once. A `429` has the header `retry-after` with the seconds until the next token, i.e. `per` divided by `requests`, rounded up, at least 1. There are no `x-ratelimit-*` headers. `stat_prefix` is `<group>---<api>`, shortened like a name.

#### `cors`

`allowOrigins` is required. An entry is `*`, an origin as browsers send it, in lower case and without a path or the default port of its scheme (`https://app.example.com`, `http://localhost:3000`, `http://[::1]:3000`), or one with `*` as its first label: `https://*.example.org` allows every direct subdomain, not `https://example.org` and not `https://a.b.example.org`. `null` is not accepted, because every sandboxed page has this origin. `allowMethods`, `allowHeaders` and `exposeHeaders` are written as lists joined with `,`; what is not configured is not sent. `maxAge` is a number of whole seconds, minutes or hours. `allowCredentials` is `false` by default; with `true`, `*` is not accepted in any list, because Envoy would allow every origin with credentials and browsers read `*` in the other lists literally.

Every route with the policy adds `vary: origin` to its answers, because the answer depends on the origin and a cache must not mix them. The answer to a preflight does not have it: the filter sends it itself, and caches do not store answers to `OPTIONS` (tested). A policy with `header_mutation` that sets or removes `vary` in the response replaces this value as well; `append` keeps it. Every route with the policy also removes `access-control-allow-origin`, `access-control-allow-credentials` and `access-control-expose-headers` from the answer of the backend. Envoy replaces only the headers that the policy sets, so those of the backend could allow more than the policy: with `*`, a backend that wrongly sends `access-control-allow-credentials: true` would let every page read answers with cookies (tested; decided, Andreas, 2026-12-27). A redirect of `spg.route` has no CORS headers; Envoy adds none there.

The standard definition `spg-cors` has the directions `request` and `response` with the default phases `pre-auth` and `pre-client`, so a preflight is answered before a token is asked for.

**One instance per route chain.** A chain holds at most one instance with the filter `cors`. A second one is `RENDER_CONFLICT` (see Route features), however it comes about: through an entry with an `id`, a named policy, a second entry in one list, another definition with this filter or the replacement of an exemption (proposal). The reasons, all tested with two instances of `spg-cors` on Envoy 1.40.2:

- **The answer allows what either instance allows.** Envoy runs each instance as a filter of its own. A filter adds its headers if the origin is in its `allowOrigins`, and it never removes the headers of another filter. A group binding requires `allowOrigins: [https://app.example.com]` with `allowCredentials: false`. If the API adds an instance with `true` for the same origin, a `GET` from that origin gets `access-control-allow-credentials: true`. If the API adds an instance for `https://evil.example.net`, a `GET` from there gets `access-control-allow-origin: https://evil.example.net`, and with `true` the credentials header as well. The settings of the required instance stay as they are, so no rule of spec 002 reports it.
- **Only the first instance answers a preflight.** The first instance in the request order answers every preflight itself, also one from an origin that only the second instance allows, and then without CORS headers. So two instances do not serve an API that wants one origin with cookies and another without: every call that needs a preflight fails from the origin that only the second instance allows.

For the filter, the policy per route and the preflight routes see Routes.

#### `header_mutation`

`request` and `response` each take `remove` (a list of names), `set` and `append` (maps from name to value). They act in this order, `set` and `append` sorted by name. `set` replaces all values, `append` adds one behind them. Names are written in lower case. A value has 1 to 8192 printable ASCII characters without a blank at either end and is sent as written, also with `%`.

Not accepted are names whose change breaks the message or bypasses the gateway: in both directions names that start with `:`, `host` (Envoy rejects a change of it; for the request see `spg.route`, `rewrite.host`), `connection`, `content-length`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `transfer-encoding` and `upgrade`; in the request also `x-forwarded-host` and `x-request-id`, and in `set` and `append` of the request every name that starts with `x-envoy-`.

#### `spg.route`

**Rewrite.** `rewrite.path` replaces the path of the route, i.e. the prefix that chose it; the rest of the request's path stays. The path of the `upstream` stays in front. With the upstream `https://invoices.internal/api/v1`, the route `/legacy` and `path: /v2`, `/legacy/7` becomes `/api/v1/v2/7`. For the default route the prefix is `/`. Path parameters in the replaced segments are dropped. `rewrite.host` sets the `Host` header for the backend, whatever `hostHeader` says, and the original host goes into `x-forwarded-host`, also with `preserve`; the connection, SNI and the certificate check still use the upstream.

**Redirect.** `redirect` needs `host` or `path`. `scheme` is `https` by default, `status` `307`; allowed are `301`, `302`, `303`, `307` and `308`. `path` replaces the path of the route as in a rewrite, without the path of the upstream; the query stays. The redirect is answered after all policies, so a route with `spg-jwt` redirects only requests with a token. A route with a redirect has no backend: `timeout`, `idleTimeout`, `retries` and `rewrite` of its policies have no effect there.

**Timeouts.** `timeout` is the time for the whole answer of the backend, `idleTimeout` the time without a byte in either direction. Both are greater than zero; there is no way to switch them off. If `timeout` is longer than 5 minutes and `idleTimeout` is not set, the route gets an idle timeout as long as `timeout`, because the 5 minutes of the group would otherwise end a request whose backend is silent for longer.

**Retries.** `retries.max` is required, 1 to 5 further attempts. `retries.on` lists when: `connect-failure` (default), `reset-before-request`, `reset`, `gateway-error` and `5xx`. `retries.perTryTimeout` limits one attempt. The default is safe for every method, because the backend has not seen the request; with `reset`, `gateway-error` and `5xx` a `POST` can run twice. Envoy tries a request again only if it can keep its body: up to 1 MiB, or up to `maxRequestBytes` on a route with a size limit. If a larger body is still arriving when an attempt has failed, the answer is `503 upstream_unavailable` (tested).

## Custom policies

`wasm` and `extProc` have one generic adapter each (decided); `extAuthz` gets one in V1 (see below). All get the same JSON document:

```json
{
  "context": { "gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices",
    "definition": "spg-client-contract@1.3.0", "directions": ["request"], "id": "spg-client-contract", "logLevel": "info" },
  "config": { "idHeader": "x-client-id" },
  "contracts": [
    { "client": "sales/orders:orders-app", "clientId": "orders-app", "plan": "gold", "status": "active",
      "secretHashes": "${spg:credential:sales.orders.orders-app}" }
  ]
}
```

- **Fields.** `config` and `context` are always there, `contracts` only with `needs: [contracts]`; nothing else stands at the top. `context` has the fields of the example: `definition` is `<name>@<version>` with the exact version, `group` the path of the group of the API, and `directions` those in which this filter runs, request first, so a policy that is split has one per document. `config` is the merged configuration of the route with all defaults filled in, `{}` if there is none (decided, Andreas, 2026-12-27).
- **More context for `extProc`:** `context.timeoutMs` and `context.onFailure` for every policy, `context.maxRequestBytes` if the filter runs on requests and `needs` lists `requestBody`, `context.maxResponseBytes` in the same way with `responseBody`. These values belong to the configuration of the filter, so a route with another size limit gets its own variant (decided, Andreas, 2026-12-27).
- **`context.maxRequestBytes`** is the smallest `maxRequestBytes` of all size limits in the chain of the route, wherever they stand, since all of them act (tested; behind a policy that reads the body only if its service sends the end of the body on its own, see Request bodies), and 1048576 without one, also if the route has dropped it or an exemption skips it (decided, Andreas, 2026-12-27).
- **Contracts.** The list holds the contracts of the API in this slice, in the order of the resolved model (spec 002), so expired ones and those of other environments are not in it. An entry has `client`, `clientId`, `plan` and `status`, which is `active` or `suspended`, and with `credentialHashes` also `secretHashes`. A suspended contract keeps its hashes, so that only the client itself learns that it is suspended. A contract whose client is not loaded, which is possible only in a preview, is left out: that client is denied. `expires`, `reason` and limits are not in the document (decided, Andreas, 2026-12-27).
- **Form.** The document is compact JSON for all types. The keys of every map are sorted byte by byte, lists keep their order, and numbers have the form of the resolved model (spec 002), with all digits and without an exponent. The document holds only printable ASCII: backspace, form feed, line feed, carriage return and tab are written as `\b`, `\f`, `\n`, `\r` and `\t`, every other character outside it as `\u` with four lower-case hex digits, above U+FFFF as a pair; `<`, `>` and `&` stay as they are (decided, Andreas, 2026-12-27).
- **`needs`** in the definition states what the policy receives (spec 001 leaves the values to this spec). Any other value, or one the type does not support, is `DEF_NEEDS` (decided, Andreas, 2026-12-23), as is what the text below the table names:

  | Value | Types | Gives |
  | --- | --- | --- |
  | `requestHeaders`, `requestBody`, `responseHeaders`, `responseBody` | `extProc`; `extAuthz` only the first two | parts of the message that Envoy sends to the service |
  | `contracts` | all three | contracts of the API with client, plan and status |
  | `credentialHashes` | `wasm`, only together with `contracts` | hashes of the client secrets; services in the pod receive no secrets (concept) |

  **`DEF_NEEDS`** is one finding per item of `needs`, at the item: a value that the table does not list for the type; `credentialHashes` without `contracts`; a part of a message in a direction that the definition does not have, e.g. `responseBody` with `directions: [request]`; `requestBody` or `responseBody` without the capability `reads-body` for that direction, where an entry with `when` does not count, because Envoy sends the body whatever the configuration says. An instance that runs in fewer directions than its definition is no finding: the part of the missing direction is not sent. A policy that checks the response and needs the headers of the request therefore has both directions. A repeated value is no finding, `needs: []` is the same as no `needs`, and with type `envoy` the field is `SCHEMA` (spec 001).

  An `extProc` definition lists `requestHeaders` if it has the direction `request` and `responseHeaders` if it has the direction `response`, because Envoy otherwise never calls the service for that direction, or only for messages with a body (tested). Missing headers are `DEF_NEEDS` at the key `needs`, without it at the key `implementation`, and are not reported while an entry of `needs` has a finding. The rule runs once per version of a definition, used or not, and does not judge types, items and directions that a `SCHEMA` finding leaves unknown (decided, Andreas, 2026-12-27).

- **Configuration per route.** A route with another configuration gets its own variant of the filter in its slot. The module or service always receives one complete, merged configuration and needs no logic for routes. This replaces the route metadata and `ExtProcPerRoute` of the concept.

| Part | `wasm` | `extProc` and `extAuthz` |
| --- | --- | --- |
| Document | plugin `configuration` as `StringValue` that holds the JSON | gRPC `initial_metadata`, key `x-spg-config`, at most 16 KiB (`RENDER_CONFIG_SIZE`) |
| Client identity | property `client_id` or `filter_state["wasm.client_id"]` | attributes, see `ext_proc` filter |
| Request, correlation and trace ID | request headers and property `request.id`, readable in the callback of the request headers and again in the log callback at the end, not while a body or the response is handled (tested) (decided, Andreas, 2026-12-27) | attributes, see `ext_proc` filter |
| Log | `proxy_log`, through `wasmpolicy` of the SDK (spec 019) | JSON lines on standard output, through the library |
| Data files | none, `x-type: file` is `DEF_ADAPTER_SCHEMA` | path `/etc/spg/files/<group-path>/@<digest>/<path>` in `config`, see Data files; none without `local`, where `x-type: file` is `DEF_ADAPTER_SCHEMA` |
| Rejection | local reply with status and the error code as body | `ImmediateResponse` with status, the code as body, `details: spg.<code>`; `ext_proc` optionally with the dynamic metadata `symplegate.detail` (see Error format) |
| Failure | always denies: `failure_policy: FAIL_RELOAD`; `wasm` has no `onFailure` (spec 001) | `onFailure: deny`: `failure_mode_allow: false`, `status_on_error: 503`; `allow`: `failure_mode_allow: true`, see What `onFailure` covers |

- **`StringValue`, not `Struct`:** contrary to the documentation, a `Struct` reaches the module as binary protobuf, not as JSON (tested with 1.36.2 and 1.40.2).
- **Wasm filter.** The adapter writes `envoy.filters.http.wasm` with a plugin `name` equal to the id of the instance, without `/request` or `/response`, because Envoy uses it in statistics and in front of log lines; `vm_id` equal to `implementation.digest`; `runtime: envoy.wasm.runtime.v8`; the module as `local.filename`; the document; `failure_policy: FAIL_RELOAD`; and `reload_config` (see Wasm VM). It sets no `root_id`, no VM `configuration`, no environment variables and no `allow_precompiled`. A module therefore has one plugin type and tells its instances apart by the document (decided, Andreas, 2026-12-27).
- **Path of a module.** The file is `/etc/envoy/generated/wasm/<definition name>-<64 hex characters of the digest>.wasm`; the part from `wasm/` on is the `path` in the manifest (spec 005). One path is one artifact. If several versions of a definition that the bundle uses have the same digest and name different images, the artifact names the image of the highest version (decided, Andreas, 2026-12-27).
- **Identity:** the policy that provides `client-identity` sets the Wasm properties `client_id` and `plan`. Envoy stores them as filter state `wasm.client_id` and `wasm.plan`, which later Wasm modules, `ext_proc`, `local_ratelimit` and the access log can read (all tested). The concept assumed dynamic metadata. The module that provides `client-identity` declares both properties as read-only when it starts (Envoy's function `declare_property` with `readonly: true`), because otherwise a later module can overwrite them. The first value then stays: setting one again fails, also from a module with another digest, and later policies, the limits and the access log keep the value (tested with 1.40.2). If one of them already has a value when the module runs, or cannot be set, it answers `503 policy_unavailable`, so no policy in front of it can choose the identity. Only a `wasm` policy can provide it; behind another one `spg.contract_rate_limit` rejects every request (decided, Andreas, 2026-12-27).
- **Wasm VM:** one per module digest and worker (`vm_id` = digest), shared by all instances. If the module crashes, every request that the VM is handling ends, also those of other APIs that use the module: with `503`, or cut off if the headers of the response were already sent. With `FAIL_RELOAD` a later request starts the module again, but not before the backoff since its last start has passed; until then every API that uses the module gets `503`. `reload_config.backoff.base_interval` is `0.100s`: with Envoy's default of one second, one crash every half second kept more than half of the requests of all these APIs at `503`, with 0.1 seconds one or two of 400 (tested with 1.40.2). A client that crashes the module faster than that still blocks it. With `FAIL_CLOSED` every API that uses the module stays blocked (tested) (decided, Andreas, 2026-12-27).
- **Directions of a module.** Envoy calls every callback that a module exports, also for the direction in which the instance does not run. A module therefore acts only in the directions of `context.directions`; the helper, `wasmpolicy` of the SDK (spec 019), does this. The helper also keeps the request, correlation and trace ID from the callback of the request headers for lines that are written later. The two parts of a split policy are two plugins and share nothing but the VM. If a filter answers a request itself, the Wasm policies behind it in the filter list see neither the request nor the answer, those in front of it see the answer. Envoy still calls the log callback of all of them, so the helper writes a line only for a request that the policy has handled (tested) (decided, Andreas, 2026-12-27).
- **A module starts with every document** that its `configSchema` allows, also with an empty list in `secretHashes`, which the agent writes for a missing value (spec 005): then only this client is denied. A module that refuses its document makes Envoy reject the route file, and the previous one stays active for the whole group (tested) (decided, Andreas, 2026-12-27).
- **Size.** The document of a Wasm policy has no limit; `RENDER_CONFIG_SIZE` applies to `extProc` only. 500 contracts with hashes need about 82 KB in the bundle and 93 KB after the agent has filled in one hash each, once per route variant. A gateway with 100 such APIs has a route file of 13.5 MB with two hashes each, which Envoy accepts. A changed contract starts only the instances of its API again, but Envoy reads the module again for every Wasm filter of the route file: 200 filters with a module of 5 MB took 3 seconds, in which requests go on and the admin interface does not answer (tested with 1.40.2). Modules should therefore be small, and a group with very many Wasm policies is better divided (decided, Andreas, 2026-12-27).
- **`ext_proc` filter:** `processing_mode` follows from `needs` and from the directions in which the filter acts. The header mode of such a direction is `SEND`, that of the other one `SKIP`; both are always written, because Envoy's default is `SEND`. With a body, the mode of the body is `FULL_DUPLEX_STREAMED` and that of the trailers `SEND` (see Request bodies and Response bodies); otherwise neither is written, and Envoy sends no body and no trailers. `message_timeout` is `timeout`; it bounds the answers of policies without a body, and policies with a body enforce `context.timeoutMs` themselves, also for a message that has none (tested). `status_on_error` is `503` and `route_cache_action` `RETAIN`, and a `mode_override` of the service is ignored, so a policy can neither move a request to another route nor ask for more than `needs` states (tested). The attributes are `xds.route_name`, `request.id`, `request.headers['x-correlation-id']`, `request.headers['traceparent']`, `filter_state['wasm.client_id']` and `filter_state['wasm.plan']`. They are sent as `request_attributes` if the filter acts on requests and as `response_attributes` if it acts on responses, for both directions twice, because a policy may identify the client in between (tested). Only a filter with `can-reject` may set the metadata `symplegate`. A policy that is split has two filters, each with a stream and a document of its own (decided, Andreas, 2026-12-27).
- **`x-spg-config`** is this document. Envoy reads metadata as a format string, so every `%` is doubled. This is not a detail: `%CEL(…)%` in a configuration would end the Envoy process at the first request, and `--mode validate` accepts it (tested) (decided, Andreas, 2026-12-27).
- **`RENDER_CONFIG_SIZE`:** the value has at most 16384 bytes, counted as it stands in Envoy's configuration, i.e. after both steps; Envoy refuses a longer one (tested). The rule runs per gateway, environment, bundle and slice for every route chain, like `GATEWAY_SERVICE_MISSING`, because gateway, log level and contracts are part of the document. It points to the `ref` or `policy` of the first entry of the instance, with the key `apis` of the gateway and the key of the API as further places, and there is one finding per gateway, definition and place. The message does not state the size, which can differ between routes. If a contract makes the document too long, the finding still points to the policy of the API, so a run without a scope or with the group of the API reports it, and one with only the file of the contract (`-f`, `--changed-files`) does not. A chain with `RENDER_ORDER`, with two instances of the filter `cors`, or with a policy whose adapter is not known because of a finding on its definition (`DEF_ADAPTER_UNKNOWN`, `DEF_ADAPTER_SCHEMA`, `RENDER_CREDENTIAL_TARGET`), is not judged (decided, Andreas, 2026-12-27; two instances of `cors`: proposal).
- **Data files.** In `config` every value marked `x-type: file` is replaced by the absolute path on the gateway, `/etc/spg/files/<group-path>/@<digest>/<path>`, with the group of the API, whoever wrote the entry. Two groups that use the same document each have a copy. The files that belong to a document are those that the resource with the path may follow (spec 001, Files), whatever other resources name the same document (decided, Andreas, 2026-12-27).
- **Declared capabilities are enforced for `extProc`** (tested), as far as Envoy can. The capabilities that the instance has with its configuration count (spec 002), for a filter those of the directions in which it acts (decided, Andreas, 2026-12-27):
  - Without `can-reject` the filter gets `disable_immediate_response: true`. A rejection of its service is a failure of the policy, i.e. `503 policy_unavailable`, or with `onFailure: allow` what the row Failure states. This includes the library's own answers such as `request_too_large` and `policy_overloaded`. It covers the message `ImmediateResponse` only. With `StreamedImmediateResponse` a service can answer a request itself without the capability as well: the client gets this answer as it is, without the error format and without a SOAP fault, the backend is not called, and no setting of the filter prevents it (tested). The library therefore offers no way to send this message, and the review of a definition has to ask for it if the service does not use the library.
  - Without `modifies-headers` it gets `mutation_rules: { disallow_all: true }`, with `can-reject` also `allow_expression` for the one name `retry-after`, because the rules apply to the headers of a rejection as well and `policy_overloaded` would lose its `Retry-After` (tested). The service can then set `retry-after` on messages that it lets pass as well (tested).
  - With `modifies-headers` it gets `disallow_system: true` and a `disallow_expression` with the names that `header_mutation` refuses in requests, in both directions: `connection`, `content-length`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `transfer-encoding`, `upgrade`, `x-forwarded-host` and `x-request-id`. Envoy itself refuses `host` and `x-envoy-…`. Its defaults would let a service change the path behind the choice of the route, the status and the request ID (tested).
  - A change that is not allowed is left out, and the request goes on.
  - A filter has one set of rules. While it acts in both directions, a capability that the definition states for one direction therefore holds in both.
- **`Content-Length` stays for unchanged bodies.** In the mode `FULL_DUPLEX_STREAMED` Envoy removes `content-length`, and the backend receives the body chunked. A definition with `requestBody` or `responseBody` but without the capability `modifies-body` gets `allow_content_length_header: true`. Envoy then keeps the header as received, and the service does not return it (tested). With `modifies-body` the field stays off, and the body is sent chunked. `modifies-body` itself cannot be enforced: a service can always return other bytes, and with a kept `Content-Length` a longer body would become the start of the next request to the backend (tested). The library therefore offers no way to change a body without this capability, and the review of a definition has to ask for it if the service does not use the library (decided, Andreas, 2026-12-27).
- **What `onFailure: allow` covers.** Envoy lets a message pass if the service cannot be reached or fails, as long as nothing of a body that the policy reads has arrived. After that it answers `503 policy_unavailable`, because the body is already on its way to the service. This holds behind a size limit policy for every message with a body, and also for the response to a request whose body the policy has read (tested). An answer whose changes to the headers Envoy refuses, because a name or value is invalid or because they are too many or too large, always gives `503 policy_unavailable`, also for a message without a body and also if the policy lacks `modifies-headers` (tested). A client that sends its body later than its headers can therefore pass unchecked while the service is down; a policy that must always run needs `deny`. For a message with a body, `onFailure` reliably decides only what the service does itself, i.e. when `timeout` passes or it cannot check (decided, Andreas, 2026-12-27).
- **What `onFailure: deny` does not cover.** If a service ends its stream with the status OK before its last answer, Envoy goes on without it, and no setting of the filter prevents this. A message without a body passes. Of a body that the policy reads, everything that the service has not returned is lost: with `modifies-body` the backend or the client gets a complete message with a shorter or empty body, without it the message keeps its `Content-Length` and hangs, a request until a timeout of the route, a response also longer than `idleTimeout`. An answer to a request that consists only of `request_trailers` has the same effect if the policy has `requestBody` (all tested). A service must therefore end a stream before its last answer only with an error status, otherwise keep it open until Envoy closes it, and never answer the trailers before the headers and the body. The `ext_proc` library does this for every return of a policy, also after a panic. Its unit tests check it, and so does the log test, which sends no trailers. The line `policy_failed` shows the case with the gRPC status 10 if a call was waiting; between the answer for the request and that for the response nothing shows it (tested) (decided, Andreas, 2026-12-27).
- **Status texts.** Envoy writes the text of a gRPC error to its own log. A service never puts a value of the request into it (decided, Andreas, 2026-12-27).
- **Declared capabilities are not enforced for `wasm`** (decided, Andreas, 2026-12-23, after a test with 1.40.2 and a Go module). Envoy can limit a Wasm VM to a list of ABI functions and callbacks, `vm_config.capability_restriction_config`; the same field on the plugin is deprecated (documented, [wasm.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/wasm/v3/wasm.proto)). Tested: the list works, and an empty list allows everything. A missing entry, however, fails in three different ways. A blocked host function only writes an error to Envoy's log and the module goes on: without `proxy_set_property` the request passed with `200` and without client identity. A callback that is not listed is never called, without any message: without `proxy_on_request_headers` unknown and suspended clients reached the backend. Without `proxy_send_local_response` the module could not reject, and the request ended with `504` after the idle timeout. A Go module also imports 16 WASI functions; with only eight of the documented ones allowed it failed at start-up on `fd_fdstat_get`, `fd_prestat_get` and `poll_oneoff`, the last two of which the documentation does not list, and Envoy exited (static test configuration). The list belongs to the VM and names ABI functions, not Symplegate capabilities, so the renderer would have to keep a mapping per proxy-wasm SDK and Envoy version, and a mistake in it turns a policy off silently. The renderer therefore sets no restriction. The capabilities of a Wasm module are checked by review and by the test harness (E-10).
- **Services in the pod:** `service---<name>` is a `STATIC` cluster with the socket `/var/run/spg/proc/<name>.sock` as its only address, HTTP/2 without further options and a connect timeout of 5 s. Like the hairpin clusters it limits nothing: with Envoy's default of 1024 requests at the same time, the next one would get `503` (tested). Definitions with the same service share the cluster; `DEF_SERVICE_IMAGE_CONFLICT` makes sure that they mean the same container. It is in `cds.yaml` only if a policy of the slice uses it. The name is never shortened, because a service name has at most 63 characters (decided, Andreas, 2026-12-27).
- **External services.** An `extProc` definition without `local` is an external service: the platform runs it outside the pods of the gateways ([spec 019](../019-external-policies/spec.md), A service of its own). `Environment.spec.services.<name>.url` gives its address (decided, Andreas, 2026-12-23), and `<name>` is the `service` of the definition.
  - **Cluster.** `service---<name>---<12 hex>` is built like the cluster of an upstream (see Clusters): `STRICT_DNS` or `STATIC`, connect timeout 5 s, and with `https` the check of the certificate against `tls.ca` or the CA bundle of the image and against the host. It speaks HTTP/2, limits nothing, like the cluster of a service in the pod, and gives up a dead connection as spec 019 states.
  - **`authority`.** The `envoy_grpc` of the filter names the host as the `Host` header for an upstream does (see Host and port). Without it Envoy would send the name of the cluster (tested).
  - **`tls.clientCertificate`** becomes a reference to `sds/<cluster>.yaml`, like that of an upstream. The secret belongs to the service and not to an API, so a bundle has one for each service.
  - **Files.** A service outside the pod cannot read `/etc/spg/files/`, so a mark `x-type: file` is `DEF_ADAPTER_SCHEMA`.
  - **No address.** `RENDER_SERVICE_ADDRESS` reports a use of such a policy in an environment whose `services` has no entry for it. It depends on the environment and not on a gateway, so it runs like `RENDER_ORDER`: per API, environment and slice, also for an API that no gateway serves. It points to the `ref` or `policy` of the first entry of the instance, with the key of the API as further place. A definition that nobody uses has no finding (decided, Andreas, 2026-12-27). While a `SCHEMA` finding leaves `services` or the entry unknown, nothing is reported.
- **`extAuthz`** has no adapter yet (V1). A definition of this type is `DEF_ADAPTER_UNKNOWN` at the value of `type`, also if nothing uses it. It then has no `DEF_NEEDS`, no `DEF_ADAPTER_SCHEMA`, no `RENDER_CREDENTIAL_TARGET` and no `RENDER_SERVICE_ADDRESS`. An `extProc` policy with `needs: [requestHeaders]` and `can-reject` does the same job (decided, Andreas, 2026-12-27).

## Logging of custom policies

**Ground rule for every custom policy** (E-14; decided, Andreas, 2026-12-23): it logs who it is, for which request it ran, whether it could be applied, what it decided and why, and if it could not be applied, what the error was. This holds for `wasm`, `extProc` and `extAuthz`, for the standard catalog and for policies of the organization. A policy that does not do this is not finished. The format and the rest of this section are proposals, except where they say decided.

A policy on the SDK writes no line itself. It hands result and reason to the helper code (the packages `extproc` and `wasmpolicy`, spec 019), which adds everything else. A policy without the SDK writes the same lines by its own code (spec 019, The contract is the only requirement).

```json
{ "time": "2026-12-23T15:05:11.482Z", "level": "warning", "event": "policy", "result": "rejected",
  "message": "body /amount/currency: enum",
  "gateway": "main", "environment": "prod", "group": "billing", "api": "billing:invoices",
  "route": "billing:invoices POST /invoices", "direction": "request",
  "policy": "spg-oas-validation", "version": "1.0.0", "id": "spg-oas-validation", "type": "extProc", "runtime": "spg-oas-validation-1-0-0",
  "clientId": "orders-app", "plan": "gold",
  "requestId": "1e639755-…", "correlationId": "order-4711", "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "code": "request_invalid", "status": 400, "durationMs": 3.1,
  "data": { "document": "1.4.2", "violations": [ { "in": "body", "at": "/amount/currency", "rule": "enum" } ] } }
```

| Fields | Source |
| --- | --- |
| `gateway`, `environment`, `group`, `api`, `policy`, `version`, `id` | `context` |
| `type`, `runtime` | helper; the service name, or the digest of the module |
| `route`, `requestId` | Envoy's attributes `xds.route_name` and `request.id`. The request ID is generated by the gateway (O-04) and is the same in the error answer, the access log and the request to the backend |
| `correlationId` | header `x-correlation-id` of the client, if it has at most 128 characters from `A-Z a-z 0-9 . _ : -`; otherwise the request ID |
| `traceId` | the 32 hexadecimal digits of the trace ID in the header `traceparent` ([W3C Trace Context](https://www.w3.org/TR/trace-context/)), if the header has the form `<2>-<32>-<16>-<2>` of lower-case hexadecimal digits, possibly with more behind a further `-`, the version is not `ff` and the trace ID is not zero; otherwise the field is missing. Once Envoy takes part in tracing (O-06, V1), every request has one (decided, Andreas, 2026-12-27) |
| `clientId`, `plan` | filter state, if a policy before it has identified the client |
| `result`, `code`, `status`, `message`, `data` | the policy. `code` and `status` are its answer to the client, so a failure that lets the message pass has neither. A `reported` line has the code that the rejection would have had, without a status (decided, Andreas, 2026-12-27). `data` holds what is specific to it; its page in the catalog describes the fields |

**One line per request, policy instance and direction in which it acts**, written when the policy is done, plus lines for its life cycle (`started`, `config_loaded`, `config_failed`, `document_loaded`, `document_failed`, `certificates_loaded`, `certificates_failed`, `handshake_failed`, `stopped`):

| Level | Used for | `result` |
| --- | --- | --- |
| `error` | the policy could not be applied: invalid configuration, missing document, timeout, unreachable dependency, internal error. `message` names the cause, `effect` says whether the request was `denied` or `passed` | `failed` |
| `warning` | the policy was applied and needs attention: request rejected, violation in `report` mode, request passed unchecked | `rejected`, `reported`, `unchecked` |
| `info` | the policy was applied without objection; life cycle of a service | `passed` |
| `debug` | the steps in between, e.g. operation found, contract found, sizes, time per step; `config_loaded` | – |

- **The reason belongs to the line** (decided, same date). `message` and `data` say what was checked against what and which rule decided: the operation and the version of the document, the contract and its status, the limit. "Rejected" alone is not enough.
- **No content of the message** at any level (decided, Andreas, 2026-12-23): no header, no query, no body, no credential, no hash (S-06). Rules and places are named, values are not. Only a policy whose purpose is to log messages (O-02) writes values; it declares `logs-headers` or `logs-body`, so that the platform can forbid it, e.g. in prod.
- **No capability needed.** This log is the same for all and cannot be forbidden. `logs-metadata` stays for policies whose purpose is logging, such as `spg-access-log`.
- **Level** (decided, Andreas, 2026-12-23): the `Gateway` sets it, `info` by default, and per policy if needed. A `GatewayOverride` (spec 011) can set another one per environment or bundle. The renderer writes it to `context.logLevel`, so a change is a route change without a restart. The level of an instance is `logging.policies.<name of its definition>`, otherwise `logging.level`, otherwise `info`, each from the `Gateway` as merged for the environment and the bundle (spec 011). `context.logLevel` is always written, also if it is `info`. The key is the name of the definition without a version and not the id of the instance. The line `policy_failed` does not depend on the level. A change loads the policies of the group's route file again, so its rate limit counters start anew, as with every change of that file. Wrong keys are findings of spec 011; this spec adds none (decided, Andreas, 2026-12-27).

  ```yaml
  spec:
    logging:
      level: info
      policies: { spg-wsdl-validation: debug }
  ```

  With `info`, the number of lines is requests times custom policies, where a policy that acts in both directions counts twice: 1,000 requests per second with three of them give 3,000 lines and about 2 MB per second (assessed). A gateway with much traffic sets `warning`; metrics then still count the passed requests.
- **Logging never holds a request.** Services write through a bounded buffer; if it is full, lines are dropped and counted.
- **Lines of a service:** a service writes `started` and `stopped` at `info`, `document_failed` at `error`, and `document_loaded` at `info`, or at `warning` for the memory warning of spec 010. One that reads certificates for an address also writes `certificates_loaded` at `info`, `certificates_failed` at `error` and `handshake_failed` at `warning` (spec 019, A service of its own on the library). A service writes all these lines whatever the level of the instances, and the log test does not compare their level (decided, Andreas, 2026-12-27). They belong to the service, not to an instance: `started` comes before any configuration, and documents are mostly loaded before the first request. Their number grows with documents, and by one a minute while the certificates are bad and one while callers are refused, not with requests. A field without a value is left out, so they have no fields of an instance. `config_loaded` and `config_failed` belong to an instance and follow its level.

### If a policy cannot run at all

A crashed module or an unreachable service writes nothing. Envoy therefore writes a line for it, always and independent of `spg.access_log`:

```json
{ "time": "2026-12-23T15:05:12.107Z", "level": "error", "event": "policy_failed", "gateway": "main", "environment": "prod",
  "group": "billing", "api": "billing:invoices", "route": "billing:invoices POST /invoices", "status": 503,
  "requestId": "a8e77102-…", "traceId": "4bf92f3577b34da6a3ce929d0e0e4736", "policies": { "slot-01": "spg-client-contract@1.3.0", "slot-04": "spg-oas-validation@1.0.0" },
  "details": "ext_proc_error_gRPC_error_14", "failedOpen": { "slot-04": "0" },
  "calls": { "slot-04": "rh:234:14,bs:0,br:0,os:0,ds:service---spg-oas-validation-1-0-0" } }
```

- It is one more entry in the access log of every group's HCM. Its condition is the same for all routes and changes only with the number of slots. It holds if the response code details are one of row 2 of the error table that belong to a custom policy, or if the filter state of a slot shows a failed call: `failed_open` is 1, or one of `request_header_call_status`, `request_body_last_call_status`, `response_header_call_status` and `response_body_last_call_status` is above 0. The condition names every slot of the listener, each behind `'slot-NN' in filter_state`, because Envoy refuses loops in an expression. Envoy also refuses an expression of more than 100,000 characters, so with more than 127 slots the condition is several expressions, one of which has to hold. Ordinary rejections, a panic that the helper caught and all other requests give no line (tested) (decided, Andreas, 2026-12-27).
- `failed_open` alone is not enough: a service that fails on the response side with `onFailure: allow` leaves it at 0, and only the status of the call shows it (tested). The call statuses alone are not enough either: if a service fails between its answer for the request and that for the response, they stay 0 (tested). The filter state is stored under the name of the filter, so an `ext_proc` filter is named like its slot, not like the policy (decided, Andreas, 2026-12-27).
- Three failures give no such line (tested). Envoy sees none of the first two: a service that hangs while it reads a body, which has to end the request itself after `context.timeoutMs`, and a service for both directions that ends its stream with the status OK between its two answers while no call is waiting; if the response already waits for it, the line has the gRPC status 10. The third is a failure that only the response code details show, i.e. a crash of a Wasm module or a service that fails with `deny` between two calls, if afterwards another policy rejects the `503` as a response, or the client leaves while such a policy holds it: Envoy keeps only the details of the later event (decided, Andreas, 2026-12-27).
- If a chain has several Wasm policies, the line does not say which one failed. At the level `info` the others show it: those before it have a line `passed` with the same `requestId`, the one that failed has none (decided, Andreas, 2026-12-27).
- The route metadata `symplegate.policies` maps every slot of the route's chain that holds a custom policy (`wasm`, `extProc`, `extAuthz`) to `<definition>@<version>`, so the line names them. It holds the whole chain of the route, also the slots that the route takes from its virtual host, and both slots of an instance that is split. Built-in filters are not listed, because they give no such line. A preflight route and the route for empty segments have the map of the route they are made from. Without a custom policy the key is missing (decided, Andreas, 2026-12-27).
- A field without a value is left out (decided, Andreas, 2026-12-27).
- `traceId` is the 32 hexadecimal digits behind the version in `traceparent`, never the header itself, because a client can write anything into it. Envoy cannot check the rest of the header here, so this line can have an ID where the lines of the policies leave it out (decided, Andreas, 2026-12-27).
- `details` ends before the first `{`. What follows is text of the service or of the connection; it has no limit and can contain values of the request (tested) (decided, Andreas, 2026-12-27).
- `calls` holds the summary that Envoy keeps for every slot with an `ext_proc` filter: for the headers of the request (`rh`) and of the response (`sh`) the duration of the call in microseconds and its gRPC status; for a body (`rb`, `sb`) the number of calls, their total duration and the status of the last one; the bytes sent to the service and received from it (`bs`, `br`); the status before the first call (`os`); and the cluster (`ds`), which is empty as long as the service was not called. `failedOpen` is `1` for a slot whose service failed and let the message pass. A slot with a status other than 0 or with `failedOpen` `1` failed. If neither shows one, the service failed with `deny` between two calls, and `details` holds the cause (decided, Andreas, 2026-12-27).
- A configuration that Envoy rejects and a missing service are reported by the agent before any request is affected (`AGENT_ENVOY_REJECTED`, `AGENT_SERVICE_MISSING`, spec 004).
- Built-in Envoy filters, e.g. `jwt_authn`, are no custom policies and write no lines. Their decisions are in the access log, as response code details.

### Wasm

- Lines go to Envoy's log on standard error, as `wasm log <plugin> <vm>: {…}` behind Envoy's own prefix (tested). A log collector takes the JSON from the first `{`. Lines from the start of an instance have only the VM in front, `wasm log <vm>: {…}`; the JSON names the policy (tested). Lines of a module that are not JSON come from the Go runtime after a crash. A collector keeps them away from general access, because they can contain a value of the request (decided, Andreas, 2026-12-27).
- Envoy drops messages below its own level, `info` by default. The helper therefore writes `debug` lines with Envoy's level `info`; the field `level` is what counts (tested that a message passes regardless of its content).
- **Crashes:** the Go runtime writes a crash as dozens of single lines, including the text of the error, which can contain values of the request (tested). The helper catches it, writes one `failed` line with the type of the error, e.g. `internal error: runtime.boundsError`, never with its text, and answers `503 policy_unavailable` (tested). A crash while the configuration is read gives `config_failed` in the same form. `data` that cannot be encoded, also because its type panics, is left out of the line; `message` then names the type of the error, and the verdict stays. What cannot be caught, i.e. lack of memory, a stack overflow, a deadlock and a panic in another goroutine, gives the line of Envoy above, and Go writes its own text before it; for what happens to other requests see Wasm VM. A Wasm policy therefore starts no goroutine. It never calls `os.Exit` or `log.Fatal` either: Envoy ignores the call, and the request goes on unchecked (tested). The review of a module checks both (decided, Andreas, 2026-12-27).
- **One line per direction.** The policy returns a verdict; only the helper writes the line and sends the answer. If it answers itself, its work on this request is done: the answer passes the response callback of the same filter, and the helper ignores it (tested). If the instance is split into two filters and the one for responses stands in front, that one handles the answer like every other response and writes its own line (tested) (decided, Andreas, 2026-12-27).
- **Rejections** need a status from 400 to 599 and a code of the form `[a-z][a-z0-9_]{0,63}`. Any other rejection, and a verdict without a result, is `failed` and answers `503 policy_unavailable`. A failure itself has this answer, or `503 policy_overloaded` (decided, Andreas, 2026-12-27).
- **Life cycle:** `config_loaded` at `debug`, because Envoy starts an instance once per worker and twice more for every load, and `config_failed` at `error`; Envoy then rejects the route file, and the previous one stays active. `started`, `document_loaded`, `document_failed`, `certificates_loaded`, `certificates_failed`, `handshake_failed` and `stopped` belong to services. An instance whose `context.directions` is empty, or contains a direction that the module does not know or has no handler for, is refused with `config_failed`. Otherwise the policy would not run and nothing would say so (tested) (decided, Andreas, 2026-12-27).
- Lines at `debug` that a policy writes in between have the event `policy_step` (decided, Andreas, 2026-12-27).

### How the rule is enforced

- **Helper code** writes the lines; a policy built on it cannot leave out the fixed fields. A rendered document differs from what a policy reads only in its placeholders, which the agent replaces. A policy ignores fields of the document that it does not know, because modules and `spg` have releases of their own (decided, Andreas, 2026-12-27).
- **Test:** `policylog/logtest` of the SDK (spec 019) is the one test for all custom policies. It gets the cases of a policy and a function that sends a request to it. It runs every case at all four levels, compares number of lines, fields, levels, code and answer, refuses unknown fields and events, demands a case for every result that the test of the policy names, and searches the output for the marker. It does not compare the level of the lines of a service. A sender behaves like the gateway where the emulator does not: before the response it takes away the request's headers and IDs, because Envoy no longer has them then, and it refuses a case that it cannot send, e.g. one with a body for a Wasm policy. This spec adds the sender for Wasm policies, which uses the emulator of the proxy-wasm SDK (`wasmpolicy/policytest`). Spec 010 adds the one for the `ext_proc` library (`extproc/proctest`), together with the buffer, the counter of dropped lines, the metrics and the life cycle of the services. Policies of the standard catalog are released only with this test; the test harness with fuzzing (E-10) stays V1 (decided, Andreas, 2026-12-27).
- `spg` cannot see from an image or module whether it logs (assessed). For policies of an organization, the review of the `PolicyDefinition` has to ask for the test.

## Contracts

- **Who may call:** the `spg-client-contract` module gets all contracts of the API with their hashes. It reads the client ID from the header `config.idHeader`, `x-client-id` by default, and the secret from `x-client-secret`; if both are missing, it reads HTTP Basic. Missing credentials, a wrong secret, or more than one value for the ID or the secret give `401 invalid_client`. An ID without a contract gives `403 no_contract`, because the module does not know the clients of other APIs. The secret is checked before the state of the contract, so only the client itself learns of `403 contract_suspended`. The module removes the header from which it read the secret. If it reads the two headers, `authorization` stays as it is, because it may be for the backend. Envoy joins repeated lines of some headers that it knows, e.g. `authorization`, with a comma before a policy sees them, so they count as one value (tested); `idHeader` should name a header of its own (decided, Andreas, 2026-12-27).
- **How often:** `spg.contract_rate_limit` generates one `local_ratelimit` filter. It reads the plan and the client of a request with two actions `envoy.rate_limit_descriptors.expr`, `filter_state['wasm.plan']` and `filter_state['wasm.client_id']`. Every plan has one bucket definition with the client left open, so Envoy keeps a separate counter for every client. A contract with at least one key in `overrides`, also a suspended one, has a bucket definition of its own, which counts instead of that of the plan. The buckets are computed as for `local_ratelimit`: for a plan from its `rateLimit` with the defaults of the `configSchema`, for a contract from its effective rate limit (spec 002); a `burst` of the plan stays, unless the `overrides` set it. The plans stand first, sorted by name, then the contracts in the order of the resolved model. Names of plans and client IDs are written as they are, also with `%` (all tested) (decided, Andreas, 2026-12-27).
- A new contract without `overrides` therefore does not change this filter, as long as the API has at most 512 contracts. The counters of the group start again all the same, because its route file changes (see Limits and counters) (decided, Andreas, 2026-12-27).
- **Fail closed:** a request without a client or a plan, or with a plan that the API does not have, falls into the default bucket. It never holds a token (`max_tokens: 0`, `fill_interval: 1s`), so the answer is always `429 rate_limited`, without `retry-after`. `always_consume_default_token_bucket` is `false`; otherwise every other request would need a token of this bucket as well (all tested). `RESOLVE_DEPENDENCY` (spec 002) normally prevents this case (decided, Andreas, 2026-12-27).
- `max_dynamic_descriptors` is 1024, or twice the number of contracts in the slice if that is more. Envoy keeps this many clients per plan. If there were more, it would forget the one that was idle longest, and this client would start with a full bucket (tested) (decided, Andreas, 2026-12-27).
- A `429` has the header `retry-after` with the seconds until the next token of the bucket that rejected the request, rounded up, at least 1 (`enable_retry_after_header: true`, tested). There are no `x-ratelimit-*` headers (decided, Andreas, 2026-12-27).
- **Without plans** the filter has only the default bucket and rejects every request. This is no finding: such an API has no contracts, so `spg-client-contract` has already answered `403 no_contract`. The same happens if no policy in front of it provides the client, also if its definition lacks `requires: [client-identity]` and `RESOLVE_DEPENDENCY` therefore says nothing (tested). A route without this policy has no limit per client, also if its API has plans. `spg` warns about it with `RESOLVE_PLANS_UNENFORCED`, unless the route drops the policy or an exemption removes it (spec 002; decided, Andreas, 2026-12-31). A platform that wants every plan enforced requires the policy with a binding (decided, Andreas, 2026-12-27).

## Clusters

| Name | For |
| --- | --- |
| `hcm---<group>` | hairpin to a group's listener |
| `upstream---<group>---<api>` | upstream of an API |
| `service---<name>` | `ext_proc` service in the pod |
| `service---<name>---<12 hex>` | `ext_proc` service outside the pod, see External services; the hash covers what makes the cluster |
| `remote---<host>---<12 hex>` | host that a policy fetches from, e.g. JWKS; the dots of the host become `-`, because names allow only `a-z`, `0-9` and `-` (spec 005), and the hash covers scheme, host and port, see Remote hosts |

- **Stable names.** A changed upstream changes the content of its cluster, never the name, so routes never point to a removed cluster (requirement of spec 004). A changed address of an external service makes a new cluster: Envoy ends the calls of a filter that are open on a cluster whose content changes (tested; spec 019). Two APIs with the same upstream have two clusters.
- **Host names** use `STRICT_DNS` with `dns_lookup_family: V4_PREFERRED`, IP addresses `STATIC`. Connect timeout 5 s, also for the hairpin clusters. Refresh rate and load balancing are Envoy's defaults. Envoy's own default would ask for IPv6 first, which fails in a cluster whose DNS answers with IPv6 addresses that cannot be reached (decided, Andreas, 2026-12-26).
- **Host and port** (decided, Andreas, 2026-12-26). The host of `upstream` is used in lower case, an IP address in its short standard form, an IPv4 address in IPv6 form (`::ffff:10.0.0.1`) as the IPv4 address, because Envoy cannot connect to the other form (tested). The cluster address always has the port, `80` or `443` if the URL states none. The `Host` header that `rewrite` sets is the host, plus `:<port>` if the URL states a port other than the default of its scheme; an IPv6 address stands in brackets there. SNI and the certificate check use the host without a port.
- **`https`** always checks the server certificate against the CA bundle of the Envoy image (`/etc/ssl/certs/ca-certificates.crt`) and against the host: for a name with `match_typed_subject_alt_names` of type `DNS` and the exact host, which is also sent as SNI, for an IP address with type `IP_ADDRESS` and without SNI. TLS 1.2 and 1.3 are allowed: every cluster with `https` has `tls_maximum_protocol_version: TLSv1_3`, because Envoy's own maximum towards a backend is 1.2, and a backend that takes only 1.3 would answer `503` (tested). The certificate of the backend may have an RSA or P-256 key or, over TLS 1.3, a P-384 key; with a P-521 key the API answers `503` (tested). Cipher suites and ALPN are Envoy's defaults; `spg` speaks HTTP/1.1 to the backend (decided, Andreas, 2026-12-27).
- **Remote hosts.** Scheme, host and port of the URL are normalized like those of an `upstream`; path and query stay as written, and a missing path is `/`. The name is `remote---<host>---<hash>`: in the host every `.` and `:` becomes `-`, and the brackets of an IPv6 address are left out. The hash is the first 12 hexadecimal characters of the SHA-256 of `<scheme>://<host>:<port>`, always with the port. The cluster is built like an upstream: `STRICT_DNS` or `STATIC`, connect timeout 5 s, and for `https` the CA bundle of the image and the check of the host. Two policies with the same scheme, host and port share one cluster. A CA of its own for such a host is not possible yet; it would become part of the hash (decided, Andreas, 2026-12-27).
- **`upstreamTls.ca` (S-07)** replaces the CA bundle of the image and is embedded as `trusted_ca.inline_string`: the certificates of the file in their order, each as a PEM block written by `spg`, without the text between them. Only these certificates are then trusted, not the public ones; an intermediate CA or the certificate of the backend itself works as well (tested). The check of the host and SNI stay the same, also with `hostHeader: preserve`. Every API carries its own copy in every slice that changes `cds.yaml`, so the file should name the CA of the backend and not a whole bundle of public ones; for the size of a bundle see `BUNDLE_SIZE` (spec 005) (decided, Andreas, 2026-12-27).
- **`upstreamTls.clientCertificate` (S-07)** becomes a reference to `sds/upstream---<group>---<api>.yaml`, whose certificate and key are placeholders with the formats `pem-certificate` and `pem-private-key` (tested with a backend that requires a client certificate). The file holds one secret with the name of the cluster. The cluster names it in `tls_certificate_sds_secret_configs` with `path_config_source` and without `watched_directory`, because the agent renames a finished file over the old one (spec 004). Every API has its own secret, also if two APIs name the same credential. In the ids, `<group>` is the path of the group with `/`, e.g. `upstream/sales/orders/orders-api/certificate`; this is unique, because the name of an API holds no `/`. Both entries of the manifest carry the `path` and `version` of `clientCertificate` (decided, Andreas, 2026-12-27).
- **Everything else of a cluster is fixed:** there is no field for circuit breakers, outlier detection, keepalive, the age of a connection or HTTP/2 towards a backend. T-06 will add the first two (V1). Envoy therefore keeps a connection to a backend for as long as it is used, also to an instance that Kubernetes has removed; [spec 021](../021-backend-connections/spec.md) says what callers see then and proposes the adapter `spg.upstream`, which limits the age (T-12). [Spec 020](../020-envoy-settings/spec.md) proposes fragments for the clusters of the APIs (V1); the address and the TLS settings stay with `upstream` and `upstreamTls`.

## API lifecycle

The headers of spec 008 (`Deprecation`, `Sunset`, `Link`) are set with `response_headers_to_add` at the API's virtual host **on the public listener**. They appear on every answer for which Envoy found the API by its host: answers of the backend with any status, of policies, redirects, preflight answers, `503 upstream_unavailable`, SOAP faults and `410`. They are missing where Envoy answers before it looks for the API, e.g. `400` for `%2F` in the path, `431` for headers that are too large and `503 gateway_overloaded`, and on `404 unknown_host`. For an API that is gone they are also missing on the `403 gateway_error` for a request that asks to switch the protocol, e.g. to WebSocket. Scripts in a browser see them only if `exposeHeaders` of `spg-cors` names them; `spg` does not add them there (tested, except for the browser; decided, Andreas, 2026-12-27).

An API with `gone: true` has no virtual host in its group. Its public virtual host answers `410` with the code `api_sunset` through a `direct_response`, with the same headers. No policy runs and no backend is contacted (tested). The model still contains the chain of the API's default route (spec 002), which decides only about the format of the answer (see SOAP faults). It has no cluster for its upstream and no SDS file either, and none of its policies adds a cluster, module, service, file or credential to this slice. If it was the last API of its group, the group has no listener, no hairpin cluster and no route file. The only route of its public virtual host matches the prefix `/` and has the metadata for SOAP faults if the default route has `spg-soap-fault` (decided, Andreas, 2026-12-27).

## Error format

Every answer the gateway creates itself has the same form (O-08), as `application/problem+json` with `status`, `code` and `requestId`:

```json
{ "status": 401, "code": "token_invalid", "requestId": "ce6c8e6f-2ae8-44fb-ace2-f54a3fa7f125" }
```

`local_reply_config` in both HCMs maps Envoy's `response_code_details` to codes. The table is fixed in `spg`, so it changes `lds.yaml` only with a new `spg` version. The answers:

| Code | Status | Cause |
| --- | --- | --- |
| `token_invalid` | 401 | `jwt_authn` |
| `access_denied` | 403 | `rbac` |
| `rate_limited` | 429 | `local_ratelimit` |
| `request_too_large` | 413 | `buffer`, or a policy that reads the body, above `context.maxRequestBytes` |
| `policy_unavailable` | 503 | Wasm failure, `ext_proc` or `ext_authz` not reachable, JWKS not reachable (Envoy alone would answer `401`) |
| `upstream_unavailable` | 503 | backend not reachable |
| `upstream_timeout` | 504 | route timeout |
| `idle_timeout` | 504 or 408 | Envoy ended the request after its idle timeout (`stream_idle_timeout`): `504` if the client had sent the request completely (tested), `408` otherwise (documented) (decided, Andreas, 2026-12-23) |
| `policy_overloaded` | 503 | a service has no byte budget left (see Request bodies) |
| `gateway_overloaded` | 503 | Envoy's overload manager rejects new requests because memory runs out (detail `overload`, tested, spec 011) |
| `unknown_host` | 404 | no API with this host, or a request with the method `CONNECT`, which no route takes (tested) |
| `api_sunset` | 410 | API lifecycle |
| code of the policy | as sent | custom policies: the body of the local reply is the code. The codes of the validators are in [spec 010](../010-validators/spec.md) |
| `gateway_error` | unchanged | everything else Envoy rejects |

All rows are tested, except the `408` of `idle_timeout`. `upstream_unavailable` is `502` instead of `503` if the backend violates the protocol. If Envoy rejects a request before it sets an ID, e.g. for `%2F` in the path, without `Host` or because of overload, `requestId` is the client's `x-request-id`, and it is missing if the client sent none (decided, Andreas, 2026-12-26). It is always missing if Envoy cannot read the request: HTTP/1.0, malformed or too large headers, `Content-Length` together with `Transfer-Encoding`, headers that do not end within 10 s, or a method that Envoy does not know, which over HTTP/2 only the listener of the group rejects (tested). Error bodies from the backend pass through unchanged, except with the policy `spg-soap-fault`. The format never contains Envoy's details; they are in the access log.

**gRPC.** Envoy answers a request with `Content-Type: application/grpc` or `application/grpc+…` in the form of gRPC: status `200`, no body, `grpc-status`, and the JSON above in the header `grpc-message`, where its `status` is the original one (tested). On a route with `spg-soap-fault`, `grpc-message` holds the SOAP 1.1 fault instead, and `grpc-status` is `2`, because it follows from the status `500` of the fault (tested). `application/grpc-web` gets the normal form. The access log has the status `200` as well, so only the response code details show the error.

**The mapping** (decided, Andreas, 2026-12-26). Both HCMs have the same list of mappers. The first that fits decides. Each compares `response.code_details` in a CEL expression (`envoy.access_loggers.extension_filters.cel`) and sets the body to the code; "…" means "starts with".

| Order | Code | `response.code_details` | Status set |
| --- | --- | --- | --- |
| 0 | none, the body stays as it is | `response.code < 400` | – |
| 1 | `unknown_host` | `route_not_found` | – |
| 2 | `policy_unavailable` | `wasm_fail_stream`, `ext_authz_error`, `ext_authz_invalid`, `jwt_authn_access_denied{Jwks_remote_fetch_is_failed}`, `ext_proc_error…`, `spurious_message…`, `unhandled_message`, `unhandled_immediate_response_due_to_config_disabled_it`, `header_mutation_…`, `mismatch_between_content_length_and_the_length_of_the_mutated_body` | 503 |
| 3 | `token_invalid` | `jwt_authn_access_denied…` | 401 |
| 4 | `access_denied` | `rbac_access_denied_matched_policy…` | – |
| 5 | `rate_limited` | `local_rate_limited` | – |
| 6 | `request_too_large` | `request_payload_too_large` | – |
| 7 | `upstream_unavailable` | `upstream_reset_before_response_started…`, `no_healthy_upstream`, `cluster_not_found` | – |
| 8 | `upstream_unavailable` | `request_payload_exceeded_retry_buffer_limit`, see Retries | 503 |
| 9 | `upstream_timeout` | `response_timeout`, `upstream_per_try_timeout` | – |
| 10 | `idle_timeout` | `stream_idle_timeout` | – |
| 11 | `gateway_overloaded` | `overload` | – |
| 12 | the body itself | `direct_response`, `ext_authz_denied`, empty, `spg.…` | – |
| 13 | `gateway_error` | everything else (expression `true`) | – |

- Row 0 has a format of its own, `%LOCAL_REPLY_BODY%` as text. Envoy also sends a redirect as a local reply, and without this row it would have an error document as its body. The answer to a CORS preflight does not pass the table (tested) (decided, Andreas, 2026-12-27).
- The last five of row 2 are answers of an `ext_proc` service that Envoy refuses, e.g. a rejection by a policy without the capability `can-reject` (tested) (decided, Andreas, 2026-12-27).
- A `token_invalid` answer in JSON has the header `WWW-Authenticate: Bearer realm="gateway"` (`headers_to_add` of its mapper). RFC 9110 requires the header for `401`. Envoy's own value would contain the URL of the request with its query and the reason; `jwt_authn` therefore has `strip_failure_response: true`. An answer `policy_unavailable` and a SOAP fault do not have the header, because their status is not `401` (decided, Andreas, 2026-12-27).
- One `body_format` applies to all other rows: `json_format` with `status: "%RESPONSE_CODE%"`, `code: "%LOCAL_REPLY_BODY%"`, `requestId: "%REQ(x-request-id)%"` and `detail` (see Optional field `detail`), `omit_empty_values: true` and `content_type: application/problem+json`. The strings are those in the source of the pinned Envoy version; they are compared again with every update of Envoy.
- **When the body is the code.** Only in row 12 the mapper has no body of its own. A custom policy that answers itself therefore sends its code as the body and either no detail or one that starts with `spg.`. Texts of policies have a limited form, see SOAP faults. The text of every other local reply is dropped, and the code is `gateway_error`, so Envoy's own texts never appear as `code`.
- The CEL filter is marked as alpha in Envoy, like `filter_chain` (documented). It evaluates only this fixed table (assessed).

**Optional field `detail`** (decided, Andreas, 2026-12-27). An `ext_proc` policy can add one line that says what is wrong with the request, e.g. `body /amount/currency: enum`. It sends the text as dynamic metadata in the namespace `symplegate`, key `detail`, which the filter must allow with `metadata_options.receiving_namespaces.untyped`; the format reads it with `%DYNAMIC_METADATA(symplegate:detail)%` (tested). With `omit_empty_values: true` a field without a value is left out instead of being `null` (tested). A policy must never put a value from the request into it (S-06).

### SOAP faults

The gateway itself always answers with JSON, also on routes with WSDL validation. A policy of its own, `spg-soap-fault`, turns **every error response** of a route into a valid SOAP fault, no matter whether a policy, Envoy or the backend created it (O-09; decided, Andreas, 2026-12-23, open decision 28; the details are proposals). The definition uses the adapter `spg.soap_fault`, has the direction `response`, the default phase `pre-client` and no options. An API can list it like every policy, and a platform binding can require it for all APIs with a label.

```xml
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>
  <faultcode>s:Client</faultcode><faultstring>request_invalid</faultstring>
  <detail><e:error xmlns:e="https://symplegate.org/error">
    <e:code>request_invalid</e:code><e:requestId>44160553-…</e:requestId>
    <e:detail>/Envelope/Body/setShipment/Id: facet</e:detail>
  </e:error></detail>
</s:Fault></s:Body></s:Envelope>
```

- **Errors of the gateway:** the adapter sets the route metadata `symplegate.soap: true`, and `local_reply_config` selects the format by it (tested). This covers all policies of the route, wherever they stand in the chain.
- **Errors of the backend:** every answer with a status from 400 on is replaced by a fault with the code `upstream_error` and the original status in `detail`, e.g. `backend answered 404`. The slot holds Envoy's `custom_response` filter, which replaces the answer by a local reply; the same table then formats it (tested inside a slot, with bodies from 0 to 5 MB, `text/html`, JSON and no body). Body and headers of the backend are dropped: a page in HTML cannot be put into a fault in a useful way, and it may contain internal details. The filter has two matchers, one for `4xx` and one for `5xx`, each with the condition that `Content-Type` does not start with `text/xml`, `application/soap+xml` or `multipart/related`, without regard to case. The policy of a matcher sets the text `backend answered <status>` and the details `upstream_error_4xx` or `upstream_error_5xx`, which also stand in the access log. The replaced answer does not run through the filters of the chain again: `header_mutation`, `cors` and an `extProc` policy behind it do not act on it (tested), while headers of the virtual host and of the route, e.g. those of the API lifecycle, are added (decided, Andreas, 2026-12-27).
- **What already is SOAP stays:** an error whose `Content-Type` is `text/xml`, `application/soap+xml` or `multipart/related` passes unchanged (tested), so the faults of a SOAP backend keep their content. The filter sees only the headers, so XML that is no SOAP passes as well if it is sent as `text/xml`.
- **Version:** SOAP 1.2 if the `Content-Type` of the request contains `application/soap+xml`, also for MTOM, where `start-info` names it (tested); otherwise SOAP 1.1.
- **Fault code and status** follow from the original status, with one rule for all errors (tested):

  | Original status | SOAP 1.1 | SOAP 1.2 |
  | --- | --- | --- |
  | below 500 | `Client`, status 500 | `Sender`, status 400 |
  | 500 and above | `Server`, status 500 | `Receiver`, status 500 |

  SOAP 1.1 requires `500` for every fault (documented, [SOAP 1.1](https://www.w3.org/TR/2000/NOTE-SOAP-20000508/), section 6.2); the values for SOAP 1.2 follow its HTTP binding ([SOAP 1.2 Part 2](https://www.w3.org/TR/soap12-part2/), assessed). A `401` or `429` thus reaches a SOAP 1.1 client as `500`; the fault contains the code, e.g. `rate_limited`. Headers such as `Retry-After` stay on errors of the gateway. The access log shows the status that was sent, and the cause in the response code details.
- **Fixed table.** The mappers "will be checked by the specified order until one is matched" (documented, [http_connection_manager.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto)), so the table of codes is written once per format. It is always part of `lds.yaml`; adding the policy to an API changes only route files. Both HCMs have the mappers in this order: row 0; the rows for SOAP 1.2; the rows for SOAP 1.1; the rows for JSON. A SOAP row fits only if the route has the metadata `symplegate.soap: true`, a row for SOAP 1.2 also only if the `Content-Type` of the request contains `application/soap+xml`, in this spelling. The rows of a version are those of the table without `unknown_host`, which has no route, and with `upstream_error` (details `upstream_error_4xx` and `upstream_error_5xx`) between `gateway_overloaded` and "the body itself". A row that sets no status is written twice, for original statuses below 500 and from 500 on. The status is 500, for a `Sender` of SOAP 1.2 it is 400. The content types are `text/xml; charset=utf-8` and `application/soap+xml; charset=utf-8`. A fault is one line without an XML declaration, and `e:detail` is always there, also empty. The JSON format has the field `detail` with the same source from now on. Together these are 1 + 23 + 23 + 13 mappers (decided, Andreas, 2026-12-27).
- **Before the group:** if the chain of the API's default route contains `spg-soap-fault`, the API's route on the public listener gets the same metadata, so `410 api_sunset` is a fault as well. The public listener does not tell the declared routes of an API apart, so a policy on single routes does not count there (proposal). Errors before the API is known, e.g. `unknown_host`, stay JSON.
- **Texts from outside `spg`**, i.e. the code of a custom policy and `detail`, stand in CDATA sections. Envoy cannot escape XML, and `]]>` would end the section. A code has the form `[a-z][a-z0-9_]{0,63}`; a `detail` has at most 512 characters, no control characters, no `<`, `>` or `&`, and none of U+FFFD, which stands for a byte that is not UTF-8, U+FFFE and U+FFFF, which XML does not allow. So it fits into XML as it is, inside a CDATA section and outside. The helper code of the custom policies enforces both (R4) and leaves out a `detail` that breaks the rule; `spg` cannot check it (decided, Andreas, 2026-12-27; the full rule: spec 019).
- **Successful answers are never changed.** Converting them is X-04.
- **Risk:** Envoy marks the used part of `custom_response` as "work-in-progress", "not covered by the threat model" (message at start of 1.40.2). It only compares the status and one header and sends a fixed text, so the risk is small (assessed). The way out is a Wasm module with the same behaviour.

## Access log

- `spg.access_log` writes one JSON line per request to standard output. The line has these fields: `time` (RFC 3339, UTC, start of the request), `level: info`, `event: access`, `gateway`, `environment`, `group`, `api`, `route`, `method`, `path`, `status`, `details` (response code details), `durationMs`, `clientIp`, `clientId`, `requestId` and `headers`, a map with the listed headers. `status` and `durationMs` are numbers. A field without a value is left out. `path` is the path the client sent, normalized, without the query and with at most 1024 characters; path parameters (`;…`) stay in it. A header value has at most 256 bytes; if the cut falls inside a UTF-8 character, every byte above 127 of the value is written as a character of its own (tested) (decided, Andreas, 2026-12-27).

  The router replaces the path of the request before the line is written. A fixed filter `spg-path` in front of `slot-01` therefore keeps the path in the filter state `spg.path` (Envoy's `set_filter_state`), in every group (decided, Andreas, 2026-12-27).
- The policy is part of the chain like any other, so the platform can require or forbid it. **Without it there is no line per request**; the lines of custom policies are independent of it (see Logging of custom policies).
- Envoy has no access log per route. The HCM of every group has one log entry for lines without headers, and one more for every other list of headers that an API of the group uses, sorted by the list. The route metadata `symplegate.log` holds the list: the names in lower case, sorted, each once, joined with `,`, and an empty text without headers. Without the policy the key is missing. An entry with headers applies if the value equals its list. The entry without headers applies to the empty text and to every list that the listener does not have, because the agent writes the route file before `lds.yaml` (spec 004): until the new listener is in use, the lines of a new list lack only the headers (tested). So switching the log on or off changes only the route file; a list that the group does not have yet changes its listener, and only this one. A preflight route has the metadata of its route (decided, Andreas, 2026-12-27).
- `headers` lists up to 20 names of request headers in lower case. Names that contain `authorization`, `cookie`, `secret`, `token`, `password` or `api-key` (also `api_key` and `apikey`) are not accepted, because their values are credentials (S-06); `host` is not accepted, because the line would show the host of the backend. The list has an effect only with `includeHeaders: true`, so the standard definition can state the capability `logs-headers` with `when: config.includeHeaders`, and a binding that forbids this capability forbids exactly the logging of headers. The value is the one at the end of the request, i.e. after the changes of other policies, and of a header that occurs several times it is the first, except for headers that Envoy joins itself with a comma, e.g. `user-agent`, `accept` and `referer` (tested) (decided, Andreas, 2026-12-27).
- Requests that never reach a group (unknown host, `410`, malformed requests) are visible in Envoy's statistics only.

## Form of the files

The files are canonical YAML (spec 005) (decided, Andreas, 2026-12-26):

- A resource is written with the field names of the proto files (`filter_chains`, not `filterChains`), its type as `"@type"`, enum values by name and durations as seconds, e.g. `15s`.
- A field that `spg` does not set is left out. Every value that this spec states is written, also if it is Envoy's default, e.g. `connect_timeout: 5s` on every cluster, `timeout: 15s` and `use_remote_address: false`. The exceptions are fields for which Protobuf does not tell unset from zero: `xff_num_trusted_hops` is missing with `trustedProxies: 0`, `response_code` with a redirect of the status `301`, `max_tokens` in the default bucket of `spg.contract_rate_limit`, where it is `0`, and `append_action` where it is `APPEND_IF_EXISTS_OR_ADD`.
- An xDS file has the single key `resources`, also with an empty list. `version_info`, `type_url` and `nonce` are never written.

## Names

- Group paths are joined with `--`, parts of a name with `---`: `upstream---sales--orders---orders`. Group segments cannot contain `--` (spec 001) and an API name is always the last part, so two different resources never get the same name.
- Listener, HCM `stat_prefix` and route configuration of a group all have the name `<group>`, e.g. `sales--orders`. Only the route configuration of a group with more than 32 slots ends in `---<number>` (see Slot count). No group can have such a name, because a group segment cannot contain `--`; the virtual host of an API `40` may have it, which is another kind of resource (decided, Andreas, 2026-12-27). The public ones are called `spg---ingress`, which no group can be called.
- The virtual host of an API is called `<group>---<api>`, e.g. `sales--orders---orders`, in the route configuration of its group and in `spg---ingress` (decided, Andreas, 2026-12-26).
- A name of 200 characters or more is cut to 187 and extended by `-` and the first 12 hex characters of the SHA-256 of the full name, because file names are limited to 255 bytes. The full name includes the prefix, e.g. `upstream---`. This applies to listeners, clusters, route configurations, secrets and virtual hosts. Every shortened name thus has 200 characters and every other one fewer, so no name can equal the shortened one of another resource (decided, Andreas, 2026-12-26).

## Placeholders

Placeholders follow spec 005. This spec adds where they appear and one extension:

| Value | Place | Id | Format |
| --- | --- | --- | --- |
| hash of a client secret | JSON document of a Wasm policy | `<group segments joined by .>.<client>` | `sha256-hex-list` |
| property with `x-type: credential` | JSON document of a Wasm policy | `path/<12 hex of the path>` | `string` |
| client certificate and key for a backend | `inline_string` in an SDS secret | `upstream/<group>/<api>/certificate`, `…/private-key` | `pem-certificate`, `pem-private-key` |
| client certificate and key for an external service | the same | `service/<name>/certificate`, `…/private-key` | the same |

- **Extension:** the JSON document of a Wasm policy is one string for YAML. A placeholder in it is a whole JSON string value. The agent parses the JSON, replaces the value and writes the string again, so a value can never break out of its position.
- **Ids.** `<12 hex of the path>` are the first 12 characters of the SHA-256 of the path in lower-case hex, taken as the resource states the path, without `pathPrefix`. The placeholder stands for the whole value `{ credential: <path> }`, so the module gets a string. The same path is the same placeholder and one entry in the manifest. The id of a client hash is formed from the path of the group and the name of the client, also if the client has a `credential.path`, which only the entry in the manifest names. If two different credentials get the same id, `render` stops with an internal error (decided, Andreas, 2026-12-27).
- `x-type: credential` in the `configSchema` of an `extProc` definition is `RENDER_CREDENTIAL_TARGET`, at the value of the mark, one finding per mark, wherever it stands. The rule runs once per version of a definition, used or not, with the exceptions of `DEF_ADAPTER_SCHEMA`. In the `configSchema` of a built-in adapter it is `DEF_ADAPTER_SCHEMA`, because no built-in adapter takes a credential (decided, Andreas, 2026-12-27).
- **Only `spg` writes placeholders.** A resource with such text is `SCHEMA` (spec 001). `render` also records every placeholder it writes and stops with an internal error if a file below `envoy/` or `schedule/` holds the text `${spg:credential:` anywhere else. Files below `files/` are copied byte by byte and may hold it. One configuration without a finding can reach this error: the name of a directory above the file of a resource holds the text, and a document that a value with `x-type: file` names refers to a file outside that directory, so the name stands in the `<path>` of the document (spec 005, Validator data) (decided, Andreas, 2026-12-27).
- Envoy checks PEM values and rejects placeholders there, but passes Wasm configuration on unchecked. This closes the open question of spec 005.

## Time slices and manifest

- Every slice of spec 002 is rendered on its own, by a function that depends only on the slice's model with the resources it refers to, `Gateway` and `Environment`. The files of slice *n* below `envoy/` therefore have the same bytes as those of a run with `--now` on that date (spec 005, criterion 11). The files are then compared by their bytes, and the schedule gets the differences. The later run has the remaining entries of `schedule` with the same `at`, hashes and `remove`, numbered from 1 again. Its data files, `artifacts`, `services`, `credentials` and `agent.minVersion` are those that its own slices need, so entries can be missing, an artifact can name the image of another version, and the paths below `schedule/` have other numbers. `referenceTime` and `at` have the form `2027-04-01T00:00:00Z` (decided, Andreas, 2026-12-27).
- `render` writes every manifest field except `revision` and `promotion`. `agent.minVersion` comes from a table of features per agent release, starting with `0.1.0` (spec 004, Upgrades and versions); if the agent in `Gateway.spec.agent.image` is older, `render` fails with `BUNDLE_AGENT_VERSION`; if it is only older than `spg` itself, `render` warns with `BUNDLE_AGENT_BEHIND` (both decided, spec 004). `signature.required` and `status` come from the `Environment` (spec 007). `promotion` follows with `push --promoted-from`, together with its field in the `Environment` (spec 001) (decided, Andreas, 2026-12-27).
- The files are written as canonical YAML (spec 005). The same input gives the same bytes: with every build of one version of `spg`, on every platform, and for all files, the manifest and the findings. Another version may give other bytes. Neither a file nor a message contains text that the Protobuf library writes, because the library varies it between builds on purpose (decided, Andreas, 2026-12-26).

## Validation with Envoy

`envoy --mode validate` does not read files referenced by `path_config_source`: with a broken `lds.yaml` it still reports success (tested with 1.36.2 and 1.40.2). Checking the rendered directory directly would therefore prove nothing.

`spg render --validation-dir check/` additionally writes one self-contained bootstrap per slice, `check/slice-<n>.yaml`: all listeners, routes and clusters inline, the runtime value of the bootstrap of spec 011 for regular expressions, client certificates replaced by an embedded test certificate, other placeholders by fixed test values.

```bash
spg render --platform platform/ --source groups/ --gateway main --env prod --now "$COMMIT_DATE" \
           -o out/ --validation-dir check/ [--wasm-dir modules/]
# modules/: an OCI image layout with the artifacts of a run without --wasm-dir
for f in check/slice-*.yaml; do envoy --mode validate -c "$f"; done
```

- Envoy finds in this variant e.g. an unknown JWT provider, a missing cluster of a route and a missing Wasm file (tested), in about 0.2 seconds per slice for a small configuration.
- **Client certificates:** the secret of a client certificate stands in this bootstrap under `static_resources.secrets`, with its own name, and a test certificate and its key take the place of the two placeholders. The reference in the cluster keeps the name and loses only `sds_config`, so Envoy refuses a reference to a secret that does not exist (tested). The test pair is part of `spg`: self-signed, ECDSA P-256, valid from 2000-01-01 to 9999-12-31, made only for this check, named as such (`CN=spg-test`) and used nowhere else. Envoy does not look at the dates in this mode (tested). `upstreamTls.ca` stays the real one (decided, Andreas, 2026-12-27).
- **Which Envoy:** the check runs with the official image of `Gateway.spec.envoy`. The files name its CA file `/etc/ssl/certs/ca-certificates.crt` and the Wasm engine V8, and another build of Envoy may refuse them (tested) (decided, Andreas, 2026-12-27).
- **What the check does not prove:** real credentials and certificates, the paths and the files below `sds/`, whether a host exists, and without `--wasm-dir` the real modules (decided, Andreas, 2026-12-27).
- **Wasm:** Envoy loads the modules in this mode. `spg` does not access the network, so by default the variant contains a tiny module that does nothing (tested, 164 bytes) instead of the real ones, as `inline_bytes` in every Wasm filter; everything else of the filter stays as in the bundle, and placeholders in the document become the fixed test values: `["<64 zeros>"]` for the hashes of a client, `"test"` for a credential. The module must export the ABI version, a memory and `proxy_on_memory_allocate`, otherwise Envoy refuses it (tested with 1.40.2). With `--wasm-dir` the real modules are used, and they check their own configuration as well. The directory is an OCI image layout that the pipeline filled with the artifacts by their digest, for example with those that the manifest of a run without `--wasm-dir` lists. For every module of the bundle, `spg` reads `blobs/sha256/<digest>`, which must be a manifest with exactly one layer of the type `application/wasm`, and the blob of this layer, and compares the SHA-256 of both. The filter then names the blob of the layer as `local.filename`, below the directory as the option writes it; Envoy has to find it under this path. Other content of the layout is ignored. A directory without `oci-layout` is exit code 2 (step 3). A module that is missing or has another digest is exit code 2 as well; the line names the place of `implementation.digest`, because it must not contain a value from a resource (spec 001) (decided, Andreas, 2026-12-27).
- The directory is not part of the bundle.

## File subscriptions

Envoy opens one inotify instance per watched xDS file. Linux allows 128 per user by default, for all containers of a node with the same user ID together. If the limit is exceeded, Envoy aborts, also while running when an update adds files (tested with 1.36.2 and 1.40.2: 110 files work, 130 do not).

- The slots keep the number small: 3 files plus one per group, one per API with `clientCertificate`, and one per external service with `clientCertificate` that a policy of the slice uses.
- `render` fails with `RENDER_SUBSCRIPTIONS` if Envoy has to watch more files at the same time than `Gateway.spec.envoy.maxSubscriptions`, default 60, so two gateway pods fit on a node with default settings (spec 011, File subscriptions). It counts, for the bundle that it renders, the files below `envoy/` of a slice, and at a boundary also those that only the slice before has, because Envoy watches the route file of an old listener until it is drained (tested); the highest number counts. The message names the number of files, not the limit (decided, Andreas, 2026-12-27). The platform raises the value together with `fs.inotify.max_user_instances` on the nodes.
- xDS over gRPC (concept, "Later Stage") removes the limit.

## Command

```text
spg render --platform <path>... [--source [<group-path>=]<path>]... [--gateway <name>] --env <env> -o <dir>
           [--bundle <name>]
           [--now YYYY-MM-DD] [--format text|json|junit]
           [--validation-dir <dir>] [--wasm-dir <dir>]
           [--group ...] [--changed-files ...] [-f ...] [--context repository|platform]
```

- Inputs and scope options are those of spec 001. `Gateway` is a platform kind, so it is accepted only from a platform input. The output depends on the content of the resources, never on the names or places of their files.

- **Options.** `--env` and `-o` (long form `--output`) are required, and `--env` names exactly one environment. `--wasm-dir` needs `--validation-dir`. An empty value of `--gateway`, `--bundle`, `-o`, `--validation-dir` or `--wasm-dir` is invalid, so that an unset variable in a pipeline does not choose something else. `--now` is the reference date (spec 002), by default today in UTC; a pipeline passes the date of the commit. `--base` and `--strict` do not exist here: only an error decides whether something is written (decided, Andreas, 2026-12-27).
- **Order of usage errors:** as in spec 001. In step 1, `--gateway`, `--bundle`, `-o`, `--validation-dir` and `--wasm-dir` come after `--context`, in this order; a missing `--env` or `-o` counts at its place, and `--wasm-dir` without `--validation-dir` at `--wasm-dir`. In step 3, the directories of `-o`, `--validation-dir` and `--wasm-dir` stand in the place of `--base`. In step 6, the gateway and then the bundle come after `--env`. After step 7 come a module that is missing in `--wasm-dir` and then a file that cannot be written, both only if no finding is an error (decided, Andreas, 2026-12-27).
- **Gateway and bundle.** One run renders one gateway in one environment, and one of its bundles if it has several (spec 011). `--gateway` is the `metadata.name` of a `Gateway` and can be left out if the inputs, with those of `-f`, hold exactly one, and `--bundle` if the gateway has no `bundles` or only one entry (decided, Andreas, 2026-12-23). The only entry is taken, and the manifest names it. A missing or unknown name is exit code 2, and so are no `Gateway` at all, a bundle for a gateway without `bundles`, and an unknown `--env` (spec 001). The line lists the names, sorted by name:

  ```text
  spg: no Gateway is among the inputs, so there is nothing to render
  spg: --gateway is required: the inputs hold the gateways external, internal
  spg: unknown value "mian" for --gateway: the inputs hold the gateway main
  spg: --bundle is required: gateway main has the bundles finance, sales
  spg: unknown value "finanze" for --bundle: gateway main has the bundles finance, sales
  spg: unknown value "finance" for --bundle: gateway main has no bundles
  ```

  A name exists if it can be read, also if the load stage leaves the resource out, as for `spg gateway list`. If a finding leaves out the `Gateway`, its `bundles` or the `Environment`, the run ends with that finding and exit code 1; if `bundles` is no map or is empty, every name for `--bundle` is accepted for this reason. Control characters in a name are written as in the text output of spec 001 (decided, Andreas, 2026-12-27).
- **Checks.** `render` first runs the checks of `spg validate --env <env>` on every slice, and writes nothing if it reports an error (exit code 1). Code, place and message are those of `validate`. It reports:
  - what occurs in a route chain of an API that it renders, wherever the finding points. For the codes that are found in a route chain only this counts, not the place: `RESOLVE_*`, `EXEMPTION_NOT_EXEMPTIBLE`, `EXEMPTION_DIRECTION`, `EXEMPTION_ROUTE_NOT_FOUND`, `RENDER_ORDER`, `RENDER_CONFLICT`, `RENDER_SERVICE_ADDRESS` and those that spec 011 checks per slice. A finding that occurs only in chains of other APIs does not count, also if it points to a platform binding or to a group that the bundle contains (spec 002, Rendering);
  - what lies in a platform resource, except a `Ruleset`, an exemption from a rule (spec 008), another `Gateway`, another `Environment`, and a `GatewayOverride` for another gateway, environment or bundle that exists. An override for a name that does not exist counts, because the misspelt name can mean this one;
  - what lies in a group whose APIs the gateway, or the bundle, can contain by its path, in an override of this group for the environment or for one that does not exist, or in a contract for one of its APIs, but never what lies in `rulesets`, nor a finding about that field as a whole. Without `apis.groups` and `bundles` this is every group. An override for a group that does not exist counts if its file could hold one for these groups, because the misspelt name can mean one of them;
  - every other error that `spg explain` lists for an API that it renders, or for an API that is not resolved because of an error and is in one of these groups or, without `bundles`, matched by the selector;
  - a finding about a file as a whole, e.g. `LOAD_YAML` or `FILE_UNUSED`, if the file could hold one of these (spec 002, Findings in explain).

  `GATEWAY_SERVICE_MISSING`, `GATEWAY_SOURCE`, `RENDER_CONFIG_SIZE` and `RENDER_SERVICE_BUDGET` count only if they are about the gateway and the bundle that are rendered: a service that `internal` lacks does not stop `external`, also if both serve the API. A finding about the merged gateway that occurs only for other bundles does not count either, e.g. `GATEWAY_PORT` for a port that only a service of `trade` takes. A finding that involves two resources counts if one of the two does. Nothing else is reported or stops the run: an error in `sales` does not stop a gateway or a bundle that cannot contain `sales`. An API of these groups can therefore never be missing because of an error without a finding. Left to `spg validate` are `GATEWAY_BUNDLE_MISSING`, `GATEWAY_BUNDLE_OVERLAP` and `GATEWAY_API_UNSERVED`, `GATEWAY_GROUP_NOT_LISTED` for a group that no item of the bundle contains or that a preview does not select, and a contract for a group that does not exist, whose client gets `403 no_contract`. If `render` does not know the gateway, the bundle or the environment, and no finding says why, it ends with an internal error (decided, Andreas, 2026-12-27).
- **Preview.** With `--group`, `--changed-files`, `-f` or `--context platform` the result is a preview with `partial: true` (spec 005), also if it holds everything.
  - `--group` and `--changed-files` limit what is rendered to the APIs of the groups that they select, as if the gateway, or the bundle, contained no other group. Several of them add up. `--changed-files` selects a group if the group itself, its override for the environment or a contract for one of its APIs is in scope for the environment (spec 001), so a change of a group also selects the groups for whose APIs its clients have contracts. A group that was deleted has nothing to render. The files `rds/<group>.yaml` of these groups are the same as without the option.
  - `-f` and `--context platform` limit nothing. The first adds or replaces resources, and everything is rendered with them, as `explain` does. With the second, everything that is loaded is rendered, and a contract whose client is not loaded is left out (spec 002).
  - The checks follow what is rendered, see Checks; the findings of the gateway itself still count.
  - A preview without an API, e.g. for an empty list of changed files or for a group that the bundle does not contain, is rendered like a gateway without an API (exit code 0) (decided, Andreas, 2026-12-27).
- **Output.** The findings go to standard output in the format of `--format`, as in spec 001, also if there are none. `files` counts the resource files that hold something whose findings count (see Checks), and every `-f` input, so no file looks checked that is not. In place of the parenthesis of spec 001, the summary line says what was rendered, with `; partial` for a preview and without `bundle` if the gateway has none:

  ```text
  0 errors, 1 warning in 214 files (gateway: main; bundle: finance; environment: prod; partial)
  ```

  The JUnit suite and its test cases have the name `spg render`. Standard error holds only the line of exit code 2. With exit code 1 or 2 nothing is written, neither to `-o` nor to `--validation-dir`. The report comes last; if it cannot be written, the files are removed again (exit code 2). Warnings and `info` findings never stop the run. `render` does not name the overrides that it merged; `spg workload render` does (spec 011) (decided, Andreas, 2026-12-27).
- **Directories.** `-o` and `--validation-dir` must not exist or must be empty. `.` and `..` in them are resolved in the text (spec 001), missing directories above them are created, and a link to a directory is followed. Neither may be or lie in the other, because the check files are not part of the bundle. This is judged with links resolved, and paths that differ only in the letter case count as the same on every system. Otherwise the run ends with exit code 2, before it reads a file below an input (decided, Andreas, 2026-12-27).
- **Writing.** `render` writes the bundle only after all checks, directly into the directory and `bundle.json` as the last file of all. Files have the mode 0644 and directories 0755, less the umask of the process; there are no links. A file that exists already when it is to be written, or that cannot be written, ends the run with exit code 2; then, and after an error that only the finished bundle shows, `render` removes every file and directory that this run wrote, and nothing else. A run that is killed leaves a directory without `bundle.json`: `render` refuses it because it is not empty, and `spg bundle` because the manifest is missing (decided, Andreas, 2026-12-27).
- No network, no Git, no secret store. Exit codes as in spec 001.

## Findings

| Code | Severity | Command | Rule |
| --- | --- | --- | --- |
| `GATEWAY_GROUP_NOT_LISTED` | error | both | selector matches an API of a group that `apis.groups` does not list |
| `GATEWAY_API_UNSERVED` | warning | `validate` | no gateway selects the API |
| `API_ROUTE_PATH` | error | both | `path` of a route has a form that could never match or that lets a client avoid the policies of the route, see Routes |
| `DEF_ADAPTER_UNKNOWN` | error | both | no adapter for `implementation.filter`, or for the type `extAuthz` |
| `DEF_ADAPTER_SCHEMA` | error | both | `configSchema` or `directions` of a definition does not fit the adapter's configuration |
| `DEF_NEEDS` | error | both | entry in `needs` that is unknown or that the type or the definition does not support, or missing headers of an `extProc` definition, see Custom policies |
| `RENDER_ENVOY_VERSION` | error | all (spec 011) | Envoy of the gateway older than 1.40.0, or the tag is no version |
| `RENDER_ORDER` | error | both | a filter that needs both directions runs in one |
| `RENDER_CONFLICT` | error | both | two policies set the same field of a route, or both have the filter `cors` |
| `RENDER_CREDENTIAL_TARGET` | error | both | `x-type: credential` in the `configSchema` of an `extProc` definition, see Placeholders |
| `RENDER_CONFIG_SIZE` | error | both | document of an `extProc` policy above 16 KiB |
| `RENDER_SERVICE_ADDRESS` | error | both | external service without address in the environment |
| `RENDER_SUBSCRIPTIONS` | error | `render` | more xDS files than `maxSubscriptions` |
| `RENDER_SERVICE_BUDGET` | error | both | size limit of a route above the byte budget of a local service whose policy reads the body, on a gateway that serves the API (spec 011) |

"both" means that `spg validate` already reports it, since it needs no rendered files. Where a finding concerns a gateway, `validate` checks every gateway in every environment with each of its bundles, as in spec 011. Findings name the policy entry with file and line, taken from `sources` of the resolved model; the table When a rule runs of spec 011 states the places of the codes `GATEWAY_*` and of `RENDER_ENVOY_VERSION`, `RENDER_CONFIG_SIZE`, `RENDER_SERVICE_BUDGET` and `RENDER_SUBSCRIPTIONS`. The last one needs the finished bundle; spec 005, Findings, says when `render` reports it.

`DEF_ADAPTER_UNKNOWN` points to the value of `filter` and names the filters that `spg` knows; for the type `extAuthz` it points to the value of `type` and names `extProc` instead. An instance of a definition with `DEF_ADAPTER_UNKNOWN` or `DEF_ADAPTER_SCHEMA` stays in its chain, and its configuration is checked against its `configSchema` only. It takes no part in `RENDER_ORDER` and `RENDER_CONFLICT` (decided, Andreas, 2026-12-27).

`RENDER_ORDER` and `RENDER_CONFLICT` depend only on a route chain, not on a gateway. They run per API, environment and slice like the codes `RESOLVE_*`, also without a `Gateway` and for an API that no gateway serves, but not for an API with `gone: true`. `RENDER_ORDER` is one finding per instance and missing direction, at the `ref` or `policy` of the first entry of the instance. `RENDER_CONFLICT` is one finding per pair of instances and set of fields, because the message names the fields: a pair that sets different fields on different routes has one per set. It points to the `ref` or `policy` of the later instance, in the order of the cascade: of the entry that sets the field, or of its first entry if the value is a `default`, if the policy has no options or if the field is the CORS headers. Its second place is the same of the other instance. The key of the API is the last place of both codes. Suffixes, several routes in one finding and the move to `group.<env>.yaml` follow spec 002. `RENDER_ORDER` is not reported for a chain that is incomplete, because an entry that is left out may add the direction; `RENDER_CONFLICT` is, because no such entry changes what the others set. `explain` does not list the two codes, and `render` reports them and writes nothing (decided, Andreas, 2026-12-27; one `RENDER_ORDER` per instance and the CORS headers as a field are proposals).

`API_ROUTE_PATH` runs like `API_ROUTE_DUPLICATE` (spec 001): once on `group.yaml` and once per environment on the merged result, never per slice, and also for an API after its sunset. It points to the value of `path` in the file that sets it. A route has at most one such finding; the message names the first fault from the left. A `path` that does not start with `/` is `SCHEMA` only. `scope.routes` of an exemption is not checked, because it must name an existing route anyway. `render` reports it too, because Envoy would refuse some of these paths (decided, Andreas, 2026-12-26).

## Acceptance criteria

1. Rendering the example configuration of spec 001 with the `Gateway` `main` of spec 011 (`selector: {}`, no `groups`) for `prod` gives the listeners `spg---ingress`, `billing` and `sales--orders`, one route file each, no ECDS file, and passes `spg bundle`. Two runs give identical bytes, also if the same resources lie in differently named files and directories.
2. `envoy --mode validate` accepts every `slice-<n>.yaml` of the example. With a route that is changed to name a missing cluster, it fails. With an adapter that names one, `render` itself ends with exit code 2 (see Self-check).
3. Slice *n* of a run equals slice 0 of a run with `--now` on the date of boundary *n*, file by file.
4. For randomly generated chains, the enabled filters per route equal the resolved request order and, reversed, the response order (property test). Two policies with the filter `cors` in one chain give `RENDER_CONFLICT`, whatever their order; one `cors` policy next to policies that can be split gives no finding.
5. Adding a contract without `expires` changes only the route files of `billing`, `rds/billing.yaml`, in `envoy/` and in every slice below `schedule/` that holds it, and the manifest. One with a new date also adds an entry to the schedule of every bundle of the environment (decided, Andreas, 2026-12-27). Adding a policy to an API changes no `lds.yaml` as long as the slot count and the lists of access log headers in the group stay the same.
6. In a running gateway, `POST /invoices` runs `spg-client-contract`, `spg-jwt`, `spg-contract-rate-limit`, `spg-oas-validation`, `spg-rate-limit` in this order, a route with `drop: [spg-jwt]` accepts requests without a token, and an undeclared path has all policies of the API.
7. A client with plan `basic` (10 per second) that sends 11 requests at once gets `429 rate_limited` with `retry-after: 1` on the last one, while another client with the same plan still gets `200`. With `overrides: { requests: 250 }`, 250 requests at once pass and then 250 per second (decided, Andreas, 2026-12-27).
8. No contract gives `403 no_contract`, `suspended: true` gives `403 contract_suspended`, both in the uniform format with `requestId`.
9. With `trustedProxies: 1` and a forged first entry in `X-Forwarded-For`, an IP allow list uses the address the load balancer appended.
10. `/x/../invoices`, `//invoices` and `/invoices` get the same policies; `/%2Finvoices` gives `400`; `/invoicesx` uses the default route.
11. An API with `lifecycle` returns the headers of spec 008 on `200` and `401`. After the sunset with `afterSunset: gone` it returns `410 api_sunset` with the same headers, and the backend sees no request. If its default route has `spg-soap-fault`, the `410` is a SOAP fault.
12. While a client reads a stream, a new contract is applied, and the stream does not break.
13. A crash of the Wasm module gives `503 policy_unavailable` for that request; a request 0.2 seconds later succeeds. An `ext_proc` service whose socket is missing gives `503 policy_unavailable`.
14. A header policy with the value `100% %REQ(authorization)%` sends exactly this text.
15. A backend that requires a client certificate accepts requests of an API with `upstreamTls.clientCertificate`. A backend certificate for another host gives `503`.
16. No rendered file contains a credential value. Every placeholder is a whole YAML scalar or a whole JSON string value in a Wasm configuration and is listed in the manifest.
17. A matching API in an unlisted group fails with `GATEWAY_GROUP_NOT_LISTED`; an Envoy image `v1.36.2` with `RENDER_ENVOY_VERSION`; 58 groups with `RENDER_SUBSCRIPTIONS`. `--gateway` or `--env` with an unknown name ends with exit code 2 and writes nothing.
18. Every finding has at least one test case. `render` passes with networking disabled.
19. Rendering 50 groups with 100 APIs, 500 contracts and three slices takes less than 5 seconds on a CI runner.
20. An upload of 50 MB to a route without body policies arrives unchanged. With a size limit of 10 MiB, 5 MB pass and 12 MB get `413 request_too_large`. A body of 48 MB reaches an `ext_proc` policy with `requestBody` and then the backend unchanged, while Envoy's memory grows by less than the body if the backend reads without delay and no size limit stands in front (see The size limit itself; the service of this test takes more than `context.maxRequestBytes`). If the policy rejects, the backend receives nothing, not even the headers. Without a size limit on the route, the policy answers `413` above 1 MiB.
21. Without `hostHeader` the backend receives the upstream's host as `Host` and the original host in `x-forwarded-host`; with `hostHeader: preserve` it receives the `Host` the client sent, without a port. A client's own `x-forwarded-host` never reaches the backend.
22. On a route with `spg-soap-fault`, these errors arrive as a valid SOAP fault in the version of the request, also for MTOM: `401`, `429` and `503` of the gateway, a violation found by the WSDL validator, and `404` with JSON and `502` with HTML from the backend. Status and fault code follow the table. A SOAP fault of the backend arrives byte by byte. A route without the policy in the same group gets JSON, also with WSDL validation. Adding the policy changes no `lds.yaml`. The end-to-end tests use a stand-in for the validator; spec 010 repeats this with its own (decided, Andreas, 2026-12-27).
23. For a request that passes three custom policies, the log contains one line per policy and direction with the same `requestId`, `correlationId` and `traceId`, and with group, API, route, policy, version and client. Rejected, reported and unchecked requests give the levels of the table. The end-to-end tests check this for Wasm policies; the lines of services come from their library, so spec 010 checks them (decided, Andreas, 2026-12-27).
24. If a service is stopped or a Wasm module crashes, every affected request gives a line `policy_failed` with cause and policy, with `onFailure: deny` and `allow`, also without the policy `spg.access_log`. The exceptions are the three failures named in If a policy cannot run at all.
25. Changing `logging.level` changes only route files. With `debug`, the steps of a request appear without a restart of Envoy.
26. A marker in every header, the query and the body of a request appears in no log line of a custom policy, also not at level `debug`, not after a crash that the helper catches and not in a line `policy_failed`. The marker contains a character that a correlation ID cannot have, e.g. `MARKER<7f3a>`, because a valid `x-correlation-id` is logged on purpose (decided, Andreas, 2026-12-27).

## Alternatives considered

| Question | Option | Why not |
| --- | --- | --- |
| How policies reach Envoy | one ECDS file per filter (previous plan) | one inotify instance per file: Envoy aborts at about 125 files unless a kernel setting is changed on every node; a new filter also changes the listener |
| | all filters in the listener, switched on per route | works with long-proven filters and older Envoy versions, but every policy or contract change replaces the filter chain and ends long-lived streams of the group after the drain time (tested) |
| | xDS over gRPC from the agent | removes the file limits, but is a larger agent; planned as a later stage, rendering stays the same |
| Different configuration per route | `typed_per_filter_config` of each filter | not every filter supports it, and it cannot change the order |
| Where the lifecycle headers go | virtual host of the group | works as well, but `410` would then need all policies switched off |
| Error format | written by every policy | built-in filters cannot do it |

If the slots prove unsuitable, only the step from adapter output to files changes. Adapters, order and names stay.

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | Custom Policy Contract (JSON document, filter state instead of dynamic metadata, no route metadata), delivery and file table without ECDS, `--mode validate`, no `onFailure` for `wasm`, A-02 through `spg-client-contract`, open decisions 25 and 26 | in this pull request |
| 001 | pointer to `API_ROUTE_PATH`; the pointer to the values of `needs` and `DEF_NEEDS` is already there | in this pull request |
| 001 | schemas: `Gateway` and `GatewayOverride` as the eleventh and twelfth kind, both platform kinds (spec 011) | in spec 001 |
| 001 | `apis.<name>.hostHeader` | in spec 001 |
| 001 | schema: `Environment.spec.services` (spec 019); the findings above are added to `spg validate` | with the implementation of this spec |
| 002 | `client-identity` as filter state; `GATEWAY_*` and `RENDER_*` findings that `validate` reports | in this pull request |
| 004 | JSON inside a scalar when replacing placeholders; Wasm modules referenced by RDS files | in this pull request |
| 005 | examples with route files instead of ECDS; extended placeholder rule; two open questions answered | in this pull request |
| 008 | lifecycle headers at the public virtual host, results of the tests | in this pull request |
| 011 | bootstrap extension `internal_listener`; `Gateway` fields `listener`, `envoy.maxSubscriptions`; note on `fs.inotify.max_user_instances`; memory limits of Envoy and the local services, from which the byte budgets follow | adopted in spec 011 |
| 010 | helper code for `ext_proc` services: collect the body and return it in pieces of 64 KiB with its end on its own, hold the answer to the headers until the verdict, enforce `context.timeoutMs`, `context.maxRequestBytes` and the byte budget with `policy_overloaded`; MTOM in the WSDL validator (concept, V-02) | in spec 010 |

## Open questions

- Load balancers without `X-Forwarded-For` (layer 4) would need the PROXY protocol on the public listener. Which load balancers will stand in front of the gateway is not known yet (Andreas, 2026-12-23). Until then `X-Forwarded-For` with `trustedProxies` stays the only way, and the PROXY protocol is noted as a later option of the `Gateway`, e.g. `listener.proxyProtocol` (proposal, V1). It concerns only the public listener and can be added without breaking existing gateways. With Envoy's listener filter for it and `trustedProxies: 0`, a backend got the address of the PROXY header (tested, [spec 020](../020-envoy-settings/spec.md)), so a fragment of that spec gives the same before the field exists.
- Decided: the agent does not hold back a change of a route file while the host of a JWKS that the file names does not answer. It would have to read the configuration of Envoy for that, and one provider could stop every change of a group, also the end of a contract. A change during an outage still takes the keys away from the whole group, see `jwt_authn`, Keys (decided, Andreas, 2026-12-28).
