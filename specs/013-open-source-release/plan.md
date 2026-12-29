# 013 Plan

How the repository gets ready for the release. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
LICENSE                            # Apache License 2.0, unchanged
NOTICE                             # project name, copyright line
CONTRIBUTING.md                    # from drafts/
SECURITY.md                        # from drafts/
CODE_OF_CONDUCT.md                 # Contributor Covenant 3.0, with the way to report
README.md                          # status, license, trademark line, links to the three files
.github/ISSUE_TEMPLATE/bug.yml
.github/ISSUE_TEMPLATE/feature.yml
.github/ISSUE_TEMPLATE/config.yml  # no blank issues; links to Discussions and the security policy
.github/pull_request_template.md
.github/dependabot.yml             # gomod in / and /wasm, github-actions
.github/workflows/ci.yml           # new jobs: sign-off, licenses, secrets
.gitleaks.toml                     # allow list for the test data
scripts/check-signoff.sh           # every commit of the pull request has Signed-off-by
scripts/check-licenses.sh          # license of every linked module is allowed
scripts/release/                   # its verb notices writes the notices file of a release (spec 015)
third_party/notices/               # licenses that a module does not hold
```

## Checks in CI

- **Sign-off.** The job lists the commits between the base and the head of the pull request, without merges, and fails on one whose message has no `Signed-off-by:` line with the author's address. It needs no GitHub App and no token beyond reading the repository.
- **Licenses.** The job runs `go list -deps` for every binary in `/` and for every module in `wasm/`, built for `wasip1`. For each module it reads the license file in the module cache and compares it with the allowed list. An unknown text fails, so a new dependency is looked at once. The module `github.com/andreaseri/gatewright` itself and the copy in `third_party/` are named in the script.
- **Secrets.** The job runs gitleaks, pinned by version and checksum, on the commits of the pull request. `.gitleaks.toml` allows the 24 places of the spec and `testdata/bundles/` by path and rule, not by commit, so a regenerated golden file still passes.
- All three run without network access except for the download of gitleaks, and none receives a secret.

## Notices in releases

`scripts/release` writes `THIRD_PARTY_NOTICES` for one binary: the name, version and full license text of every module it links, and the licenses that stand only in a source file or in `third_party/notices/` (spec 015, plan). The release scripts (spec 015) put the file, `LICENSE` and `NOTICE` into each archive, into `/licenses/` of each image and into each Wasm module.

## Renaming

Only if the name changes.

1. Register the `.org` domain. Create the organization.
2. Merge or close every open pull request.
3. Run one script in the CLI. It replaces the API group, the error type addresses, the module path and the word in prose, in that order, and regenerates the golden files with `make golden-update`.
4. `make check`, `make envoy-validate` and `make e2e` pass.
5. Rename the repository. Update the project instructions and the project memory.

A test then searches the tree for the old name, owner and domain (acceptance criterion 9).

## Settings

In the order of the spec. The owner sets them in the web interface; `gh api` can read them back for a check (assessed: the paths were not tried):

- `repos/{owner}/{repo}`: `visibility`, `has_discussions`, `has_wiki`, `security_and_analysis`.
- `repos/{owner}/{repo}/private-vulnerability-reporting`.
- `repos/{owner}/{repo}/rulesets`.
- `repos/{owner}/{repo}/community/profile`: lists the license, the code of conduct, the contributing and security files.

## Order

The spec lists eight steps. Steps 1 and 2 are decisions. Step 3 and step 4 are one pull request each. Steps 6 to 8 happen on one day, by the owner.
