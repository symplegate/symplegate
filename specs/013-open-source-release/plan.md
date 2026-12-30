# 013 Plan

How the repository gets ready for the release. The spec in [spec.md](spec.md) is authoritative; this plan may change without changing the spec.

## Files

```text
LICENSE                            # Apache License 2.0, unchanged
NOTICE                             # project name, copyright line
CONTRIBUTING.md
SECURITY.md
CODE_OF_CONDUCT.md                 # Contributor Covenant 3.0, with the way to report
README.md                          # status, license, trademark line, links to the three files
.github/ISSUE_TEMPLATE/bug.yml
.github/ISSUE_TEMPLATE/feature.yml
.github/ISSUE_TEMPLATE/config.yml  # no blank issues; links to Discussions and the security policy
.github/pull_request_template.md
.github/dependabot.yml             # gomod in / and /wasm, github-actions
.github/workflows/ci.yml           # steps for the sign-off and the secrets, in the job smoke
.gitleaks.toml                     # allow list for the test data
scripts/check-signoff.sh           # every commit of the pull request has Signed-off-by
scripts/check-secrets.sh           # gitleaks on a range of commits, or on all
scripts/gitleaks-release.txt       # its version and checksums
scripts/check-licenses.sh          # license of every linked module is allowed; make licenses
scripts/release/                   # its verb licenses does that for one system; notices writes the notices file of a release (spec 015)
third_party/licenses.txt           # the hash and the license of each text that a person has read
third_party/notices/               # licenses that a module does not hold
```

## Checks in CI

No check has a job of its own, because GitHub rounds every job up to a full minute (spec 001, plan, CI).

- **Sign-off.** A step of the job `smoke`, which runs for every pull request, also for one that changes only documents. `scripts/check-signoff.sh` lists the commits between the base and the head without merges, which are the two parents of the commit that GitHub checks out. It fails on one without a `Signed-off-by:` line with the address of its author or committer. It needs no GitHub App and no token beyond reading the repository.
- **Start of the sign-off.** The script asks Git when it came to `main`: the date of the first merge there that holds it. It compares this date with the time at which the pull request was opened and with the author date of each commit. So nobody writes a date or a number of a pull request into the script. A person can set the author date of a commit, so the exceptions for older pull requests and commits go before the repository becomes public.
- **Addresses.** Dependabot signs with `support@github.com` (tested on public repositories). The addresses `noreply@anthropic.com` and `noreply@github.com` belong to no person, so a sign-off with one of them does not count.
- **Licenses.** `make licenses`, a part of `make check`. `release licenses <package>...` shares the code that finds the license files with `release notices` (spec 015): it reads every file named like a license, such as `LICENSE`, `COPYING` or `GO-LICENSE`, in the directory of every linked package and above it, up to the root of its module. A module without one in its root fails. A license that stands only in the comment of a source file is printed into the notices, but not checked. A package of this repository counts too, so a copy in `third_party/` with a license of its own is checked. The script runs it for the four systems of the archives and for the Wasm modules.
- **The hash of a text** is the SHA-256 of its words, without the lines that name the holder of the copyright. The 30 modules linked on 2026-12-30 have ten different texts.
- **Secrets.** A step of the job `smoke`. `scripts/check-secrets.sh` downloads gitleaks, pinned by version and checksum. It read the 881 commits of all branches in 2 seconds on a laptop (tested). `git log --remerge-diff --text` gives it what a person changed in a merge and what stands in a binary file; without that it missed a key in each (tested). gitleaks ends with success if Git fails, so the script fails if it prints an error. `.gitleaks.toml` allows places by path and rule, not by commit, so a regenerated golden file still passes.
- **History.** Both steps need every commit of the pull request, so `smoke` fetches the whole history. That takes the job `check` 6 seconds, and took `smoke` 5 for two commits (tested).
- None of the checks receives a secret, and only the download of gitleaks needs the network.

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
