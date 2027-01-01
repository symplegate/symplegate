# 013 Plan

How the repository gets ready for the release. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
LICENSE                            # Apache License 2.0, unchanged
NOTICE                             # project name, copyright line
sdk/NOTICE                         # a copy of it
CONTRIBUTING.md
SECURITY.md
CODE_OF_CONDUCT.md                 # Contributor Covenant 3.0, with the way to report
README.md                          # status, license, trademark line, links to the three files
.github/ISSUE_TEMPLATE/bug.yml
.github/ISSUE_TEMPLATE/feature.yml
.github/ISSUE_TEMPLATE/config.yml  # no blank issues; links to Discussions and the security policy
.github/pull_request_template.md
.github/dependabot.yml             # gomod in /, /sdk and /wasm, github-actions
.github/workflows/ci.yml           # steps for the sign-off and the secrets, in the job smoke
.gitleaks.toml                     # allow list for the test data
scripts/check-signoff.sh           # every commit of the pull request has Signed-off-by
scripts/check-secrets.sh           # gitleaks on a range of commits, or on all
scripts/gitleaks-release.txt       # its version and checksums
scripts/check-licenses.sh          # license of every linked module is allowed, sdk/NOTICE equals NOTICE; make licenses
scripts/release/                   # its verb licenses does that for one system; notices writes the notices file of a release (spec 015)
third_party/licenses.txt           # the hash and the license of each text that a person has read
third_party/notices/               # licenses that a module does not hold
```

## Checks in CI

No check has a job of its own, because GitHub rounds every job up to a full minute (spec 001, plan, CI).

- **Sign-off.** A step of the job `smoke`, which runs for every pull request, also for one that changes only documents. `scripts/check-signoff.sh` lists the commits between the base and the head without merges, which are the two parents of the commit that GitHub checks out. It fails on one without a `Signed-off-by:` line with the address of its author or committer. It needs no GitHub App and no token beyond reading the repository.
- **Addresses.** Dependabot signs with `support@github.com` (tested on public repositories). The addresses `noreply@anthropic.com` and `noreply@github.com` belong to no person, so a sign-off with one of them does not count.
- **Licenses.** `make licenses`, a part of `make check`. `release licenses <package>...` shares the code that finds the license files with `release notices` (spec 015): it reads every file named like a license, such as `LICENSE`, `COPYING` or `GO-LICENSE`, in the directory of every linked package and above it, up to the root of its module. A module without one in its root fails. A license that stands only in the comment of a source file is printed into the notices, but not checked. A package of this repository counts too, so a copy in `third_party/` with a license of its own is checked. The script runs it for the four systems of the archives and for the Wasm modules.
- **The hash of a text** is the SHA-256 of its words, without the lines that name the holder of the copyright. The 30 modules linked on 2026-12-30 have ten different texts.
- **Secrets.** A step of the job `smoke`. `scripts/check-secrets.sh` downloads gitleaks, pinned by version and checksum. It read the 881 commits of all branches in 2 seconds on a laptop (tested). `git log --remerge-diff --text` gives it what a person changed in a merge and what stands in a binary file; without that it missed a key in each (tested). gitleaks ends with success if Git fails, so the script fails if it prints an error. `.gitleaks.toml` allows places by path and rule, not by commit, so a regenerated golden file still passes.
- **History.** Both steps need every commit of the pull request, so `smoke` fetches the whole history. That takes the job `check` 6 seconds, and took `smoke` 5 for two commits (tested).
- None of the checks receives a secret, and only the download of gitleaks needs the network.

## Notices in releases

`scripts/release` writes `THIRD_PARTY_NOTICES` for one binary: the name, version and full license text of every module it links, and the licenses that stand only in a source file or in `third_party/notices/` (spec 015, plan). The release scripts (spec 015) put the file, `LICENSE` and `NOTICE` into each archive, into `/licenses/` of each image and into each Wasm module.

## Renaming

The name becomes Symplegate, the short name `spg` and the owner the organization `symplegate` (spec, Name and Home of the project). The rename is one pull request with a commit for each of the steps 4 to 6 (spec, What the rename changes). It follows spec 010, the parts A and B of spec 019 and the transfer.

1. Merge every open pull request. The drafts #129 and #132 stay open and are converted afterwards. No CLI session holds other work that is not on `main`, and none pushes during the transfer.
2. Andreas prepares the organization: a payment method and a budget for Actions, the Claude GitHub App, and `conduct@symplegate.org`, which he has tested. Then he transfers the repository as `symplegate/symplegate`.
3. `git remote set-url origin` in the main checkout names the new address. All worktrees share it.
4. On a branch from `main`, `sh specs/013-open-source-release/rename.sh names` replaces the names. Its result is one commit, which nobody edits, so a reviewer can repeat it.
5. `sh specs/013-open-source-release/rename.sh derived` builds again what follows from the names. Its result is the second commit.
6. The third commit holds what a person changes (By hand).
7. Every check of CI passes on the machine before the one push: `make check`, `envoy-validate`, `e2e`, `e2e-validators`, `fuzz` with the packages of `ci.yml`, `cosign`, `release-test`, `pod`, `cluster`, `compose`, `site` and `site-check`. `xsd-suite` runs too, because `Makefile` changes.
8. The release session publishes new candidates, in the order of spec 019 (plan, Release). Each tag needs the word of Andreas.

If `main` moves before the push, steps 4 and 5 run again on the new `main`, and the commits written by hand are picked onto the result.

### What the script replaces

In this order, and in the case written, in the tracked files and in their paths:

| Old | New |
| --- | --- |
| `a gwr`, also in quotes or a code span | `an spg`: the short name is read letter by letter |
| `ghcr.io/andreaseri/gatewright` | `ghcr.io/symplegate` |
| `andreaseri.github.io/gatewright` | `symplegate.org` |
| `localhost:1313/gatewright/` | `localhost:1313/`: the site lies at the root of its domain |
| `andreaseri/gatewright` | `symplegate/symplegate` |
| `gatewright`, `Gatewright`, `GATEWRIGHT` | `symplegate`, `Symplegate`, `SYMPLEGATE` |
| `gwr`, `Gwr`, `GWR` | `spg`, `Spg`, `SPG` |
| `6777722d` | `7370672d`: `gwr-` in the made-up digests of the tests |

The row with `andreaseri/gatewright` gives the module path and the links to the repository. The one with `gatewright` gives the API group, the namespace of the SOAP faults, the chart and the address for reports about conduct.

### What stays

- `andreaseri` where it stands alone. It is the Git user name of the maintainer (`CLAUDE.md`).
- `gWR` and `gWr`. They are chance hits in the base64 of test credentials and in the vendored `mermaid.min.js`. The other forms have no chance hit (tested on `a325f3fb`).
- A line that names both the old and the new name. It tells the history and is written by hand. Today these are the open decisions 8 and 29 in `docs/concept.md`.
- `specs/013-open-source-release/`, which tells the same history. Its statements about the project of today get the new name by hand.

### What is built again

`gofmt` sorts the imports and `go mod tidy` the requirements. `scripts/golden-bundle.sh` writes `testdata/bundles/0.1.0/`, whose files are named by their digests. The bundle of a release never changes, but there is no release yet. `make golden-update`, the test `TestSiteExamples` and `make site-data` write the golden files, the examples and the data of the site. In these files only digests and the order of sorted names change (tested on `a325f3fb`: 193 files).

### By hand

- Tests that state a digest or the order of names.
- The lines and the spec that the script leaves alone.
- The pages about the candidates: until `v0.1.0-rc.2` no artifact has the new names, and the pages say so.
- A test in `test/ci` that searches the tree for the old names (acceptance criterion 9). It exempts what the script leaves alone.

### A branch that was open

Its session converts it with the same script, here for the commit `<names>` of step 4 on `main`:

```sh
git merge <names>^      # the last state with the old names
sh specs/013-open-source-release/rename.sh names
git commit -s
git merge -s ours <names>  # the same change, so the branch keeps its files
git merge origin/main
```

## Settings

In the order of the spec. The owner sets them in the web interface, or a session sets them with `gh api` once the owner has said yes. `gh api` also reads them back for a check (assessed: the paths for a public repository were not tried):

- `repos/{owner}/{repo}`: `visibility`, `has_discussions`, `has_wiki`, `security_and_analysis`.
- `repos/{owner}/{repo}/private-vulnerability-reporting`.
- `repos/{owner}/{repo}/rulesets`.
- `repos/{owner}/{repo}/immutable-releases`.
- `repos/{owner}/{repo}/community/profile`: lists the license, the code of conduct, the contributing and security files.

## Order

The spec lists nine steps. Steps 1 and 2 are decisions. Step 3 is the transfer by the owner and one pull request. Step 4 is one pull request. Steps 7 and 8 happen on one day, except for the DNS records and the certificate of the site, which can take longer. Step 9 has no date.
