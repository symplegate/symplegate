# 021 Backend connections

Status: draft

Envoy keeps its connections to a backend open and uses them again. When Kubernetes takes an instance of the backend away, these connections stay with that instance for as long as it lives. This spec says what a caller sees then, what a backend does so that no request fails, and it adds a policy with which the gateway limits the age of its connections.

Background: [docs/concept.md](../../docs/concept.md), T-06, T-12 and open decision 35. The clusters of the backends are in [spec 003](../003-renderer/spec.md), policies and their chains in [spec 002](../002-policy-resolution/spec.md), where a setting of Envoy belongs in [spec 020](../020-envoy-settings/spec.md), the pages of the site in [spec 012](../012-documentation-site/spec.md).

Asked (Andreas, 2027-01-02): he had seen a gateway on Envoy answer with errors for 30 or 60 seconds, every time a backend was scaled down in Kubernetes. Callers that reached the backend through Kubernetes alone saw none. He asked whether Symplegate does the same, and then for this spec with three parts: a guide for the teams that run backends, a field that limits the age of a connection, and a rule for T-06. Everything else in this spec is a proposal.

Statements are marked. **Tested** means tried on 2027-01-02 with Envoy 1.40.2 and no Kubernetes, in the stand that Test stand describes. **Documented** refers to the documentation or source of a project. **Assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| T-12 | Limit the age of the connections to a backend | the adapter `spg.upstream` with `connection.maxAge` | V1 (proposal) |
| T-06 | Circuit breaker and outlier detection | only where their settings go, and what outlier detection must never do | V1 |
| D-01 | Documentation website for users | the guide "Remove backend instances without failed requests" | MVP (proposal) |

## Scope

In scope: what happens to requests when an instance of a backend goes away, what a backend does about it, the adapter `spg.upstream` with its first field, how a setting of a cluster comes from the chains of the routes, and the rule for T-06.

Out of scope:

- **Circuit breakers and outlier detection themselves** (T-06): their fields, defaults and tests.
- **Retries.** They are `retries` of `spg.route` (spec 003).
- **Health checks** of the gateway against a backend, and instances read from the Kubernetes API. See Alternatives considered.
- **Pods of the gateway that go away.** Envoy drains its own listeners for `drainTime` (spec 011).
- **HTTP/2 towards a backend** (spec 003, Scope). One HTTP/2 connection carries every request, so the rules of this spec will count more there.

## Test stand

A hand-written Envoy configuration with one listener, one route and one cluster. The cluster has the fields that `spg` renders for an `upstream` without TLS: `type: STRICT_DNS`, `dns_lookup_family: V4_PREFERRED` and `connect_timeout: 5s`. The route has `timeout: 15s` and no retries. The hairpin of spec 003 is left out, because it does not touch the connections to a backend.

