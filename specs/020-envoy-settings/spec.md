# 020 Envoy settings

Status: draft

Envoy has hundreds of settings, and Symplegate decides most of them itself. This spec says where a setting of Envoy belongs, and it adds a way out for a platform that needs one without a field: fragments in Envoy's own field names, written in the `Gateway`, which `spg` merges into what it renders.

Background: [docs/concept.md](../../docs/concept.md), section "Integrating Local Services" (Where the Envoy configuration lives in Kubernetes), and open decision 34. Listeners, clusters and routes are in [spec 003](../003-renderer/spec.md), the `Gateway`, the bootstrap and Envoy's arguments in [spec 011](../011-workload/spec.md), the agent in [spec 004](../004-agent/spec.md), the bundle in [spec 005](../005-bundle-format/spec.md), the chart in [spec 016](../016-helm-and-compose/spec.md).

Agreed (Andreas, 2027-01-01): the direction and the phase V1. Named fields stay the rule. A way out exists for the platform and never for a group. `spg` applies it when it renders, so the agent and Helm values carry the result and are no source of settings. Everything else in this spec is a proposal.

Statements are marked. **Tested** means tried on 2027-01-01 with Envoy 1.40.2 and an `spg` built from `main` (d091cb94): a gateway with two groups, rendered by `spg`, ran from its files under `/etc/envoy/generated` with the bootstrap of `spg workload render` and a drain time of 8 seconds. A script merged a fragment into a rendered file by the rules of this spec and replaced the file by renaming, as the agent does. **Documented** refers to the documentation or source of a project. **Assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| R-16 | Envoy settings without a field of their own | the field `envoy.raw` of the `Gateway` | V1 |
| G-03 | Environments override values only | a `GatewayOverride` changes a fragment like every value | V1 |
| G-05 | Mandatory platform policies that teams cannot remove | a group never writes a fragment, and no fragment reaches a route or a policy | V1 |
| R-05 | Last valid configuration stays active on errors | a fragment that Envoy refuses changes nothing | V1 |
| R-10 | Admin interface only via Unix socket | protected, see Protected fields | V1 |

## Scope

In scope: where a setting of Envoy belongs, the field `envoy.raw`, the form of a fragment and how it is merged, the fields no fragment may name, the checks, the findings, and what a change costs.

Out of scope:

- **New named fields.** Each is a change of the spec that owns its place. [Spec 021](../021-backend-connections/spec.md) proposes the adapter `spg.upstream` for the settings of a backend, next to `spg.route`; its first field limits the age of a connection (T-12). Circuit breakers and outlier detection (T-06) are expected as further fields of it (assessed; no spec yet).
- **Routes, virtual hosts and HTTP filters.** What a route does is a policy (spec 003). A native filter without an adapter needs an adapter, or it is a custom policy ([spec 019](../019-external-policies/spec.md)).
- **A fragment in a group,** and a patch by the agent or by Helm values. See Alternatives considered.
- `spg workload verify` (C-10).

## Where a setting belongs

| Place | Examples | Source | Named today | Takes effect with |
| --- | --- | --- | --- | --- |
| Arguments and bootstrap | drain strategy, runtime values, statistics, overload thresholds | `Gateway` | `drainTime`, `listener.maxConnections`, `resources.envoy` | a rollout |
| Public listener | timeouts, header limits, HTTP/2, PROXY protocol | `Gateway` | `listener.port`, `listener.trustedProxies` | the bundle |
| Listener of a group | stream timeouts, header limits, protocol upgrades | `spg` | – | the bundle |
| Cluster of an API | connect timeout, circuit breakers, keepalive | the group | `upstream`, `upstreamTls` | the bundle |
| Route | timeout, retries, rewrite | the group | a policy with the adapter `spg.route` | the bundle, the route file only |

1. **A named field is the rule.** A setting that many gateways need gets a field of Symplegate: a name, a default, a check and a test. The pod and the listeners take fields in the `Gateway`. A route and a backend take a policy, because a policy already has what such a setting needs: the platform sets a default with a binding, limits the values in the `configSchema`, forbids it, and a group changes it per environment.
2. **A fragment is the exception.** It serves the setting that one platform needs and Symplegate has no field for, or not yet.
3. **A fragment never replaces a field.** What a named field sets is protected, see Protected fields.

Everything else stays fixed as specs 003 and 011 write it.

## The field `envoy.raw`

