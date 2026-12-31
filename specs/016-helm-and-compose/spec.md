# 016 Helm chart and Docker Compose

Status: draft

`gwr workload render` writes the containers of a gateway, but a platform still has to build something around them before one runs. This spec adds the two shortest ways: a reference Helm chart that turns the values of `gwr` into a release, and an output format `compose` that runs the same containers with Docker Compose on one machine.

Background: [docs/concept.md](../../docs/concept.md), sections "Integrating Local Services" and "Versions and Releases". The containers, their users, volumes and start order are in [spec 011](../011-workload/spec.md), the agent in [spec 004](../004-agent/spec.md), the bundle in [spec 005](../005-bundle-format/spec.md), the release workflow in [spec 015](../015-release/spec.md).

Both stay in the MVP, because they are the shortest way to a running gateway (decided, Andreas, 2026-12-29). The six questions at the end are decided as proposed on the same day. The rest of this spec is a proposal.

Statements are marked. **Tested** means tried on 2026-12-29 on Linux (amd64) with Docker Engine 29.10.2, Compose v5.8.1, Helm 3.22.2 and 4.3.3, the agent built from `main`, the official Envoy image 1.40.2 and the test helper of spec 011 as local service. **Documented** refers to the documentation of a project. **Assessed** is neither. The chart also ran in the cluster tests of spec 011 (kind with Kubernetes 1.37, linux/arm64), installed with both Helm versions. The format `compose` as `gwr` writes it ran in the tests of `make compose` on arm64: on Docker Desktop and on Linux with Engine 29.10.2 and Compose v5.8.1, and on Linux with Engine 28.0.4 and Compose v2.36.0 and v2.38.2. Compose v2.35.0 crashed once while it pulled images (tested), which 2.36.0 fixes ([pull request 12752](https://github.com/docker/compose/pull/12752)).

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| R-03 | Deployment via Docker Compose and Kubernetes (Helm) | the reference chart and the format `compose` | MVP (decided, Andreas, 2026-12-29) |
| C-09 | `workload render` | the format `compose`; four more keys in `helm-values` and `containers` | MVP |
| R-09 | Ready only after configuration is loaded | start order under Compose | MVP |
| R-14 | Hardened pod | the same settings for the containers of Compose | MVP |
| R-15 | Releases of the tool repository | the chart as a fourth artifact | MVP |
| S-01, S-06 | No secrets in outputs | only paths of files on the machine | MVP |
| R-06 | Graceful connection draining | under Compose only for configuration changes, not at a stop (decided, Andreas, 2026-12-29) | – |
| C-05 | `run` | nothing: the command would start what this format writes | V1 |
| I-07 | Signed release artifacts | nothing: the signature of the chart is in spec 007 | V1 |

## Scope

In scope:

- The chart: its values, its resources and options, its version and how it is published.
- The format `compose`: the file, the `compose` block of the `Gateway`, start order and restarts, and what differs from the pod.

Out of scope:

- `gwr run` (C-05, V1) and VMs (R-04, V1).
- Several machines, Docker Swarm, Podman and rootless Docker. None was tried.
- Vault under Compose. The agent logs in to Vault with a Kubernetes token only (spec 004).
- Ingress, routes of the Gateway API, certificates and monitoring resources in the chart. They depend on what the cluster runs; see `extraObjects`.
- The signature of the chart (spec 007, V1).

## Overview

```text
                     ┌─ --format helm-values ─► values ──────► helm upgrade ─► pods
gwr workload render ─┤                                          ▲
                     │                 oci://<prefix>/charts/gatewright
                     └─ --format compose ─────► compose.yaml ─► docker compose up ─► containers

gwr render, gwr bundle ─► registry, or a directory on the machine ─► agent
```

Both outputs hold the containers of spec 011 unchanged. The chart and the format add only what their runtime needs around them.

## The chart

The chart lies in `deploy/helm/gatewright/`.

### Two kinds of values

| Values | Written by | Content |
| --- | --- | --- |
| `gatewright` | `gwr workload render --format helm-values` | what follows from the `Gateway`: containers, volumes, names, ports |
| every other key | the platform | what the cluster decides: the type of the Service, scheduling, disruption budget, autoscaling, further labels |

- **The chart knows nothing about a gateway.** It writes the values of `gwr` into the resources with `toYaml`. A new variable, port or volume of a later `gwr` needs no new chart.
- **No value of the platform changes a container.** Images, memory and variables have one source, the `Gateway`, which a pull request in the configuration repository reviews. An exception is a patch on the output, as in spec 011 (Hardening).
- **Without the values of `gwr` the chart fails.** It has no defaults for containers. A chart that starts something without the configuration repository would mislead.

### Four more keys in `helm-values`

The chart needs four values besides the containers, the same that the format `kubernetes` writes around the pod:

| Key below `gatewright` | Value | The chart uses it for |
| --- | --- | --- |
| `name` | `gatewright-<gateway>`, or `gatewright-<gateway>--<bundle>` | the name of every resource except the ServiceAccount, which is called as `pod.serviceAccountName` says |
| `labels` | the two labels of the format `kubernetes` | labels and selectors |
| `service.port` | `listener.port` | the Service |
| `networkPolicy.ingress` | the rules of the NetworkPolicy of spec 011 | the NetworkPolicy |

`gwr` writes them into `helm-values` and `containers`. Without them the chart would compute names and network rules itself, and a second place would know the rules of spec 011.

```yaml
gatewright:
  name: gatewright-main
  labels:
    app.kubernetes.io/name: gatewright
    app.kubernetes.io/instance: main
  service:
    port: 8080
  networkPolicy:
    ingress:
      - ports: [{ port: 8080 }]
      - from: [{ namespaceSelector: { matchLabels: { kubernetes.io/metadata.name: monitoring } } }]
        ports: [{ port: 8081 }, { port: 8091 }, { port: 8092 }]
  replicas: 2
  pod: { ... }              # as today
  initContainers: [ ... ]
  envoy: { ... }
  volumes: [ ... ]
```

### Resources and options

With its defaults the chart gives the four resources of the format `kubernetes`: ServiceAccount, Deployment, Service and NetworkPolicy. Its options are those of the table below (decided, Andreas, 2026-12-29). For the golden cases `example/prod`, `bundles/finance` and `bundles/sales` of spec 011, with the four keys added by a script, `helm template` gave the same resources as `--format kubernetes`, compared as data, with Helm 3 and Helm 4 (tested).

| Value | Default | Effect |
| --- | --- | --- |
| `serviceAccount.create` | `true` | `false`: the platform owns the ServiceAccount that `gatewright.pod.serviceAccountName` names |
| `serviceAccount.annotations` | `{}` | e.g. the identity of a cloud |
| `service.type` | `ClusterIP` | |
| `service.port` | the port of the listener | the port that the Service offers; the target stays the listener. `null` is the same as no value |
| `service.annotations` | `{}` | e.g. for a load balancer |
| `networkPolicy.create` | `true` | `false` where the platform writes its policies itself |
| `podDisruptionBudget.create`, `.maxUnavailable` | `false`, `1` | a PodDisruptionBudget for the pods |
| `autoscaling.create`, `.minReplicas`, `.maxReplicas`, `.targetCPUUtilizationPercentage` | `false`, `2`, `10`, `80` | a HorizontalPodAutoscaler on CPU |
| `pod.labels`, `pod.annotations` | `{}` | added to the pods, e.g. annotations that a monitoring system reads |
| `pod.nodeSelector`, `.tolerations`, `.affinity`, `.topologySpreadConstraints`, `.priorityClassName` | empty | where the pods run |
| `labels` | `{}` | added to every resource of the chart, but not to the pods, which would restart, and not to `extraObjects` |
| `extraObjects` | `[]` | further manifests, written as they are and not read as templates |

Each option gave the expected resource with both Helm versions (tested with `helm template`). In a cluster, an upgrade that turned on `podDisruptionBudget.create` replaced no pod (tested).

- **Autoscaling needs a `Gateway` without `replicas`.** With both set, the chart fails and says which to remove (tested). Without `replicas` the Deployment states no number, so the autoscaler owns it (spec 011).
- **Moving a running gateway to the autoscaler scales it down first.** An upgrade that takes `replicas` out of the Deployment leaves the number to Kubernetes, whose default is one pod, until the autoscaler raises it (computed from the patch that Helm sends, not tried in a cluster). The page of the options says so.
- **One release owns a ServiceAccount.** `kubernetes.serviceAccount` gives all bundles of a gateway the same one. Helm refuses a second release that brings a resource of another (tested against a stand-in for the API server). Where several releases share the ServiceAccount, the platform creates it and sets `serviceAccount.create: false` in each.
- **A label of the platform cannot replace a label of `gwr`.** `labels` or `pod.labels` with one of the two names of `gatewright.labels` fails.
- **The chart creates no Secret.** The `Gateway` names the Secrets (`kubernetes.registrySecret`, `kubernetes.credentialsVolume`), and the platform creates them.
- **`extraObjects`** carries what this chart leaves out: a PodMonitor, an Ingress, a route. They belong to the release and are removed with it.
- **The resources take their name from the `Gateway`, not from the release.** Vault knows the ServiceAccount by this name and a load balancer the Service. Plain manifests, Kustomize and the chart therefore give the same names.
- **No namespace.** `helm upgrade --namespace` sets it, as `kubectl apply -n` does for the format `kubernetes`.
- **No hooks, no lookups, no generated values.** `helm template` prints what the cluster gets, so Argo CD and Flux, which render charts themselves, apply the same (assessed).
- **Kubernetes version.** `Chart.yaml` states `kubeVersion: ">=1.29.0-0"`, the first version with native sidecars on by default (spec 011). Helm refuses 1.28.0 and accepts `v1.31.2-gke.1000` (tested).

### Schema

`values.schema.json` requires `gatewright` with the keys `name`, `labels`, `service`, `networkPolicy`, `pod`, `initContainers`, `envoy` and `volumes`, and it allows no key below `gatewright` besides these and `replicas`. It checks the options of the platform as strictly: a name that the chart does not know and a value of the wrong type fail. `global` is allowed, because Helm hands it to a chart that another chart includes.

- Without a values file, with values that lack one of these keys, and with an unknown key below `gatewright`, Helm stops and names the key (tested with `helm template`). Helm checks the schema for `install`, `upgrade`, `lint` and `template` (documented, [Schema Files](https://helm.sh/docs/topics/charts/#schema-files)).
- **Why so strict.** A chart that is older than `gwr` would drop a new key without a word. With the schema the pipeline fails in the pull request.
- **Why the options too.** A misspelled option would do nothing without a word. A strict schema can be relaxed later, while a lax one cannot become strict without breaking a platform.
- **`service` and `networkPolicy` hold one key each,** `port` and `ingress`. The chart reads these two by name, so a further key there fails as well.
- **What lies below the other keys is not checked,** except that `labels` is not empty and that `pod.serviceAccountName` is a name, because the chart reads both. The rest is passed on, and the API server checks it.
- **An option that is left empty fails.** Helm takes `networkPolicy: { create: }` for the wish to drop the default, and the policy would vanish without a word. Every option whose default is a switch, a number or a type therefore needs a value. `service.port` has no default, so `null` is allowed there.
- **A value that Helm cannot write fails.** `toYaml` gives no text and no error for a string with a control character such as U+0091 (tested with Helm 3 and 4). The Deployment would lose all init containers. The chart stops and names the value, and `gwr` escapes these characters in the configuration of the agent (spec 011).
- **`gwr` and the chart move in one pull request.** A pull request that moves the pipeline to a `gwr` with a new key moves it to the chart that knows the key. The README of the chart names the oldest `gwr` whose values it takes. The chart has no release on GitHub with notes, and `helm show readme` prints the README of each version.

### Version and release

The chart is a fourth artifact of a release (spec 015):

| Artifact | Source | Published as | Tag in Git |
| --- | --- | --- | --- |
| chart | `deploy/helm/gatewright/` | OCI artifact `<prefix>/charts/gatewright:0.1.0` | `chart/v0.1.0` |

- **A version of its own** (decided, Andreas, 2026-12-29), as the concept states. The chart changes only with a new key or a new option, `gwr` far more often.
- **The same checks as every tag:** the commit lies on `main`, `ci` has passed, and a tag in the registry is never overwritten.
- **The version comes from the tag.** `Chart.yaml` in the repository states `0.0.0`, and the workflow packages with `--version`. A chart copied from the repository thus shows that it is no release.
- **Helm 4 builds the package.** Two runs of `helm package` over the same files gave two different archives with Helm 3.22 and the same archive with Helm 4.3. Helm 4 takes the dates from the files: with the files set to one date, packages built in two directories were the same file (all tested). The workflow sets them to the date of the tagged commit. The script refuses Helm 3.
- **`oras` pushes it,** like every artifact of a release. `helm push` would move a tag that exists, and it tells the digest only afterwards. So `oras` writes the manifest into an image layout first, with the config and the layer of `helm push`, and the workflow compares its digest with the registry (spec 015). The annotations are those of the other artifacts: date, repository, version and commit.
- **Helm 3 and Helm 4 read what `oras` pushed.** Both pulled the chart by version and by digest (`oci://…/gatewright@sha256:…`) and rendered the same (tested).
- **Candidates.** Until the names are final, the chart gets candidates only, like every artifact (spec 015): the name of the project is the name of the chart and the start of every resource name. Helm takes a candidate only if the version is named: in a repository that held only `0.1.0-rc.1`, both Helm versions found nothing without `--version` (tested).
- **Content of the package:** `Chart.yaml`, `values.yaml`, `values.schema.json`, the templates, `README.md`, `LICENSE` and `NOTICE` (spec 013).

## Docker Compose

`gwr workload render --format compose` writes one Compose file for one gateway, one environment and, with `--bundle`, one bundle. Options, findings and exit codes are those of the other formats (spec 011).

The file is an output and not a file of this repository, because nearly all of it follows from the `Gateway`: the images and digests, the bootstrap, the configuration of the agent, the memory and the list of local services. A file kept by hand would repeat them. Local services reach a gateway through the command, never by hand (decided, Andreas, 2026-12-23).

**For one machine.** The format serves a first gateway, development and tests. It runs one Envoy, so a restart interrupts traffic.

### The file

For a gateway `main` with one local service, shortened:

```yaml
name: gatewright-main
services:
  gwr-volumes:                          # one step: prepares volumes for their users
    image: envoyproxy/envoy:v1.40.2@sha256:8de97e65...
    user: "0:0"
    entrypoint: ["/bin/sh", "-c"]
    command: ["chown 10001:101 /etc/gwr/files /var/lib/gwr && find /var/run/gwr/proc ..."]     # see gwr-volumes below
    network_mode: none
    read_only: true
    cap_drop: [ALL]
    cap_add: [CHOWN]
    security_opt: ["no-new-privileges:true"]
    restart: "no"
    volumes: [gwr-files:/etc/gwr/files, gwr-state:/var/lib/gwr, gwr-proc:/var/run/gwr/proc]
  service-gwr-oas-validation-1-0-0:
    image: registry.internal/gatewright/validators/gwr-oas-validation:1.0.0@sha256:5f0c...
    user: "10101:101"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    restart: unless-stopped
    mem_limit: 512m
    memswap_limit: 512m
    environment:
      GWR_PROC_SERVICE: gwr-oas-validation-1-0-0
      GWR_PROC_MEMORY_LIMIT: "536870912"
      GWR_PROC_LISTEN: ":8091"
    networks: [gwr-services]
    volumes: [gwr-proc:/var/run/gwr/proc, gwr-files:/etc/gwr/files:ro]
    healthcheck: { interval: 30s, timeout: 5s, retries: 3, start_period: 30m, start_interval: 2s }
    depends_on:
      gwr-volumes: { condition: service_completed_successfully }
  gateway-agent:
    image: registry.internal/gatewright/gwr-agent:0.1.0@sha256:77aa...
    user: "10001:101"
    # read_only, cap_drop, security_opt, restart, memory and healthcheck as above
    environment:
      GWR_ENVOY_BOOTSTRAP: '{...}'      # as in the pod, every $ as $$
      GWR_AGENT_CONFIG: '{...}'
    env_file:
      - { path: credentials.env, format: raw }     # compose.credentialsEnvFile
    ports: ["127.0.0.1:8081:8081"]
    volumes:
      - gwr-generated:/etc/envoy/generated
      - gwr-admin:/var/run/envoy:ro
      - gwr-proc:/var/run/gwr/proc:ro
      - gwr-files:/etc/gwr/files
      - gwr-state:/var/lib/gwr
      # the directory above compose.layout
      - { type: bind, source: bundles, target: /etc/gwr/bundle, read_only: true, bind: { create_host_path: false } }
    depends_on:
      gwr-volumes: { condition: service_completed_successfully }
      service-gwr-oas-validation-1-0-0: { condition: service_healthy }
  envoy:
    image: envoyproxy/envoy:v1.40.2@sha256:8de97e65...
    user: "101:101"
    # read_only, cap_drop, security_opt, restart and memory as above
    command: ["-c", "/etc/envoy/generated/bootstrap.yaml", "--concurrency", "1", "--drain-time-s", "30", "--file-flush-interval-msec", "1000", "--disable-hot-restart"]
    ports: ["127.0.0.1:8080:8080"]
    extra_hosts: ["host.docker.internal:host-gateway"]
    volumes:
      - gwr-generated:/etc/envoy/generated:ro
      - gwr-admin:/var/run/envoy
      - gwr-proc:/var/run/gwr/proc:ro
    depends_on:
      gateway-agent: { condition: service_healthy }
networks:
  gwr-services: { internal: true, driver_opts: { com.docker.network.bridge.gateway_mode_ipv4: isolated } }     # and the same for ipv6
volumes:
  gwr-generated: { driver_opts: { type: tmpfs, device: tmpfs, o: "size=128m,uid=10001,gid=101,mode=0750" } }
  gwr-admin:     { driver_opts: { type: tmpfs, device: tmpfs, o: "size=1m,uid=101,gid=101,mode=0750" } }
  gwr-proc:      { driver_opts: { type: tmpfs, device: tmpfs, o: "size=1m,gid=101,mode=1770" } }
  gwr-files: {}
  gwr-state: {}
```

A file of this form, written by hand from the output of `--format containers`, started the agent, Envoy and two local services. `docker compose up -d --wait` returned after 7 seconds, a request passed through Envoy and both services to a backend, and `/status` of the agent showed the bundle applied (tested).

### From the pod to Compose

| In the pod (spec 011) | In the Compose file |
| --- | --- |
| name of the resources | the project, `name`; `--` in it is accepted (tested) |
| `service-<service>`, `gateway-agent`, `envoy` | services with the same names |
| image with digest, arguments, variables | the same; every `$` as `$$` |
| user and group | `user` |
| memory, as request and limit | `mem_limit`, and the same `memswap_limit`, so a container gets no swap |
| CPU request | nothing; `--concurrency` stays |
| memory volumes | named volumes of type `tmpfs`, with size, owner and mode |
| disk volumes | named volumes, and the step `gwr-volumes` |
| start order by startup probes | `depends_on` with `service_healthy` |
| liveness probes, readiness probe of Envoy | nothing; see Restarts |
| `preStop` hook | nothing (decided, Andreas, 2026-12-29) |
| hardening | `read_only`, `cap_drop: [ALL]`, `no-new-privileges`; Docker's default seccomp profile applies |
| Service | the listener port, published on `127.0.0.1` |
| NetworkPolicy | 8081 published on `127.0.0.1`; the ports of the services not published; 8082 on the loopback address of the agent |
| `replicas`, ServiceAccount, `kubernetes.*` | nothing |

- **Mounts** are written in the long form, in which a path may hold a colon. A path of the machine has `create_host_path: false`: `up` stops if it is missing and names it (tested). In the short form Docker would create an empty directory for root.
- **Volumes.** The modes of spec 011 hold: `/etc/envoy/generated` belonged to the agent with mode 0750, `/var/run/gwr/proc` had mode 1770 with group 101, files had 0640 and sockets 0660. A service saw neither the admin socket nor the files of Envoy, could not write outside its volume, except to the `/dev/shm` of its own container, and could not replace the socket of another service (all tested).
- **`gwr-volumes`.** Docker creates a named volume for root with mode 0755, so the agent could not write its state. One container changes the owner of `gwr-files` and `gwr-state` and ends. It uses the Envoy image, the only one here with a shell, and runs as root with the capability `CHOWN` alone, without network and with a read-only file system (tested). It is the only root in the file. The step can run again, because it changes nothing the second time.
- **A new list of services** numbers their users anew (spec 011). `gwr-proc` outlives the change, because the agent keeps it mounted, and only its owner can remove a socket there. The services that had moved up could not remove their old sockets and restarted in a loop (tested). So `gwr-volumes` also gives each socket to the new user of its service and removes those of other services. After that, `up` with one service more and with one less succeeded (tested).
- **Dollar signs.** Compose replaces `$NAME` in the file and turns `$$` into `$`, like Kubernetes. `^a$$(b)$$$$c$$` reached the container as `^a$(b)$$c$` (tested).
- **A network without a way out.** The services share the network `gwr-services`, which is `internal`. A service reached neither the backend nor an address outside nor the agent (tested). A gateway without local services has no such network. Envoy and the agent reach the services through sockets and need no network to them. A container that reads the metrics of the services joins this network.
- **The machine is out of reach too.** In an ordinary internal network, Docker on Linux gives the machine an address, at which a service reached a port that the machine opens to all (tested; documented, [port publishing](https://docs.docker.com/engine/network/port-publishing/)). The mode `isolated` leaves this address out, for IPv4 and for IPv6 (both tested). It needs Docker Engine 28 (documented, [release notes](https://docs.docker.com/engine/release-notes/28/)). Engine 27.5.1 refused the file, and 26.1.4 ignored the option (both tested).
- **Ports on the machine only** (decided, Andreas, 2026-12-29). The listener and port 8081 are published on `127.0.0.1`, and another address of the machine refused both (tested). TLS ends at a load balancer in front of Envoy, so the listener speaks plain HTTP and must not face a network by default. This mirrors the `ClusterIP` Service of the chart. On Linux the machine has a route to its containers, so its own processes reach the listener and 8081 at the addresses of the containers as well (tested).
- **The drain endpoint is closed.** Nothing calls it under Compose, and one request to it took the gateway out of service until a restart (tested). So the configuration of the agent gets `drainListen: 127.0.0.1:8082`, which only the container of the agent reaches.
- **A backend on the machine.** Envoy gets the name `host.docker.internal` for the machine, as Docker Desktop gives it. On Linux the name resolved only with this line (tested).
- **Images** are pulled by Docker with the login of the machine. The file names no credential.
- **What the platform adds goes into a second file,** never into the output, which the next run replaces: `docker compose -f compose.yaml -f site.yaml up`. `ports: !override ["8080:8080"]` there replaced the list of the output (tested).

### Start order and health checks

Compose starts `gwr-volumes`, then the services, then the agent, then Envoy, and stops them in the opposite order (documented, [startup order](https://docs.docker.com/compose/how-tos/startup-order/); tested).

- **Compose waits through the health check of a container** (`service_healthy`). A container without one stops the start: `up` failed after one second with "has no healthcheck configured" (tested).
- **Every image declares its health check itself.** Docker runs a check inside the container, and the images of a release hold no shell and no `curl` (spec 015). So the binary checks itself, with an option named `--probe` (decided, Andreas, 2026-12-29): `gwr-agent --probe` asks `/ready` on the port of its configuration and ends with 0 after an answer 200, otherwise with 1. The library of spec 010 gives every service built with it the same option, which reads `GWR_PROC_LISTEN`. The images of a release state this call as their health check (spec 015, Images). A service of a platform that does not use the library declares a check of its own.
- **Docker reads the check from an image that `oras` wrote.** The specification of OCI images reserves the field `Healthcheck` for it (documented, [image configuration](https://github.com/opencontainers/image-spec/blob/main/config.md)). Engine 28.0.4 with its classic image store and Engine 29.10.2 with that of containerd both read it after a pull (tested, 2026-12-31).
- **A check needs little memory.** It is a second process in the container and counts against its limit. For the agent and for both validators it ran in a container with 8 MiB (tested, 2026-12-31).
- **The file adds only the timing,** which keeps the check of the image (tested): every 2 seconds for up to 30 minutes at the start, as the startup probes of spec 011, then every 30 seconds.
- **An image for two architectures keeps its health check** through a push and a pull (tested). Kubernetes does not run it (assessed), so the pod is unchanged.
- **Without a bundle, `up` waits.** The agent is healthy only after its first apply. Its `/status` reported `AGENT_REGISTRY`, its log named the missing directory, and it became healthy 12 seconds after the bundle arrived. If `up` was interrupted in between, Envoy stayed created and not started, until `up` ran again. When `--wait-timeout` ran out, Compose 2.36 sometimes started Envoy all the same, and it restarted until the bundle was there (both tested). `up` then sometimes ended with success. The code of Compose 5.8.1 no longer does this, that of 2.38 and 5.1 still does (documented in source, `waitDependencies`). So a script asks `/envoy/ready` and does not rely on the result of `up`. The tutorial therefore builds the bundle first.

### Restarts

Every container except `gwr-volumes` has `restart: unless-stopped`.

- **Docker restarts a container whose process ends.** After a service crashed, one request failed and the next succeeded half a second later. While the agent restarted, every request succeeded. After Envoy was killed, one request failed (all tested).
- **A process that hangs is not restarted.** Docker shows the container as unhealthy and does nothing (assessed). The liveness probes of the pod have no counterpart.
- **After a restart of Docker or the machine all containers start at once,** in no order, and the memory volumes are empty. After a restart of Docker the agent wrote its files again (spec 004, Lifecycle) and Envoy came up. Started alone before the agent, Envoy ended because the bootstrap was missing, and Docker started it again six times in six seconds. A request succeeded one second after the agent had started (both tested).
- **Whether Envoy is ready** says `/envoy/ready` of the agent on port 8081, as in the pod. The Envoy image has no health check, so `up --wait` returns as soon as Envoy runs, about one second before it answers (tested). A script waits for `/envoy/ready`.
- **A stop cuts open requests.** `docker compose stop` ended Envoy at once (tested). No hook drains Envoy in the MVP (decided, Andreas, 2026-12-29); the reasons are at the end.
- **A changed workload** needs `docker compose up -d --remove-orphans` with the new file, which replaces the changed containers and interrupts traffic. The name of a local service holds its version, so an update removes one service and adds another. Without the option the old one keeps running, with a user that may now belong to another service (tested). A changed bundle needs nothing: the agent applies it while Envoy runs.

### The `compose` block of the Gateway

What Compose needs from the machine stands in the `Gateway`, in a block `compose` beside `kubernetes` (names decided, Andreas, 2026-12-29), and usually in the override of one environment. The same gateway then runs in a cluster and on a laptop:

```yaml
# platform/gateways/main.local.yaml
apiVersion: gatewright.org/v1alpha1
kind: GatewayOverride
metadata: { gateway: main, environment: local }
spec:
  compose:
    layout: bundles/main
    credentialsEnvFile: credentials.env
```

| Field | Required | Meaning |
| --- | --- | --- |
| `compose.layout` | no | directory with the bundle as an OCI image layout; without it the agent follows `bundle.repository` |
| `compose.credentialsEnvFile` | no | file with the variables of an `env` secret store |
| `compose.credentialsDirectory` | with a `file` secret store | directory mounted read-only at the `pathPrefix` of the secret store |
| `compose.registryAuthFile` | no | file in the form of a Docker `config.json` with the login of the agent to the registry |

- **All four are paths on the machine.** `gwr` passes them on and reads none of them. Compose reads a relative path from the directory of the Compose file, not from the working directory (documented, [volumes](https://docs.docker.com/reference/compose-file/container-spec/#volumes); tested). A path is a string of 1 to 1024 characters without control characters; any other form is `SCHEMA`. `compose.layout` ends with a name and not with `.`, `..` or `/`, because the agent reads the layout under this name. It holds no backslash, which separates names on Windows only.
- **Only the format `compose` reads the block,** and it ignores `kubernetes` and `replicas`. The other formats ignore `compose`.
- **The agent reads three of them,** as user 10001 or group 101: `layout`, `credentialsDirectory` and `registryAuthFile`. A bind mount keeps the owner of the machine (assessed). Compose itself reads `credentialsEnvFile`, as the user who runs it, so mode 0600 is right for that file (tested).
- **`compose.credentialsEnvFile` counts only with an `env` store,** `compose.credentialsDirectory` only with a `file` store. An override for another environment may leave them standing.
- **`compose.registryAuthFile`** is mounted as one file at `/var/run/secrets/gwr/registry/config.json`. Docker keeps showing the old file if the machine replaces it under the same name (assessed), so a new login needs `up --force-recreate gateway-agent`.
- With both fields the agent logged in to a registry, loaded the bundle and a Wasm module from it, and accepted a client whose credential lay in the directory (tested).

### The bundle from a directory

With `compose.layout` the agent reads the bundle from a directory in place of a registry (spec 004, `bundle.layout`). The pipeline, or a developer, writes it there with `gwr bundle`.

```sh
rm -rf out bundles/main
gwr render --platform platform --source groups --env local -o out
gwr bundle out --revision "$(git rev-parse HEAD)" -o bundles/main
```

- **The file mounts the directory above the layout,** here `bundles`, at `/etc/gwr/bundle`, and the agent gets `bundle.layout: /etc/gwr/bundle/main`. The directory above must exist before `up`.
- **Why not the layout itself.** `gwr bundle` wants `-o` empty or missing (spec 005), so a new bundle replaces the directory. With the layout itself mounted, the agent kept reading the directory that was removed and reported nothing. With the directory above mounted, it applied the new bundle within 6 seconds at a poll interval of 5 (both tested).
- **With `bundles`,** the name of the bundle is appended to the path, as to the repository: `bundles/main/sales`.
- **Wasm modules** come from the same layout (spec 004). `oras cp <image>@<digest> --to-oci-layout bundles/main` copies one in, after every `gwr bundle` that writes the layout (decided, Andreas, 2026-12-29).
- **A new bundle can also be copied into the layout.** `gwr bundle` then writes into a directory of its own, and `oras cp --from-oci-layout bundle:local --to-oci-layout bundles/main:local` copies the bundle under the tag of its environment. The modules stay, so one copy of each is enough. The old bundles stay as well, until someone removes the layout.
- **On Docker Desktop for Mac, copy.** Its file sharing sometimes hides the files of a directory that was removed and written again. Of three bundles that replaced the layout, the agent applied two within 27 seconds. For the third it still reported a missing `index.json` after 204 seconds, although the file was there. Of eight bundles copied into the layout, it applied each within 32 seconds, about one poll interval (both tested, 2026-12-31). So the tutorial copies.
- **Without `compose.layout`** the agent follows `bundle.repository`, and `gwr push` delivers as in a cluster. A registry on the same machine must be reachable from the container under the name in `bundle.repository`.

### Secret stores

| Store of the environment | Formats for Kubernetes | `compose` |
| --- | --- | --- |
| `vault` | accepted | `WORKLOAD_SECRET_STORE`: the agent has no login to Vault outside Kubernetes |
| `file` | needs `kubernetes.credentialsVolume` | needs `compose.credentialsDirectory` |
| `env` | `WORKLOAD_SECRET_STORE` | accepted |

- **`compose.credentialsEnvFile`** holds one line per credential, `GWR_CREDENTIAL_<PATH>=<JSON object>` (spec 004). The file gives it to the agent alone, as `env_file` with `format: raw`. In the default format Compose replaced `$x` inside a value, so `abc$x` arrived as `abc`. `raw` passes the value on as written (tested with a container that printed it; documented, [`env_file`](https://docs.docker.com/reference/compose-file/container-spec/#env_file)).
- **The file holds secrets and stays out of Git.** The output names only its path. Whoever may use Docker on the machine can read the variables of a container (assessed), which is why spec 004 keeps this store for local runs.
- A client was accepted whose credential reached the agent this way, with `$x`, `${HOME}`, `$$` and quotes in the same line (tested).

## Findings

No new code. The rule of one changes with the format:

| Code | Severity | Command | Rule |
| --- | --- | --- | --- |
| `WORKLOAD_SECRET_STORE` | error | `workload render` | with a format for Kubernetes: store `env`, or `file` without `kubernetes.credentialsVolume`; with `compose`: store `vault`, or `file` without `compose.credentialsDirectory` |

It points to the value of `secretStore.type`; for `file`, to the key `compose` of the `Gateway`, or its key `spec` without it, as for `kubernetes` in spec 011. `WORKLOAD_ENV_SIZE` holds for `compose` too, because the limit is one of Linux.

## Acceptance criteria

The chart:

1. For every golden case of spec 011, `helm template` with the output of `--format helm-values` and no other value gives the resources of `--format kubernetes`, compared as data, with Helm 3 and Helm 4.
2. Without a values file, without `gatewright.name`, with an unknown key below `gatewright`, with an unknown option and with a switch left empty, `helm template` fails and names the key. A value with the character U+0091 fails as well. A cluster version 1.28 is refused.
3. Every option of the table gives its resource or field, and no option changes a container. `autoscaling.create` with `replicas` fails, and so does a label of the platform named like one of `gatewright.labels`. A manifest in `extraObjects` that holds `{{` is written unchanged.
4. In the cluster test of spec 011, the gateway is installed with `helm upgrade --install` and the chart instead of plain manifests, and criteria 3, 16 and 17 of spec 011 pass. A second `helm upgrade` that only turns `podDisruptionBudget.create` on replaces no pod.
5. The release steps for a tag `chart/v0.1.0` push `charts/gatewright:0.1.0` to the registry for tests. Run twice they push once and report the same digest. Two clones in two directories give the same archive. The same tag with another digest fails. Helm 3 and Helm 4 render the pushed chart by version and by digest. The tag `chart/v0.1.0-rc.1` gives the version `0.1.0-rc.1`.

Compose:

6. For a `Gateway` with two local services, an `env` store and `compose.layout`, `--format compose` gives the services `gwr-volumes`, both `service-…`, `gateway-agent` and `envoy`. Two runs give the same bytes, and `docker compose config` accepts the file.
7. With a bundle in the layout, `docker compose up -d --wait` succeeds with the images of a release. A request passes through Envoy and both sockets, and `/status` reports the bundle as applied.
8. A local service sees neither `/etc/envoy/generated` nor the admin socket, cannot write outside its volume and the `/dev/shm` of its container, cannot replace the socket of another service and cannot open a connection to the agent, to Envoy, to the machine or to the outside. It can reach the other services, which share its network.
9. The listener and 8081 are published on `127.0.0.1` and on no other address of the machine, 8082 and the ports of the services on none. 8082 does not answer at the address of the agent's container either.
10. After a local service ends, after the agent is killed and after Envoy is killed, requests succeed again without a command. So they do after a restart of Docker, and after `up --remove-orphans` with a file that has one local service more or less.
11. A new bundle in the layout is applied within two poll intervals, and no container restarts. While `gwr bundle` replaces the layout once a second for a minute, the agent applies no broken bundle and ends in sync with the last one.
12. Without a bundle, no request succeeds after `docker compose up -d --wait --wait-timeout 20`, the agent does not become healthy, `/status` reports `AGENT_REGISTRY` and the log of the agent names the missing layout. After `gwr bundle` and a second `up`, a request succeeds.
13. A trust configuration with the pattern `^a$(b)$$c$` reaches the agent unchanged. A client whose credential in `compose.credentialsEnvFile` holds `$x` is accepted with its secret.
14. `gwr-agent --probe` ends with 1 before the first apply and when nothing listens, and with 0 once `/ready` answers 200. The same holds for a service built with the library.
15. With `compose`, a `vault` store and a `file` store without `compose.credentialsDirectory` give `WORKLOAD_SECRET_STORE`, and an `env` store passes. With `kubernetes`, the `env` store still fails. `compose.layout: [a]` and a layout that ends with `/` are `SCHEMA`.
16. The output contains no value from a secret store and no content of a file that the `compose` block names.
17. Changing `compose` leaves the output of the other four formats unchanged, and changing `kubernetes` or `replicas` leaves the output of `compose` unchanged, byte by byte.

## Alternatives considered

| Alternative | Why not |
| --- | --- |
| A Compose file kept in `deploy/compose/`, as the concept had it | it would repeat by hand what the `Gateway` states: images, digests, bootstrap, memory and the list of services |
| A chart that derives names, selector and network rules from the release name and the containers | a second place that knows the rules of spec 011, and other names than the format `kubernetes` gives |
| Options of the chart for images, memory or variables | two sources for one value; the `Gateway` is reviewed in the configuration repository, the values of a deploy step perhaps not |
| An Ingress, a ServiceMonitor and similar resources in the chart | each needs a controller that a cluster may lack; `extraObjects` carries them |
| The chart with the version of `gwr` | a new chart with every release of `gwr`, although it rarely changes |
| The health check written into the Compose file | the file would have to know where the binary lies in every image, also in a service of a platform |
| No `depends_on`: start everything and let restarts settle it | it settles (tested after a restart of Docker), but while the agent waits for a bundle Envoy ends and is started again and again, and `up --wait` cannot tell a gateway that serves from one that waits (assessed) |
| Directories of the machine instead of named volumes | the user would have to create them with the right owner and mode |
| The agent changes the owner of its volumes itself | code of the agent would run as root |
| `network_mode: none` for the services | nothing could read their metrics |
| Mount the layout directory itself | the agent keeps reading the removed directory (tested) |
| Compose `secrets` for credentials | with a file as source they are bind mounts (documented, [secrets](https://docs.docker.com/reference/compose-file/container-spec/#secrets)); `compose.credentialsDirectory` is the same with one field less to explain |

## Changes needed in other specs

The pull request of this spec changed the concept only. The other specs change with the code.

| Spec | Change | State |
| --- | --- | --- |
| concept | R-03 with this spec; the format `compose`; the chart in Versions and Releases; `deploy/compose/` leaves the layout of the repository; open decision 32 | done |
| 011 | `helm-values` and `containers` get `name`, `labels`, `service.port` and `networkPolicy.ingress`; the format `compose` in the command line and the table of formats; `Gateway.spec.compose` in the table of fields, in Forms and in the list of fields that cause no rollout of pods; the rule of `WORKLOAD_SECRET_STORE`; the row R-03 and the two lines under Out of scope | done |
| 001 | schema: `Gateway.spec.compose`, also in a `GatewayOverride` | done |
| 004 | Outside Kubernetes names this spec | done |
| 004 | the option `--probe` | done |
| 010 | the library gives a service the option `--probe` | done |
| 015 | the health check in the configuration of every image | done |
| 015 | the tag family `chart/v…` in the workflow, its checks and the ruleset; open question 4 is answered: the chart is part of the MVP | done |
| 007 | nothing: it lists the chart among the signed artifacts already (V1) | – |
| 012 | Run a gateway locally uses the format `compose`; Deploy a first gateway to Kubernetes and Deploy to Kubernetes use the chart; a reference page for the options of the chart | with the implementation |

## Open questions

None. Decided as proposed (Andreas, 2026-12-29):

1. **No draining at a stop under Compose in the MVP.** A `pre_stop` hook on Envoy that calls `/envoy/drain` works: with `drainTime: 8s` the stop took 8.7 seconds and every request in that time succeeded (tested). But the hook needs `bash` in the Envoy image, which has neither `curl` nor `wget` (tested), and a hook that fails stops nothing: all containers kept running (tested). One Envoy on one machine interrupts traffic at every restart anyway. The question returns with VMs (R-04), where several machines stand behind a load balancer.
2. **Wasm modules in a local layout are copied in with `oras cp`.** `gwr bundle` wants an empty directory, so the copy follows every bundle. The policy for client ID and secret is a module, so the first gateway with a contract meets this, and the tutorial shows the line. There it runs once, because the tutorial copies each bundle into the layout. Later `gwr bundle` could copy the modules from the layout that `gwr render --wasm-dir` reads, or `gwr run` (C-05) could do it.
3. **The listener is published on `127.0.0.1`.** A machine behind a load balancer opens it with a second Compose file, and the guide shows the two lines.
4. **The options of the chart** are those of the table. The chart holds no resource of a monitoring system.
5. **The chart has a version of its own,** and its schema refuses values it does not know. The alternative was the version of `gwr`: one number for the pipeline, but a new chart with every release.
6. **Names:** the option `--probe`, the block `compose` and its fields `layout`, `credentialsEnvFile`, `credentialsDirectory` and `registryAuthFile`.