- **Instances.** Three HTTP servers on three addresses stand for three pods. Each answers after 20 ms.
- **A Service address.** The host of the cluster resolves to one address. iptables rules with the match `statistic` send each new connection to one instance, as kube-proxy does in its iptables mode. The rules are replaced in one step, with `iptables-restore`.
- **Instance addresses.** The host resolves to the three addresses, as the name of a headless Service does. A DNS server answers with a TTL of 5 seconds, the default of CoreDNS for Kubernetes (documented, [kubernetes plugin](https://coredns.io/plugins/kubernetes/)).
- **Load.** A client keeps 20 connections to Envoy and sends about 380 requests per second.
- **The event.** After 10 seconds one instance leaves the rules or the DNS answer, and it stops as the tables below say.

What this stand cannot show is marked as assessed: the details of kube-proxy, other data planes such as IPVS or eBPF, and DNS caches between CoreDNS and Envoy. Acceptance criterion 1 repeats the main cases in a cluster.

## What happens when an instance goes away

Kubernetes takes an instance away when it scales a backend down, rolls out a new version or drains a node. What follows depends on what the `upstream` of the API names.

### The host resolves to one address

This is the usual case: `upstream` names a Service, and the Service has a cluster IP.

- **Envoy sees one host.** It never learns that an instance is gone (tested: the cluster kept one member in every run).
- **Kubernetes chooses the instance when a connection opens,** not per request (documented, [Virtual IPs and Service Proxies](https://kubernetes.io/docs/reference/networking/virtual-ips/)). An instance that is terminating gets no new connection while others are left (documented, [EndpointSlices](https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/), Conditions).
- **An open connection stays with its instance** until one side closes it (tested with the iptables rules; assessed for a cluster).
- **Envoy closes no connection by itself.** A connection without requests lives for one hour, and one in use has no limit (documented, [protocol.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto), `idle_timeout` and `max_connection_duration`). `spg` sets neither (spec 003, Clusters).

So the instance keeps its share of the requests for as long as it lives. What a caller gets depends on how the instance ends (all tested):

| The instance, once removed | What callers got |
| --- | --- |
| closes its connections on SIGTERM, here with `Shutdown` of Go's HTTP server | nothing: no request failed, in two runs of about 9,300 requests each |
| exits at once | `503` for the requests in flight: 0 to 4 per run |
| serves on for 20 seconds and is killed then | its full share of the requests for the 20 seconds, in three runs; at the kill 0 or 1 `503` |
| answers `404` for 15 seconds, then exits | `404` for 15 seconds, 2,232 times, then 8 times `503` |
| vanishes without closing, its packets dropped | one request per open connection hung for the 15 seconds of the route and got `504`: 9 requests |

- **A `404` comes from the backend.** Envoy passes it on; its access log shows `via_upstream` as the detail. An application that has removed its handlers while its server still accepts answers this way (assessed).
- **A `503` or `504` comes from Envoy.** The details were `upstream_reset_before_response_started{connection_termination}` and `response_timeout`, which a rendered gateway answers with the codes `upstream_unavailable` and `upstream_timeout` (spec 003).
- **The errors last as long as the instance lives** after Kubernetes removed it. Kubernetes kills a pod 30 seconds after it began to stop it, unless `terminationGracePeriodSeconds` says otherwise (documented, [Pod Lifecycle](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#pod-termination)).
- **A sleep in `preStop` does not help here.** The instance serves on, and Envoy keeps sending.
- **Envoy is not the cause.** The same client without Envoy, with its connections kept open, got `404` 2,023 times in the 15 seconds. With a new connection per request it got none. A test with `curl` opens a connection per request and so sees nothing. A gateway shows it most, because it carries the requests of all callers over few connections that never fall idle (assessed).

### The host resolves to the instances

`upstream` names a headless Service, or any name whose DNS answer lists the instances.

- **Envoy has one host per instance** and asks DNS again every 5 seconds (documented, [Service discovery](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/service_discovery), `dns_refresh_rate`). `spg` keeps this default (spec 003, Clusters).
- **An instance that left the answer gets no new request.** Envoy closes its connections once their requests have ended (documented, same page; tested: no request failed at that moment).
- **A resolution that fails keeps the hosts** (documented, same page).

| The instance, once removed | What callers got |
| --- | --- |
| stops accepting at once | `503` for every third request, until Envoy asked DNS again: 4.9 seconds, 721 requests |
| serves on for 20 seconds | nothing: Envoy dropped the host 4.8 seconds after DNS changed |

- **Retries halve the errors.** With `retries: { max: 1 }` of `spg.route`, 376 requests failed instead of 721. Envoy allows 3 retries at the same time for a cluster (documented, [circuit_breaker.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/circuit_breaker.proto), `max_retries`), which stopped 264. For 104 the retry met the removed instance again.
- **In a cluster the window is longer** than in the stand: a DNS cache on the node adds its own time (assessed).

## What a backend does

These rules are the content of the guide. They need nothing from `spg`.

1. **Behind a Service address, close the connections first.** On SIGTERM the server answers the requests in flight with `Connection: close`, closes the connections without a request and stops accepting. Only then does the application shut down. No request failed this way (tested). Most HTTP servers have this as their graceful shutdown. A request that Envoy sends in the instant the server closes an unused connection can still fail; no run showed it (assessed).
2. **With instance addresses in DNS, serve on first.** The instance serves for about 15 seconds after SIGTERM, for example with a sleep in `preStop`, and then closes as in rule 1. 5 seconds are Envoy's refresh, the rest is for DNS caches (assessed).
3. **Give the pod time for both.** `terminationGracePeriodSeconds` is longer than the sleep plus the longest request. The time of a `preStop` hook counts against it (documented, [Container Lifecycle Hooks](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/)).
4. **Test with connections that stay open.** A load tool with keep-alive against the Service shows what the gateway will see. A tool that opens a connection per request shows nothing.

### The guide

| Title | Remove backend instances without failed requests |
| --- | --- |
| Path | `docs/guides/api-teams/remove-backend-instances` |
| Type | guide |
| Reader | API team |
| Result | The team scales its backend down or rolls out a new version, and no caller gets an error. |
| Steps | find out what the `upstream` resolves to; close connections on SIGTERM; with instance addresses, serve on first; set the grace period; from V1, limit the age of the connections with a policy |
| Check | a load tool with keep-alive through the gateway while the backend scales down; the access log of the gateway shows no `503` and no answer of a removed instance |

The page is written with the cluster test of criterion 1, which proves its steps in Kubernetes. Spec 012 gets its row in the list of pages in the same change. The step about the policy joins with the adapter.

## The adapter `spg.upstream`

A policy sets what the gateway does with its connections to a backend. This is the place that spec 020 names for a setting of a backend: the platform sets a default with a binding, limits the values in the `configSchema`, and a group tightens it.

```yaml
# platform/policy-definitions/backend-connections/1.0.0.yaml
apiVersion: symplegate.org/v1alpha1
kind: PolicyDefinition
metadata: { name: backend-connections, version: 1.0.0 }
spec:
  interface:
    category: traffic
    directions: [request]
    defaultPhase: { request: custom }
    capabilities: []
    configSchema:
      type: object
      additionalProperties: false
      properties:
        connection:
          type: object
          additionalProperties: false
          properties:
            maxAge: { type: string, x-type: duration, x-merge: min }
  implementation: { type: envoy, filter: spg.upstream }
```

```yaml
# platform/policy-bindings/backend-connections.yaml: every API, 30 seconds
apiVersion: symplegate.org/v1alpha1
kind: PolicyBinding
metadata: { name: backend-connections }
spec:
  selector: {}
  require:
    - ref: backend-connections@1
      config: { connection: { maxAge: 30s } }
  reason: No connection outlives a removed instance for long
```

```yaml
# groups/sales/orders/group.yaml, excerpt: this API tightens it
apis:
  orders:
    upstream: http://orders.sales.svc.cluster.local:8080
    policies:
      - ref: backend-connections@1
        config: { connection: { maxAge: 10s } }
```

| Option | Required | Value | Effect |
| --- | --- | --- | --- |
| `connection.maxAge` | no | a duration in whole seconds, minutes or hours, from `1s` | Envoy closes a connection to the backend of the API once it is this old |

- **The adapter has the direction `request`** and no slot, like `spg.route` (spec 003, Adapters).
- **Its schema** is `schemas/adapters/spg.upstream.json`. It accepts `connection` with `maxAge` and nothing else. Like that of `spg.route` it refuses an empty configuration, and an empty `connection` too.
- **`x-merge: min`** in the definition lets a lower level shorten the age and never lengthen it (spec 002, Merging configuration). The adapter does not require the mark.
- **The catalog ships no definition for it,** as it ships none for `spg.route`. See Open questions.

### What it renders

```yaml
# envoy/cds.yaml, excerpt
- name: upstream---sales--orders---orders
  type: STRICT_DNS
  connect_timeout: 5s
  typed_extension_protocol_options:
    envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
      "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
      common_http_protocol_options: { max_connection_duration: 10s }
      explicit_http_config: { http_protocol_options: {} }
```

- **Only the cluster of the API changes.** No route file and no listener does, so a changed age ends no stream (spec 020 tested this for a changed cluster).
- **Without the policy the cluster is that of today,** byte by byte.
- **`explicit_http_config`** states HTTP/1.1, which `spg` speaks to a backend (spec 003, Clusters). Envoy requires the field next to the common options (documented, [http_protocol_options.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/upstreams/http/v3/http_protocol_options.proto)).

### What it does

Tested with the cluster above and an age of 8 seconds, behind a Service address, with an instance that answered `404` for 15 seconds:

- **The errors ended with the age.** Callers got `404` for 6.0 seconds, 565 times, instead of 15 seconds and 2,232 times. Then the connections that were open at the removal were 8 seconds old, and the new ones went to the instances that stayed.
- **Closing by age fails no request.** Envoy closed 80 connections in 32 seconds, each after its request had ended.
- **Connections that open together close together.** All 20 were replaced in the same instant, every 8 seconds. Envoy's `max_connection_duration_jitter` would spread them, but so far it applies only to connections from clients (documented, [protocol.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto)).

What follows from it:

- **The age limits the errors, it does not prevent them.** An instance that serves badly still gets requests until the connections to it are too old. Only the backend prevents the errors (What a backend does, rule 1).
- **The errors last for the age at most,** and no longer than the instance lives. An age of 10 seconds cuts the 30 seconds of Kubernetes to 10 or less. An age of 60 seconds changes nothing there.
- **It also clears a lost instance.** After a node fails, Envoy closes an unused connection to it when it is too old, before a request meets it (assessed).
- **It costs connections.** Every connection is opened again once per age, with `https` with a TLS handshake. At 10 seconds and 20 connections these are two handshakes per second (assessed).
- **With instance addresses it adds little.** Envoy drops a removed instance after its DNS refresh anyway.

## Settings of a cluster

A policy belongs to the chain of a route (spec 002). A cluster belongs to an API: all its routes share `upstream---<group>---<api>`. So the chains must agree.

- **Within one chain,** two instances that set the same field of the cluster are `RENDER_CONFLICT`, also with equal values, as for a field of the route (spec 003, Route features).
- **Across the chains of an API,** the chain of every declared route must give the same value for a field as the chain of the default route, or none where that one gives none. Another value is `RENDER_CONFLICT`.
- **So a route cannot change a setting of the cluster.** An entry of a route that tightens it, a `drop` and an exemption whose `scope` names routes each make the route differ. The entry belongs to the API or to a binding.
- **A field no chain sets** is left out of the cluster.
- **The rule runs per API, environment and slice,** like `RENDER_CONFLICT` today. Every slice renders the value of its chains.

The settings of T-06 will follow the same rule.

## What T-06 must keep

T-06 has no spec yet. Two things are settled here, because the tests of this spec showed them.

1. **The fields of T-06 join `spg.upstream`.** Circuit breakers and outlier detection are settings of the cluster, like `connection.maxAge`. A definition can offer them together or one by one, since a `configSchema` may offer less than the adapter accepts (spec 003, Adapters).
2. **Outlier detection never ejects the only host of a cluster.** Behind a Service address the cluster has one host, which is the whole backend.

Tested behind a Service address, with one of three instances answering `503` for 15 seconds:

| Cluster | What happened |
| --- | --- |
| `outlier_detection: {}` | Envoy ejected nothing. Callers got the `503` of the instance for 15 seconds, 849 times |
| with `always_eject_one_host: true` | Envoy ejected the host after 21 answers. It closed its 20 connections and kept sending, because a cluster without a healthy host uses all hosts. The new connections went to the instances that stayed |
| with `always_eject_one_host: true` and `healthy_panic_threshold: 0` | after 9 answers every request to the API got `503` with the detail `no_healthy_upstream`, for 40 seconds: 25,120 requests |

- **The defaults protect the only host.** Envoy ejects at most 10 % of the hosts, and at least one only with `always_eject_one_host` (documented, [outlier_detection.proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/outlier_detection.proto)).
- **An ejection lasts 30 seconds, the next one 60** (documented, same page, `base_ejection_time`). The host returned with the next sweep, which runs every 10 seconds, hence the 40.
- **The second row looks like a remedy and is none.** It works only while Envoy ignores its own verdict. It reacts to `5xx` alone, not to the `404` above.

So the spec of T-06 keeps this: `spg` never sets `always_eject_one_host`, it keeps `max_ejection_percent` below 100, and it leaves `healthy_panic_threshold` at Envoy's default. Behind a Service address outlier detection has nothing to choose from; it is of use only where the host resolves to the instances.

A fragment of spec 020 can still set all three. The platform answers for its fragments, and spec 020 names this case among those that pass every check.

## Findings

No new code.

| Code | Severity | Command | Rule added |
| --- | --- | --- | --- |
| `RENDER_CONFLICT` | error | both | two policies of a chain set the same field of the cluster, or the chain of a route gives another value for such a field than the chain of the default route |

- Within a chain the finding has the places of spec 003: the later instance first, then the other one, then the key of the API.
- Across chains it is one finding per declared route and set of fields. It points to the `ref` or `policy` of the instance that sets the field on that route, or to the `path` of the route if its chain sets none. Its second place is the same of the default route, or the key of the API if that chain sets none. The message names the field and both values.
- A value that the `configSchema` refuses is `POLICY_CONFIG` (spec 001). One that only the schema of the adapter refuses is `RESOLVE_CONFIG`, as for every adapter (spec 002, Merging configuration).

## Acceptance criteria

1. In the cluster of spec 011, with the gateway installed from the chart: a backend of three pods behind a Service, a client with keep-alive through the gateway, and a scale-down to one pod. With a backend that closes its connections on SIGTERM, no request fails. With a backend that answers `404` for 15 seconds after SIGTERM, callers get `404` for about 15 seconds. The same two runs against a headless Service with a `preStop` sleep of 15 seconds fail no request. This criterion needs no change of `spg`.
2. The guide is published, and its steps are those that criterion 1 proved.
3. The definition, the binding and the group of the example render the cluster above. Two runs give identical bytes.
4. An API without a policy of the adapter renders the cluster of today, byte by byte. A policy with `config: {}` or `connection: {}` is `RESOLVE_CONFIG`.
5. `maxAge: 20` is `POLICY_CONFIG`. `maxAge: 500ms` and `maxAge: 0s` pass the `configSchema` of the example and are `RESOLVE_CONFIG`, because the adapter refuses them. An API that sets `60s` below the binding with `30s` is `RESOLVE_LOOSENED`.
6. Two instances in one chain that both set `maxAge` are `RENDER_CONFLICT`. So are a route with an entry that sets `5s` where the API has `10s`, a route that drops the policy, and a route whose chain alone has it.
7. A `GroupOverride` that sets another `maxAge` for `prod` changes only `cds.yaml` of `prod`.
8. `spg explain` shows the instance with its value and its sources in the chain of every route.
9. With Envoy: a changed `maxAge` ends no stream. With `maxAge: 8s` behind one address that two servers share, a server that is taken out of the choice gets no request 8 seconds later, and no request fails while connections are replaced.
10. Criterion 1 again with `maxAge: 10s` and the backend that answers `404`: the answers end after about 10 seconds.
11. `envoy --mode validate` accepts the rendered files of criterion 3.

## Alternatives considered

| Question | Option | Why not |
| --- | --- | --- |
| Where the setting is written | a field of the API next to `upstream` | a platform could not set it for all APIs, limit it or require it; spec 020 names a policy for a setting of a backend |
| | a field of `spg.route` | a route has its own chain, the cluster is shared; the rule of Settings of a cluster would hide inside an adapter for routes |
| | a fragment of spec 020 | possible from V1 for a platform that needs it earlier than a field; but a setting that many gateways need gets a field |
| What limits a connection | an age for every cluster without a policy | every gateway would pay with new connections, also where backends close theirs; and no age short enough suits all |
| | a number of requests per connection (`max_requests_per_connection`) | with 1 every request opens a connection and the errors end, at the price of a handshake per request; a larger number bounds nothing in time |
| | a shorter idle timeout | a connection under load never falls idle (tested: the instance kept its share) |
| How Envoy learns of instances | health checks of Envoy | behind a Service address a check meets any instance, so it says nothing about one; with instance addresses DNS is as fast |
| | endpoints from the Kubernetes API, as an ingress controller reads them | Envoy would know every pod and its state at once; but the agent would need the rights and a second source of configuration next to the bundle, and only Kubernetes has this API (R-13 is the later place for it) |
| How errors are hidden | retries on `503` or `404` | a `POST` can run twice (spec 003, Retries), a `404` may be a true answer, and Envoy limits retries (tested) |
| | outlier detection that ejects the only host | see What T-06 must keep |

## Changes needed in other specs

| Spec | Change | State |
| --- | --- | --- |
| concept | T-12, the note at T-06, open decision 35, the revision of chapter 5 on host names | in this pull request |
| 003 | a pointer under Clusters | in this pull request |
| 020 | the adapter has a spec now; outlier detection among the fragments that pass every check and break a gateway | in this pull request |
| 020 | the age among the protected fields of a cluster | with the implementation |
| 003 | the adapter `spg.upstream` in the tables of adapters and directions, with its details; cluster features next to route features; the added rule of `RENDER_CONFLICT` | with the implementation |
| 002 | `spg.upstream` among the policies that set one thing, under A second instance of a definition | with the implementation |
| 001 | none: the schema of the adapter is a file of spec 003 | – |
| 011 | the cluster test of criterion 1 | with the implementation |
| 012 | the guide in the list of pages, which then has 110; the adapter in the reference | with the implementation |

## Open questions

1. **The phase.** Proposal: the guide and its cluster test in the MVP, because they change nothing in `spg` and every user of Kubernetes meets the problem at the first rollout. The adapter in V1, with T-06, whose settings share it.
2. **Should the catalog ship a definition,** for example `spg-backend-connections`? Today a platform writes its own for `spg.route` as well.
3. **A spread for the age.** Connections that open together close together. `max_connection_duration_jitter` of Envoy does not apply to connections to a backend yet. When it does, the adapter can set it.
4. **Keepalive and idle timeout.** TCP keepalive finds a lost instance on an idle connection, which the age finds only later. Both would be further fields of `connection`; nobody has asked yet.
5. **HTTP/2 towards backends.** There one connection carries many requests at once, and Envoy must let them end before it closes. The spec that adds HTTP/2 decides what the age means there.