```yaml
# platform/gateways/main.yaml
apiVersion: symplegate.org/v1alpha1
kind: Gateway
metadata: { name: main }
spec:
  envoy:
    raw:
      arguments:
        drain-strategy: immediate
      runtime:
        envoy.reloadable_features.<flag>: false    # a feature flag of the Envoy release
      bootstrap:
        stats_flush_interval: 10s
      publicListener:
        listener:
          listener_filters:
            - name: envoy.filters.listener.proxy_protocol
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.listener.proxy_protocol.v3.ProxyProtocol
        httpConnectionManager:
          request_headers_timeout: 30s
      allGroups:
        httpConnectionManager:
          stream_idle_timeout: 600s
        cluster:
          upstream_connection_options: { tcp_keepalive: { keepalive_time: 60 } }
      groups:
        sales/orders:
          httpConnectionManager:
            upgrade_configs: [{ upgrade_type: websocket }]
          apis:
            orders:
              cluster:
                circuit_breakers: { thresholds: [{ max_connections: 50, max_pending_requests: 10 }] }
```

| Key | Content | Merged into | Takes effect with |
| --- | --- | --- | --- |
| `arguments` | a map from an option of Envoy to its value, see Arguments | Envoy's arguments, behind those of spec 011 | a rollout |
| `runtime` | a map from a runtime key to a string, a number or a boolean, see Runtime | a static runtime layer `raw` of the bootstrap | a rollout |
| `bootstrap` | a fragment of `envoy.config.bootstrap.v3.Bootstrap` | the bootstrap of spec 011 | a rollout |
| `publicListener.listener` | a fragment of `envoy.config.listener.v3.Listener` | the listener `spg---ingress` | the bundle |
| `publicListener.httpConnectionManager` | a fragment of `HttpConnectionManager` | the HCM of that listener | the bundle |
| `allGroups.listener`, `allGroups.httpConnectionManager` | the same two kinds | the listener of every group, and its HCM | the bundle |
| `allGroups.cluster` | a fragment of `envoy.config.cluster.v3.Cluster` | the cluster `upstream---<group>---<api>` of every API | the bundle |
| `groups.<group path>.listener`, `.httpConnectionManager`, `.cluster` | the same three kinds | the listener and HCM of this group, and the clusters of its APIs | the bundle |
| `groups.<group path>.apis.<api>.cluster` | a fragment of `Cluster` | the cluster of this API | the bundle |

- **Platform only.** `Gateway` and `GatewayOverride` are platform kinds (spec 011), so a fragment lies where the platform team approves changes. No field of a `Group` takes one.
- **Per environment and bundle.** A `GatewayOverride` changes `raw` like every other value: maps are merged, single values and lists are replaced, and `null` is not allowed. An override can therefore add and change a fragment, but not remove one.
- **More specific wins.** `allGroups` is merged first, then `groups.<group path>`, then `apis.<api>`.
- **A key of `groups` names one group,** by its path. The groups below it have keys of their own. A path or an API that does not exist is `REF_NOT_FOUND`. A group that this gateway or bundle does not serve has no effect, like a service in `resources.services` that does not run for a bundle (spec 011).
- **Nothing else takes a fragment:** no route file, and no cluster `hcm---…`, `service---…` or `remote---…`.
- **Every slice gets the same fragments** (spec 002, Time slices).

## Fragments

- **Form.** A fragment is a YAML map in the field names of Envoy's proto files, as the rendered files write them (spec 003, Form of the files): `stream_idle_timeout`, not `streamIdleTimeout`. A duration is written as seconds (`600s`), an enum value by its name, and a message inside an `Any` with its `"@type"`.
- **Merge.** A map is merged into the map it meets, key by key. A single value and a list replace what is there. A map with an `@type` replaces a map with another `@type`. These are the rules of an override, so there is one rule to learn.
- **A list is replaced as a whole.** Whoever sets `overload_manager.actions` writes the two actions of spec 011 again if they shall stay.
- **The fragment wins.** Where `spg` and a fragment set the same field, the result has the value of the fragment. `stream_idle_timeout: 600s` replaces the 300 seconds of spec 003.
- **The Envoy API is that of `spg`.** `spg` knows the fields and types of the Envoy API it was built with, today that of 1.40. A field of a newer Envoy, and a type outside this API, are unknown to it and therefore errors, also if the image of the gateway is newer.
- **The result is written like everything else:** canonical YAML, and the same input gives the same bytes (spec 003).

## Protected fields

