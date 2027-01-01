# 016 Plan

How the chart and the format `compose` are built. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Layout

```text
deploy/helm/symplegate/
  Chart.yaml               # version 0.0.0, kubeVersion; no appVersion
  values.yaml              # the options of the platform, and symplegate: {}
  values.schema.json
  README.md, LICENSE, NOTICE
  templates/               # serviceaccount, deployment, service, networkpolicy,
                           # poddisruptionbudget, horizontalpodautoscaler, extra
internal/workload/
  compose.go               # the Compose file as own types, from the same Pod value as the other formats
  format.go                # the four keys in containers and helm-values; the format compose
internal/validate/workload.go    # WORKLOAD_SECRET_STORE by format
internal/probe/              # the request of --probe, for the agent; sdk/internal/probe is its copy for the services
cmd/spg-agent/               # the option --probe
sdk/extproc/                 # the same option for services (spec 010)
scripts/release-image.sh     # the health check in the configuration of every image (spec 015)
schemas/v1alpha1/            # compose in gateway.json and gatewayoverride.json
scripts/release-chart.sh     # the chart as an OCI artifact in a layout, called by release-artifact.sh (spec 015)
scripts/helm.sh              # Helm 3 and Helm 4, pinned in scripts/helm-release.txt
testdata/workload/           # <run>.compose.yaml beside the other formats; a case with an env store
test/e2e/workload/           # the chart in the cluster tests
test/e2e/compose/            # the Compose tests
```

No new Go dependency. `spg` writes the Compose file with `internal/canonical`, like every other output.

## The chart

- **Templates only place values.** The Deployment is the template of spec 011 with the scheduling fields of the platform beside `symplegate.pod`:

  ```yaml
  {{- $g := .Values.symplegate }}
  metadata:
    name: {{ $g.name }}
  spec:
    {{- if hasKey $g "replicas" }}
    replicas: {{ $g.replicas }}
    {{- end }}
    selector:
      matchLabels: {{- toYaml $g.labels | nindent 6 }}
    strategy: { type: RollingUpdate, rollingUpdate: { maxUnavailable: 0 } }
    template:
      spec:
        {{- toYaml $g.pod | nindent 6 }}
        initContainers: {{- toYaml $g.initContainers | nindent 8 }}
        containers:
          - name: envoy
            {{- toYaml $g.envoy | nindent 10 }}
        volumes: {{- toYaml $g.volumes | nindent 8 }}
  ```

- **`hasKey` for `replicas`,** not a test for a value: `replicas: 0` is a number that a `Gateway` may state.
- **The ServiceAccount takes its name from `symplegate.pod.serviceAccountName`,** which is `kubernetes.serviceAccount` if the `Gateway` sets it. Every other resource takes `symplegate.name`.
- **Every `toYaml` of a map or a list goes through one helper,** which fails if the result is empty.
- **`extraObjects`** is written with `toYaml` and never passed to `tpl`, so `{{` in a manifest stays text.
- **The schema** is draft-07, which Helm 3 and Helm 4 both read (tested). It checks the keys below `symplegate` and the options of the platform. Below `pod` it checks only `serviceAccountName`, and nothing below `initContainers`, `envoy` and `volumes`.
- **The package.** `scripts/release-chart.sh` takes the chart from the commit with `git archive`, which gives every file the date of the commit, and runs `helm package --version` with Helm 4. `scripts/release json` turns the `Chart.yaml` of the package into the config, and `oras push` writes the artifact into a layout. `scripts/release-artifact.sh` then asks the registry for the tag and copies the artifact, as for a module (spec 015).
- **Both Helm versions are pinned** in `scripts/helm-release.txt`, with a checksum for Linux and macOS on amd64 and arm64. So `make release-test` runs on the machine of a developer without further settings. `scripts/helm.sh` downloads them, for the cluster tests too.

A prototype of the chart with these templates gave the results that the spec marks as tested.

## The format `compose`

