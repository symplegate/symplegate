# Envoy example with slots

The two-stage example [`envoy-two-stage-multi-hcm-example.yaml`](../envoy-two-stage-multi-hcm-example.yaml), ported to the design of [spec 003](../../../specs/003-renderer/spec.md): internal listeners instead of loopback ports, policies in slots that the route file fills, file-based xDS with one file per route configuration, and the admin interface on a Unix socket.

It is written by hand to show the structure. `spg render` does not exist yet, and where this example and spec 003 differ, the spec applies.

## Scenario

The same as in the old example: three hosts, each with its own rate limit, all with the same backend.

| Host | Group | API | Limit |
| --- | --- | --- | --- |
| `a.example.com` | `tenant-a` | `app-a` | 10 requests per second |
| `b.example.com` | `tenant-b` | `app-b` | 100 requests per second |
| `c.example.com` | `tenant-c` | `app-c` | 1000 requests per second |

In Symplegate, each tenant is a group with one API. This is the resource of the first one; `spg validate` accepts all three together with an `Environment` and the definition `spg-rate-limit`:

```yaml
# groups/tenant-a/group.yaml
apiVersion: symplegate.org/v1alpha1
kind: Group
metadata:
  name: tenant-a
spec:
  owner: team-a@example.com
  apis:
    app-a:
      host: a.example.com
      upstream: http://httpbin.org
      policies:
        - ref: spg-rate-limit@1
          config: { requests: 10, per: 1s }
```

## Files

The directory has the content of `/etc/envoy/generated/` on a gateway.

```text
envoy-slots-example/
├── bootstrap.yaml            # admin socket, internal listener extension, where lds.yaml and cds.yaml are
├── lds.yaml                  # public listener and one internal listener per group, each with 32 empty slots
├── cds.yaml                  # hairpin cluster per group, upstream cluster per API
└── rds/
    ├── spg---ingress.yaml    # public routes: host -> group
    ├── tenant-a.yaml         # routes of the group with its policies: the rate limit in slot-01
    ├── tenant-b.yaml
    └── tenant-c.yaml
```

```text
client
   │ Host: a.example.com
   ▼
listener spg---ingress  0.0.0.0:8080            one HCM, router only
   │ rds/spg---ingress.yaml: virtual host per API host
   │
   ├─► cluster hcm---tenant-a ─► internal listener tenant-a    HCM with slot-01 … slot-32, router
   │                               rds/tenant-a.yaml: slot-01 = spg-rate-limit, 10 per second
   │                               └─► cluster upstream---tenant-a---app-a ─► httpbin.org:80
   ├─► cluster hcm---tenant-b ─► internal listener tenant-b    … 100 per second
   └─► cluster hcm---tenant-c ─► internal listener tenant-c    … 1000 per second
```

## What changed against the old example

| Old example | Here | Why |
| --- | --- | --- |
| one static file | a bootstrap, `lds.yaml`, `cds.yaml` and one file per route configuration | Envoy watches the files; a new limit replaces one small file (file-based xDS, spec 005) |
| hairpin through `127.0.0.1:10001` to `10003` | internal listeners, addressed by the name of the group | no ports to manage, and no other container of the pod can call a group's HCM (decision 26) |
| `local_ratelimit` in the filter list of each tenant's HCM | every HCM has the same 32 empty slots; the limit is in `slot-01` of the virtual host in `rds/<group>.yaml` | a policy change is a route change and leaves the listener alone (decision 25) |
| one filter list per tenant, the same for all its routes | a route states what differs from its virtual host, see below | every route can have its own chain of policies (spec 002) |
| `tenant_a_listener`, `tenant_a_gateway`, `app_a` | `tenant-a`, `hcm---tenant-a`, `upstream---tenant-a---app-a` | names of spec 003, only `a-z`, `0-9` and `-` |
| limit without `filter_enabled` and `filter_enforced` | both set to 100 % | both default to 0 %, so the old limits never reject a request (tested, see below) |
| `STATIC` clusters with the host name `httpbin.org` | `STRICT_DNS` | Envoy 1.40.2 rejects the old file: `malformed IP address: httpbin.org` (tested) |
| `Host` passed on unchanged | rewritten to the host of the upstream, original in `x-forwarded-host` | the default `hostHeader: rewrite` of spec 003 |
| no route timeout | 15 s on the group's route, none on the public route | spec 003 writes Envoy's default explicitly; the public HCM adds none of its own |
| admin interface on `0.0.0.0:9901` | Unix socket `/var/run/envoy/admin.sock` | the admin interface is never on a TCP port (concept) |

## What a route can do with a slot

The old layout has one filter list per tenant. With slots, the virtual host carries the chain of the API and a route states only what differs. Replacing the `routes` of `rds/tenant-a.yaml` by the following gives `POST /orders` a stricter limit and takes the limit off `GET /health` (tested):