A fragment that names one of these fields is `GATEWAY_RAW_PROTECTED`, whatever value it gives.

| Fragment of | Protected | Why |
| --- | --- | --- |
| `Bootstrap` | `node`, `admin`, `dynamic_resources` | the agent reads the admin socket, and Envoy the files that the agent writes (spec 004) |
| | `layered_runtime` | `runtime` is the key for runtime values, see Runtime |
| | `bootstrap_extensions` | a list that must keep the internal listeners (spec 003) |
| | `overload_manager.resource_monitors` | a list that carries `listener.maxConnections` and the memory of Envoy (spec 011) |
| | `static_resources`, except `clusters` | a static listener would pass by every policy, and a static secret would be a secret in Git (S-01) |
| `Listener` | `name`, `address`, `internal_listener` | what the listener is; the port is `listener.port` |
| | `filter_chains`, `default_filter_chain`, `filter_chain_matcher` | one filter chain with one HCM; its settings are `httpConnectionManager` |
| `HttpConnectionManager` | `stat_prefix`, `rds`, `route_config`, `scoped_routes`, `http_filters` | the routes and the slots of the policies (spec 003) |
| | `access_log`, `local_reply_config` | the access log and the error format (O-01, O-08) |
| | `use_remote_address`, `xff_num_trusted_hops`, `original_ip_detection_extensions` | the address of the client, on which IP lists rely; `listener.trustedProxies` sets it |
| | `normalize_path`, `merge_slashes`, `path_with_escaped_slashes_action`, `strip_any_host_port` | a request could otherwise avoid the policies of a route (spec 003) |
| `Cluster` | `name`, `type`, `cluster_type`, `load_assignment`, `eds_cluster_config` | the address of a backend is the `upstream` of its API |
| | `transport_socket`, `transport_socket_matches` | TLS towards a backend is `upstreamTls` |

- **A static cluster** in `bootstrap.static_resources.clusters` serves what a fragment refers to, for example a collector for traces or a sink for statistics. Its name must not contain `---`, which every cluster of `spg` has (spec 003, Names). Otherwise it is `GATEWAY_RAW_PROTECTED`.
- **The list protects what no gateway works without and what a named field owns.** It does not make a fragment safe. `codec_type: HTTP2` in the HCM of a group passes every check, and every request to the group then gets `503 upstream_unavailable`, because the hairpin speaks HTTP/1.1 (tested).
- **Outlier detection in a `cluster` fragment** is another such case. With `always_eject_one_host: true` and a panic threshold of 0, Envoy ejects the only host of a backend behind a Service address, and every request to the API gets `503` for 40 seconds (tested, [spec 021](../021-backend-connections/spec.md), What T-06 must keep).
- **The age of a connection** joins the table with the adapter `spg.upstream` (spec 021): `common_http_protocol_options.max_connection_duration` in the `HttpProtocolOptions` of an API's cluster is then `connection.maxAge`.
- **Whoever needs a protected field changed** needs a named field, which is a change of spec 003 or 011.

## Arguments

`arguments` is a map, so an override can change one option. The key is the option without its dashes. `spg` writes the options behind its own arguments, sorted by name.

| Option | Value | Envoy gets |
| --- | --- | --- |
| `drain-strategy` | `gradual` or `immediate` | `--drain-strategy immediate` |
| `component-log-level` | a string of `<component>:<level>`, several joined with `,` | the string |
| `service-zone` | a string | the string |
| `disable-extensions` | a list of extension names | the names joined with `,` |
| `stats-tag` | a list of `<tag>:<value>` | the option once per item |
| `file-flush-min-size-kb` | an integer from 1 | the number |

Every other option is `GATEWAY_RAW_PROTECTED`. The list is short on purpose:

- **An option that `spg` writes itself** would stand twice, and Envoy does not start then ("Argument already set!", tested). These are `-c`, `--concurrency`, `--drain-time-s`, `--file-flush-interval-msec` and `--disable-hot-restart`. `drainTime` and `resources.envoy.cpu` set two of them.
- **`--config-yaml` replaces any field of the bootstrap,** also a protected one. With it, the admin interface answered on a TCP port and the socket was missing (tested), so the agent would see nothing.
- **The log options** (`--log-level`, `--log-path`, `--log-format`) would change or drop the lines of Wasm policies, which pass through Envoy's log (spec 011, Envoy bootstrap).
- **The rest** concerns hot restart, another mode, or unknown fields that Envoy would then accept.