- **One more arrangement of the `Pod` value.** Images, users, variables, arguments, mounts and memory are read from the value that the other formats print. Only what the table "From the pod to Compose" lists is written anew.
- **Memory** is written in bytes or with the suffixes of Compose (`512m`), from the same quantity as the limit of the pod.
- **Variables are quoted with single quotes** in the YAML, and `$` is doubled by the function that the other formats use.
- **Owner and mode of a memory volume** go into the mount options of its `tmpfs` (`uid`, `gid`, `mode`, `size`). The local volume driver mounts it when the first container starts (assessed from the result: the modes were right in every container).
- **`spg-volumes` runs `chown` and `find`.** A `chmod` failed, because root without `FOWNER` no longer owned the directory (tested). A new named volume has mode 0755, which is what the agent needs. `find` gives each socket in `spg-proc` to the user of its service and deletes the others. Root may delete there, because the directory belongs to it.
- **The mount of the layout** is the directory above `compose.layout`, and `bundle.layout` in the configuration of the agent ends with the last segment of the path. For `layout: bundles/main` these are `./bundles` and `/etc/spg/bundle/main`. A path of one segment, such as `main`, mounts `.`.
- **`registry.allowedSources`** is written as for the pod. With a layout the agent compares only the names of the modules with it (spec 004).
- **`env_file`** is written in its long form, `{ path, format: raw }`. `required` keeps its default `true` (documented), so a missing file stops `up` with its name.

## The probe option

- **The request.** `--probe` opens no socket file and reads no bundle. It sends `GET /ready` to the address of `listen` (the agent) or of `SPG_PROC_LISTEN` (a service), and to `127.0.0.1` if that names no host or every address. It waits at most two seconds and ends with 0 or 1. It takes no proxy from the environment.
- **The output.** It prints nothing on success and the reason otherwise, which `docker inspect` shows with the health of the container.
- **The agent** reads its whole configuration, as at its start, so a configuration that it refuses is not healthy.
- **A service** reads only `SPG_PROC_LISTEN`. `Main` looks at the arguments before anything else and refuses every other one with exit code 2. Otherwise a mistake in a health check would start a second service in the container every 30 seconds.
- **The images.** `scripts/release-image.sh` writes `"Healthcheck": {"Test": ["CMD", "/<name>", "--probe"]}` into the configuration, next to the entry point. So every command that it packs needs the option, also the helper of the workload tests.

## Testing

- **Golden tests** for `compose`, in the cases that exist and in a new one with an `env` store and a `compose` block. `docker compose config` reads each golden file in the job that has Docker.
- **Chart against the format `kubernetes`:** criterion 1, for every golden case and both Helm versions, as a step of `make cluster`, where both Helm versions are installed. It needs no cluster. The comparison sorts maps and ignores nothing else.
- **Options of the chart:** one table of values files and expected fields, criteria 2 and 3.
- **Cluster:** criterion 4 replaces the `kubectl apply` of the cluster tests with `helm upgrade --install`. The format `kubernetes` keeps its server-side dry run (spec 011, criterion 2).
- **Compose tests** (`make compose`, a step of the job `pod`): criteria 7 to 14, with the images as `scripts/release-image.sh` builds them, the helper of spec 011 as local services, because it can say what a service reaches, and a backend outside the project, so that a stop of the project does not take it away.
  - A crash is a `kill -9` of the process from the machine. `docker kill` does not trigger a restart policy (tested).
  - The gateway of the test has a name of its own, because Compose finds a project by its name. `scripts/compose.sh` stops if the project exists, and removes it after a signal too.
  - The test prints the versions of Docker and Compose. The guide names the versions of the spec as the oldest that are known to work.
- **Health checks:** `make release-test` reads the check from the image of each architecture and waits until Docker calls both validators healthy (criterion 14).
- **Release steps** against the registry for tests: criterion 5, in `make release-test` (spec 015).

## Minutes of GitHub Actions

Measured on a developer machine: the Compose tests add about two and a half minutes to the job `pod`, the chart comparison a few seconds to the cluster tests. A tag `chart/v…` takes about two minutes.
