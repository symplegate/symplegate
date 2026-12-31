# 016 Tasks

Work through in order, after the tasks of specs 004 and 011. The release tasks need the scripts of spec 015. Tick off each task when its tests pass. Tasks marked "owner" are steps of the owner of the repository, not code.

## Specs first

- [x] Spec 011: the four keys in `helm-values` and `containers`; the format `compose`; `Gateway.spec.compose` with its forms; the rule of `WORKLOAD_SECRET_STORE`; the row R-03 and the lines under Out of scope
- [x] Spec 001: `compose` in the schema of `Gateway` and `GatewayOverride`
- [x] Spec 004: Outside Kubernetes points here
- [x] Spec 004: the option `--probe`
- [x] Spec 010: `--probe` in the library
- [x] Spec 015: the health check in the configuration of an image
- [x] Spec 015: the tag family `chart/v…`; its open question 4

## Values

- [x] `name`, `labels`, `service.port` and `networkPolicy.ingress` in `helm-values` and `containers`; golden files updated
- [x] The template lines of spec 011 and its test use the new keys

## The chart

- [x] `deploy/helm/gatewright/` with `Chart.yaml`, `values.yaml`, `values.schema.json`, the templates, `README.md` and `LICENSE`
- [x] Test: the chart with its defaults equals `--format kubernetes` for every golden case, with Helm 3 and Helm 4 (criterion 1)
- [x] Test: schema and Kubernetes version (criterion 2)
- [x] Test: every option, the two failures and `extraObjects` (criterion 3)
- [x] The cluster tests install with the chart; an upgrade that adds a disruption budget replaces no pod (criterion 4)

## Release of the chart

- [x] `scripts/release-chart.sh`: fixed dates, Helm 4, the same tag with another digest fails (criterion 5)
- [x] `release.yml`: the tag family `chart/v…` with the checks of spec 015; `make release-test` runs the steps
- [ ] (owner) The ruleset for tags covers `chart/*`
- [ ] Tag `chart/v0.1.0-rc.1`

## Probe

- [x] `gwr-agent --probe` (criterion 14)
- [x] `--probe` in the library of spec 010, and in the helper of the workload tests
- [x] The health check in `scripts/release-image.sh`; `make compose` runs the images as a release builds them, without a stand-in

## The format `compose`

- [x] Schema and load: `Gateway.spec.compose`, also in an override; forms (criterion 15)
- [x] `WORKLOAD_SECRET_STORE` by format (criterion 15)
- [x] `internal/workload/compose.go`; golden files for every case and a case with an `env` store (criteria 6, 16 and 17)
- [x] `make compose` and its step in the job `pod`: start, request, rights, ports (criteria 7 to 9)
- [x] Restarts, and a restart of Docker (criterion 10)
- [x] A new bundle in the layout, and the layout replaced in a loop (criterion 11)
- [x] Start without a bundle (criterion 12)
- [x] Dollar signs in the trust configuration and in the credentials file; a client with a credential from `compose.credentialsEnvFile` (criterion 13)
- [x] Try `compose.credentialsDirectory` and `compose.registryAuthFile`, which the spec has not tested, and write the result into the spec
- [ ] Set status in `spec.md` to "implemented"

## Documentation

- [ ] Its pages on the documentation site (spec 012): Run a gateway locally with the format `compose`; Deploy a first gateway to Kubernetes and Deploy to Kubernetes with the chart; a reference page for the options of the chart