`spg` checks the form of a value and nothing more. Envoy refuses a component or an extension that it does not know when it starts. The new pod then does not become ready, and the old ones keep serving (assessed).

## Runtime

`runtime` holds keys of Envoy's runtime, for example a feature flag of a release. `spg` writes them as a static layer `raw` in front of its own layer `spg`. A later layer wins: with `re2.max_program_size.error_level: 50` in `raw`, Envoy kept the 1000 of spec 011 (tested). A fragment can therefore not lower what `spg` needs.

- A key is a string without a map below it. A value is a string, a number or a boolean.
- Envoy starts with a flag that it does not know and writes one line to its log, which says that a later version will treat it as invalid configuration (tested with 1.40.2). `spg` does not know the keys either and accepts every name.

## Checks

A fragment passes four checks, in this order. The first three belong to `spg validate`, `spg render` and `spg workload render`.

1. **The field itself.** `raw` has only the keys of the table, each in its form; anything else is `SCHEMA`.
2. **Names and forms.** Every key of a fragment must be a field of its message in the Envoy API of `spg`, every `@type` a type of that API, and every value must have the form of its field. Otherwise it is `GATEWAY_RAW_FIELD`. `spg` checks this itself, because Envoy accepts a watched file with an unknown field and only writes a warning; the field then has no effect (tested). A protected field is `GATEWAY_RAW_PROTECTED`.
3. **Envoy's rules for a field.** The merged resource must keep the rules that Envoy's API states, for example `max_request_headers_kb` up to 8192. Otherwise it is `GATEWAY_RAW_INVALID`.
4. **Envoy.** The check file of `spg render --validation-dir` (spec 003) holds the merged listeners and clusters. It also holds the bootstrap as `spg workload render` writes it, with `runtime` and the fragment `bootstrap`, in place of the one runtime value it holds today. `envoy --mode validate` then checks what will run. It finds what the types cannot show (all tested): a type that the image does not contain, a log format with an unknown command, `codec_type: HTTP3` on a listener without QUIC, `socket_options` on the listener of a group, the same upgrade type twice, and `lb_policy: CLUSTER_PROVIDED` on a cluster that provides none. A sink for statistics was refused because the check file of today has no `node`, which is why the file takes the whole bootstrap. In a check file Envoy also refuses an unknown field (tested).

   It does not find everything. A tracing provider that names a cluster which nothing defines passed (tested).

No check shows what a setting does to traffic. The platform tries a fragment in a test environment first.

**`GATEWAY_RAW`.** A gateway with a fragment gets one finding of the severity `info`, at the key `raw`, which names the keys that are set. A report and a review then show that this gateway runs with settings that the tests of Symplegate do not cover. It is no warning, because `spg validate --strict` would then fail for every such gateway (spec 001).

## What a change costs

A change of `arguments`, `runtime` or `bootstrap` changes the workload, so it is a rollout (spec 011, Rollout and bundle). A change of any other key changes only `lds.yaml` or `cds.yaml` in the bundle, and the agent applies it like every other change (spec 004).

| Changed fragment | Envoy | Streams that run | New requests |
| --- | --- | --- | --- |
| `httpConnectionManager` of a group | replaces the filter chain of this listener in place | that of this group ended 10 s later; that of the other group finished | 70 of 70 to this group succeeded |
| `httpConnectionManager` of the public listener | the same, on the public listener | the stream through the gateway ended 9 s later | 60 of 60 succeeded |
| `listener` of the public listener | replaces the listener and drains the old one | the stream through the gateway ended 8 s later | 75 of 75 succeeded |
| `cluster` | replaces the cluster | a stream to this backend finished | 60 of 60 succeeded |

All four rows are tested, with `drainTime: 8s`.

- **A changed listener ends its streams after `drainTime`.** This is the cost spec 003 names for every change of a listener. A fragment in `allGroups` changes the listener of every group at once: the streams of both groups ended 9 s later (tested). One in `publicListener` ends every stream of the gateway.
- **Adding a group costs nothing more.** Its listener is new and holds the fragments from the start.
- **A fragment that Envoy refuses changes nothing.** Envoy keeps the listener or cluster it has, and the agent goes back (spec 004, Rollback) (assessed for a fragment; spec 004 tested it for a refused file).
- **Workload first,** if a fragment of a listener or a cluster names a static cluster of `bootstrap`. If the bundle comes first, Envoy refuses the resource until the rollout is done (assessed).

## Three settings that work this way

