# 013 Tasks

Work through in order. Tick off each task when its check passes. Tasks marked (owner) are decisions or settings that only Andreas can make.

## Decisions

- [x] (owner) License: Apache License 2.0 (2026-12-27)
- [ ] (owner) Name
- [x] (owner) Rights: no part belongs to an employer or a client (2026-12-27)
- [ ] (owner) Owner of the repository: organization or user account
- [ ] (owner) History: keep it, or start a new repository
- [x] (owner) Sign-off on every commit: required (2026-12-29)
- [ ] Record the decisions in `docs/concept.md`, open decision 8, and update this spec

## Name

Only if the name changes.

- [ ] (owner) Register the `.org` domain and create the organization
- [ ] Rename in one commit: API group, error type addresses, module path, prose, golden files
- [ ] Test that the tree no longer holds the old name, owner or domain
- [ ] Update specs 001, 007 and 012 where they name the owner, the module path or an address

## Files

- [x] `LICENSE` and `NOTICE` (with spec 015)
- [ ] `CONTRIBUTING.md` and `SECURITY.md` from `drafts/`; remove `drafts/`
- [ ] `CODE_OF_CONDUCT.md`
- [ ] `README.md`: status, license, trademark line, links
- [ ] Issue forms, `config.yml` and the pull request template
- [ ] License files next to copied code that lacks one

## Checks

- [ ] CI job for sign-off
- [ ] CI job for the licenses of linked modules, with the allowed list
- [ ] CI job for secrets, with `.gitleaks.toml`
- [ ] `.github/dependabot.yml`; actions pinned by commit
- [ ] Script that writes the notices file; the release scripts add it, `LICENSE` and `NOTICE` to every archive, image and Wasm module (with spec 015; the archives are still open)

## Release

- [ ] (owner) Transfer the repository to the organization
- [ ] (owner) Settings before the switch: private vulnerability reporting, secret scanning with push protection, Dependabot, Discussions, description and topics
- [ ] Repeat the scan for secrets on all commits
- [ ] (owner) Switch the repository to public
- [ ] (owner) Ruleset for `main`; approval for workflows from forks
- [ ] Check the settings and the community profile through the API
- [ ] (owner) First release, `v0.1.0` (spec 015); GitHub Pages on (spec 012)