```yaml
        routes:
          # stricter limit on one route: the same id in the same slot, with another configuration
          - name: "tenant-a:app-a POST /orders"
            match:
              path_separated_prefix: /orders
              headers: [{ name: ":method", string_match: { safe_regex: { regex: POST } } }]
            typed_per_filter_config:
              slot-01:
                "@type": type.googleapis.com/envoy.extensions.filters.http.filter_chain.v3.FilterChainConfigPerRoute
                filter_chain:
                  filters:
                    - name: spg-rate-limit
                      typed_config:
                        "@type": type.googleapis.com/envoy.extensions.filters.http.local_ratelimit.v3.LocalRateLimit
                        stat_prefix: tenant-a---app-a---spg-rate-limit
                        token_bucket: { max_tokens: 2, tokens_per_fill: 2, fill_interval: 1s }
                        filter_enabled: { default_value: { numerator: 100, denominator: HUNDRED } }
                        filter_enforced: { default_value: { numerator: 100, denominator: HUNDRED } }
            route: { cluster: upstream---tenant-a---app-a, timeout: 15s, host_rewrite_literal: httpbin.org, append_x_forwarded_host: true }
          # no limit on one route: the slot is switched off there
          - name: "tenant-a:app-a GET /health"
            match:
              path_separated_prefix: /health
              headers: [{ name: ":method", string_match: { safe_regex: { regex: GET } } }]
            typed_per_filter_config:
              slot-01: { "@type": type.googleapis.com/envoy.config.route.v3.FilterConfig, disabled: true }
            route: { cluster: upstream---tenant-a---app-a, timeout: 15s, host_rewrite_literal: httpbin.org, append_x_forwarded_host: true }
          - name: "tenant-a:app-a default"
            match: { prefix: / }
            route: { cluster: upstream---tenant-a---app-a, timeout: 15s, host_rewrite_literal: httpbin.org, append_x_forwarded_host: true }
```

In Symplegate these are a route with its own `spg-rate-limit` entry and a route with `drop: [spg-rate-limit]`.

## Left out

To keep the example small, it leaves out what spec 003 also puts into these files: the settings of the two HCMs (client address, path normalization, timeouts), the common error format (`local_reply_config`), the access log, route metadata and the overload manager of the bootstrap. The stat prefix of the rate limit is chosen here; spec 003 does not name one. The files have no `version_info`, which the agent adds (spec 005).

## Running it

Envoy needs at least version 1.39 for the `filter_chain` filter that forms a slot. The files name `/etc/envoy/generated/` and `/var/run/envoy/`:

```sh
sudo mkdir -p /etc/envoy /var/run/envoy
sudo cp -r docs/runtime/envoy-slots-example /etc/envoy/generated
envoy -c /etc/envoy/generated/bootstrap.yaml
```

With the official image, which was not run for this example:

```sh
docker run --rm -p 8080:8080 --tmpfs /var/run/envoy \
  -v "$PWD/docs/runtime/envoy-slots-example:/etc/envoy/generated:ro" \
  envoyproxy/envoy:v1.40.2 -c /etc/envoy/generated/bootstrap.yaml
```

Thirty requests at once to each host:

```sh
for host in a b c; do
  echo "$host.example.com"
  for i in $(seq 30); do
    curl -s -o /dev/null -w '%{http_code}\n' -H "Host: $host.example.com" http://localhost:8080/get &
  done | sort | uniq -c
done
```

Host `a` answers ten of them with `200` and twenty with `429`, the other two answer all with `200`.

## Tested

With Envoy 1.40.2 and these files, with a local server in place of `httpbin.org`:

- Envoy starts and lists the listeners `spg---ingress::0.0.0.0:8080`, `tenant-a::envoy://tenant-a/`, `tenant-b::envoy://tenant-b/` and `tenant-c::envoy://tenant-c/`.
- 30 parallel requests to `a.example.com` give 10 times `200` and 20 times `429`. 150 to `b.example.com` give a little more than 100 times `200`, because the bucket refills during the burst, and 150 to `c.example.com` all give `200`. An unknown host gets `404`.
- The backend sees `host: httpbin.org` and `x-forwarded-host: a.example.com`.
- Replacing `rds/tenant-a.yaml` while Envoy runs raises `http.tenant-a.rds.tenant-a.update_success` to 2; `listener_manager.listener_modified` stays 0 and the other groups are not updated.
- With the routes above, 20 parallel `POST /orders` give 2 times `200`, 40 parallel `GET /health` all give `200`, and other paths keep the limit of the API.
- Without `filter_enabled` and `filter_enforced`, a limit of 5 per second lets 40 parallel requests pass.
- A request passes the 31 empty slots unchanged; Envoy counts them in `http.tenant-a.filter_chain.pass_through`.