Each was tried as a fragment (tested). Each has no field today.

- **PROXY protocol.** Spec 003 leaves it open for load balancers without `X-Forwarded-For`. With the `listener_filters` of the example above and `listener.trustedProxies: 0`, the backend got the address of the PROXY header in `x-forwarded-for`. Envoy then closes a connection that sends no such header.
- **WebSocket** (X-07). Without a fragment a request to switch the protocol gets `403`. With `upgrade_configs: [{ upgrade_type: websocket }]` in the HCM of the public listener and of the group, the backend answered `101` and the connection carried data in both directions. With the group alone it stays `403`, because the public listener refuses first.
- **Limits and keepalive of a backend.** `connect_timeout`, `circuit_breakers` and `upstream_connection_options.tcp_keepalive` in a `cluster` fragment appeared in Envoy's list of clusters.

## What a fragment puts at risk

- **The tests of Symplegate do not cover it.** Every statement that specs 003, 004 and 011 mark as tested was tried without a fragment.
- **A new Envoy can end a field.** `spg` then reports `GATEWAY_RAW_FIELD` when it is built for that version, before a gateway runs it. Istio says the same about its `EnvoyFilter`: such configuration "should be carefully monitored across Istio proxy version upgrades" (documented, [envoy_filter.proto](https://github.com/istio/api/blob/master/networking/v1alpha3/envoy_filter.proto)).
- **A new `spg` can protect a field,** because it got a named field. The release notes say so, and the finding names the field to use.
- **A fragment can send data elsewhere.** An access log at a listener or a sink for statistics names its own target. Envoy Gateway ships its `EnvoyPatchPolicy` switched off and warns that it lets a user "inject arbitrary configuration" (documented, [envoy-patch-policy.md](https://github.com/envoyproxy/gateway/blob/main/site/content/en/latest/tasks/extensibility/envoy-patch-policy.md)). Here the fragment lies in a platform file, and whoever approves platform files approves it.

## Findings

| Code | Severity | Command | Rule |
| --- | --- | --- | --- |
| `GATEWAY_RAW` | info | all | the gateway has a fragment, an argument or a runtime value in `envoy.raw` |
| `GATEWAY_RAW_FIELD` | error | all | a fragment names a field or a type that the Envoy API of `spg` does not have, or gives a value of another form |
| `GATEWAY_RAW_PROTECTED` | error | all | a fragment names a protected field, `arguments` an option that is not accepted, or a static cluster has `---` in its name |
| `GATEWAY_RAW_INVALID` | error | all | a merged resource breaks a rule of Envoy's API |

- "all" means `validate`, `render` and `workload render`, as in spec 011. Each code runs like the rules marked "gateway" there: once on the `Gateway` as it is, and once per environment and bundle on the merged result.
- `GATEWAY_RAW_FIELD` and `GATEWAY_RAW_PROTECTED` point to the key of the field, in the resource that sets it. The message names the message of Envoy and, for a protected field, the named field that sets it, if there is one.
- `GATEWAY_RAW_INVALID` points to the key of the fragment, for example `httpConnectionManager`. The message names the field and the rule.
- One fragment gives one finding per field. A fragment with `GATEWAY_RAW_FIELD` or `GATEWAY_RAW_PROTECTED` is not merged, so it gets no `GATEWAY_RAW_INVALID`.
- `spg workload render` reports what concerns `arguments`, `runtime` and `bootstrap`, and `spg render` everything.

## Acceptance criteria

1. The `Gateway` of the example renders. The listener `spg---ingress` has the listener filter and `request_headers_timeout: 30s`, the HCM of every group has `stream_idle_timeout: 600s`, the HCM of `sales/orders` has `upgrade_configs` as well, every upstream cluster has the keepalive, and only `upstream---sales--orders---orders` has the thresholds. Two runs give identical bytes.
2. `spg workload render` for the same `Gateway` writes `--drain-strategy immediate` behind its own arguments, the layer `raw` in front of the layer `spg`, and `stats_flush_interval` in the bootstrap. Without `arguments`, `runtime` and `bootstrap` its output is the same, byte by byte, as without `raw`.
3. A `Gateway` without `raw`, and one with `raw: {}`, give the files of today, byte by byte.
4. A `GatewayOverride` for `prod` with another `stream_idle_timeout` changes only the files of `prod`. `raw: null` in it is `SCHEMA`.
5. `stream_idle_timeoutt`, `streamIdleTimeout`, an `@type` that the API does not have and `stream_idle_timeout: { seconds: 5 }` each give `GATEWAY_RAW_FIELD` at their key.
6. Each field of the table Protected fields gives `GATEWAY_RAW_PROTECTED`, and so do `arguments: { config-yaml: … }`, `arguments: { drain-time-s: "20" }` and a static cluster `upstream---x`.
7. `max_request_headers_kb: 999999` gives `GATEWAY_RAW_INVALID`.
8. `groups.slaes` gives `REF_NOT_FOUND`. A fragment for a group that the bundle does not contain changes no file of that bundle.
9. A gateway with a fragment gives `GATEWAY_RAW` once, and `spg validate --strict` ends with exit code 0.
10. `envoy --mode validate` accepts the check file of the example, and the file holds `node` and the layer `raw`. With `lb_policy: CLUSTER_PROVIDED` in a `cluster` fragment, Envoy refuses it.
11. With Envoy: a changed `httpConnectionManager` of one group ends a stream of this group after `drainTime` and leaves a stream of another group alone; requests succeed during the change.
12. With Envoy: the three settings of the section above work as it says.
13. With `re2.max_program_size.error_level: 50` in `runtime`, Envoy still loads a route whose expression needs the 1000 of spec 011.
14. Every finding has at least one test case.

## Alternatives considered

| Question | Option | Why not |
| --- | --- | --- |
| Where a setting is written | an option of the reference chart, in Helm values | it reaches only the bootstrap and the arguments, it is missing with Compose, Kustomize and the fragment of containers, and it passes by the review of the configuration repository; spec 016 states that no value of the platform changes a container |
| | a patch on the output of `spg workload render` | possible today, and spec 011 names it for exceptions of the hardening; but the bootstrap is one JSON text in a variable, and listeners and clusters lie in the bundle, whose manifest holds the hash of every file (spec 005) |
| Who applies it | the agent, when it writes the files | Envoy in the pipeline would check another configuration than the one that runs, and the signed bundle would no longer say what a gateway does |
| The form | JSON Patch (RFC 6902), as Envoy Gateway takes it | it can add to a list, but it names an entry by its position; a later `spg` that writes one more entry moves every position behind it |
| | a patch of any resource by its name | it reaches routes and slots, and then no rule of spec 002 about required policies holds |
| | a whole bootstrap, as Envoy Gateway allows with `Replace` | the agent and the renderer need their part of it |
| Who may write it | a group, for its own listener and clusters | a fragment can switch off what the platform requires, and a group file is approved by the team itself |
| How visible it is | a warning on every run | `--strict` would fail every pipeline of such a gateway |
| Arguments | a free list | `--config-yaml` and an option that stands twice (both tested) |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | R-16, open decision 34, the row of the bootstrap and the sentence on configuration maintained by hand | in this pull request |
| 011 | `envoy.raw` in the table of the `Gateway`, not accepted before V1 | in this pull request |
| 003 | pointers under Listeners and hairpin and under Clusters; the open question on the PROXY protocol | in this pull request |
| 001 | schemas of `Gateway` and `GatewayOverride`: `envoy.raw` | with the implementation |
| 003 | the renderer merges the fragments; the check file holds the bootstrap; the four findings for `validate` and `render` | with the implementation |
| 011 | the bootstrap and the arguments take `arguments`, `runtime` and `bootstrap`; of the keys of `raw`, only these three cause a rollout; the four findings | with the implementation |
| 012 | a guide for the platform team, "Set an Envoy option that has no field", and `envoy.raw` in the reference of the `Gateway` | with the implementation |
| 004, 005, 016 | none | – |

## Open questions

1. **The phase.** Decided (Andreas, 2027-01-01): V1. The MVP proves the model first, and a fragment binds a platform to what `spg` renders, which still moves before `v0.1.0`. In the MVP it would give WebSocket and the PROXY protocol before they have fields.
2. **Should the manifest say that a bundle holds fragments?** The agent could show it in its status. Today only the `Gateway` in Git shows it.
3. **TLS towards a backend** is protected as a whole. Cipher suites or a minimum version would need a field in `upstreamTls`.
4. **`--reject-unknown-dynamic-fields`.** With it Envoy would refuse a watched file with an unknown field instead of warning. It would be an argument of spec 011 for every gateway, not a fragment.
5. **Routes.** No fragment reaches a route. Traffic mirroring (T-09) or a hash policy would need a field of `spg.route` or a fragment for routes; nobody has asked yet.
