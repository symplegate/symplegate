# 021 Tasks

Work through in order. Tick off each task when its tests pass. Milestone 2 starts when its phase is decided (spec, open question 1).

## Milestone 1: the cluster test and the guide

- [ ] The backend of the test helper ends in four ways: `close`, `exit`, `linger`, `gone`
- [ ] The client of the test helper watches over several connections and reports the first and the last answer per status
- [ ] Spec 011: the cluster test of this spec among the cluster tests
- [ ] The cluster test behind a Service: a backend that closes, and one that answers `404` for 15 seconds (criterion 1)
- [ ] The cluster test behind a headless Service with a `preStop` sleep (criterion 1)
- [ ] Spec 012: the guide in the list of pages, For API teams; the count of pages in the spec, the plan and `test/site`
- [ ] The guide "Remove backend instances without failed requests", without the step about the policy (criterion 2)

## Milestone 2: specs first

- [ ] Spec 003: the adapter `spg.upstream` in the tables of adapters and directions, its details, cluster features, the added rule of `RENDER_CONFLICT`
- [ ] Spec 002: `spg.upstream` under A second instance of a definition
- [ ] Spec 020: the age among the protected fields of a cluster, if it is not there yet

## Milestone 2: the adapter

- [ ] `schemas/adapters/spg.upstream.json` and the adapter with its direction (criterion 5)
- [ ] The options of a cluster from the chains of an API, with the clashes inside a chain and across chains
- [ ] The cluster of an API takes `max_connection_duration` (criteria 3 and 4)
- [ ] `RENDER_CONFLICT` in `validate` and `render`, with its places (criterion 6)
- [ ] An override changes one environment (criterion 7)
- [ ] `spg explain` shows the instance (criterion 8)

## Milestone 2: with Envoy

- [ ] A changed age ends no stream; connections are replaced after the age and no request fails (criterion 9)
- [ ] The cluster test with `maxAge: 10s` (criterion 10)
- [ ] `envoy --mode validate` accepts the golden case (criterion 11)

## Milestone 2: documentation

- [ ] Spec 012: the adapter in the reference; the guide gets its step about the policy
- [ ] The reference of the findings names the added rule of `RENDER_CONFLICT`
