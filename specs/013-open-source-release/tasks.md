# 013 Tasks

Work through in order. Tick off each task when its check passes. Tasks marked (owner) are decisions or settings that only Andreas can make.

## Decisions

- [x] (owner) License: Apache License 2.0 (2026-12-27)
- [x] (owner) Name: Symplegate (2027-01-01)
- [x] (owner) Short name: `spg`, with the prefix `spg-` and the variables `SPG_*` (2027-01-01)
- [x] (owner) Rights: no part belongs to an employer or a client (2026-12-27)
- [x] (owner) Owner of the repository: the organization `symplegate` (2027-01-01)
- [x] (owner) History: it stays (2027-01-01)
- [x] (owner) Images at `ghcr.io/symplegate/...`, the site at `https://symplegate.org/`, the SDK with an import path at GitHub (2027-01-01)
- [x] (owner) Order: spec 010, parts A and B of spec 019, the transfer, the rename, the tags (2027-01-01)
- [x] (owner) Sign-off on every commit: required (2026-12-29)
- [x] (owner) Contact for the code of conduct: `conduct@gatewright.org` (2026-12-30)
- [x] Record the decisions in `docs/concept.md`, open decision 8, and update this spec

## Name

- [x] (owner) Register `symplegate.org` and `symplegate.com` (2027-01-01)
- [x] (owner) Create the GitHub organization `symplegate` (2027-01-01)
- [ ] (owner) Decide whether to register `simplegate.org` and `simplegate.dev`, the spoken form, and forward them
- [x] (owner) Set up `conduct@` at the new domain and test it (2027-01-01)
- [x] (owner) The Claude GitHub App in the organization (2027-01-01)
- [ ] (owner) In the organization: a payment method, and a budget for Actions as the need grows
- [x] (owner) Transfer the repository as `symplegate/symplegate`, before the rename (2027-01-01)
- [x] Rename in one pull request: owner, API group, namespace of the SOAP faults, module path, prose, the short name, golden files (plan, Renaming)
- [x] Publish new candidates under the new names (spec 015)
- [x] Test that the tree no longer holds the old name, short name, owner or domain
- [ ] Convert the branches of the drafts #129 and #132 (plan, A branch that was open)
- [x] Update specs 001, 007, 012, 014 and 015 where they name the owner, the module path or an address

## Files

- [x] `LICENSE` and `NOTICE` (with spec 015)
- [x] `CONTRIBUTING.md` and `SECURITY.md` from `drafts/`; remove `drafts/`
- [x] `CODE_OF_CONDUCT.md`
- [x] The contact in `CODE_OF_CONDUCT.md`
- [x] `README.md`: status, license, trademark line, links
- [x] Issue forms, `config.yml` and the pull request template
- [x] License files next to copied code that lacks one: every copy has one (checked 2026-12-30)

## Checks

- [x] Check of the sign-off, in the CI job `smoke`
- [x] Check of the licenses of linked modules, with the allowed list, in `make check`
- [x] Check for secrets, with `.gitleaks.toml`, in the CI job `smoke`
- [x] `.github/dependabot.yml`; actions pinned by commit
- [x] Once the pull requests that were open before the check of the sign-off are merged or closed, and at the latest before the repository becomes public: take its two exceptions out of `scripts/check-signoff.sh`
- [x] Script that writes the notices file; the release scripts add it, `LICENSE` and `NOTICE` to every archive, image and Wasm module (with spec 015)

## Release

- [x] (owner) The domain `symplegate.org` verified for the organization, in its Pages settings (2027-01-01). Its TXT record stays
- [x] Immutable releases on, before `v0.1.0-rc.2` (2027-01-01)
- [x] Settings before the switch: Dependabot alerts, Discussions, description, topics, merged branches deleted on their own (2027-01-01)
- [x] (owner) Public packages allowed in the organization (2027-01-02)
- [x] Once `v0.1.0-rc.2` is out and no page names the old candidates: delete their release and tags, after the owner has agreed to the list (2027-01-01)
- [x] (owner) Delete the five packages of the old candidates (2027-01-01)
- [x] Delete the merged branches, after the owner has agreed to the list (2027-01-01)
- [x] Right before the switch, repeat the scan for secrets on all commits: `sh scripts/check-secrets.sh --all`. Scan the logs of the runs of GitHub Actions as well, because they become public too, and the script reads only commits (2027-01-01)
- [x] (owner) Switch the repository to public, on a date that the owner chooses (2027-01-02)
- [x] Right after it: private vulnerability reporting, secret scanning with push protection, Dependabot security updates, approval for workflows from forks (2027-01-02)
- [x] The ruleset for `main` and the two for tags (spec 015) (2027-01-02)
- [x] (owner) Make the packages public, each on its own (2027-01-02)
- [x] Check the settings and the community profile through the API (criteria 6, 7, 8 and 10) (2027-01-02)
- [x] Check without a login: `go get` of the SDK, a pull of each image, the module and the chart, a download of `spg` (2027-01-02)
- [x] The pull request below, To change at the switch (2027-01-02)
- [x] (owner) The secret `SITE_PROVIDER`, and a mail to `info@symplegate.org` that arrives (spec 012, Legal pages) (2027-01-02)
- [x] GitHub Pages on, with the domain `symplegate.org` (spec 012); (owner) its DNS records (2027-01-02)
- [x] Once the site is online: its address in the settings of the repository and in `README.md` (2027-01-02)
- [ ] (owner) First release, `v0.1.0` (spec 015)

## To change at the switch

One pull request, merged once the packages are public as well: without a login, `make demo` needs both (collected 2027-01-01 on `31f45cc2`). `release.yml` keeps its login: it writes to the registry, and the first package of a new policy starts private.

- [x] The site no longer asks for a login to read: Install spg, Run a gateway locally, Deploy a first gateway to Kubernetes, Deploy to Kubernetes, Project status, Helm chart and SDK. In the tutorial for Kubernetes, the login to the reader's own registry stays
- [x] Every page of the site says that Symplegate is in development (spec 012, Publishing)
- [x] `ci.yml`, job `pod`: the login of Docker before `make demo` and the right `packages: read` go. `GH_TOKEN` stays, because `gh` asks the API
- [x] `scripts/author.sh`: the login of Git through `gh` goes, with its comment
- [x] The comments in `site.yml` (`PAGES_DEPLOY`), `scripts/demo.sh` and the `Makefile` (`demo`). `gh` still needs a login for the demo, of any account: `gh release view` refuses to work without one (tested)
