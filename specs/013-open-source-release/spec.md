# 013 Open-Source Release

Status: draft

Symplegate becomes an open-source project once the first runnable version with policies exists (open decision 8). This spec states what must be settled and present before the repository becomes public: the license, the name, the home of the project, the rules for contributions and for security reports, and the settings of the repository. It also states the order of the steps.

Background: [docs/concept.md](../../docs/concept.md), section "Open-Source Project" of the platform wishlist, and open decision 8. The documentation site ([spec 012](../012-documentation-site/spec.md)) goes online with this release.

Requested by Andreas on 2026-12-27: prepare the license, a check of the name, and the rules for contributions and security reports. Decided (Andreas, 2026-12-27): the license is the Apache License 2.0. Decided (Andreas, 2026-12-29): every commit is signed off. Decided (Andreas, 2026-12-30): reports about the code of conduct go to `conduct@gatewright.org`. Decided (Andreas, 2027-01-01): the project gets the name Symplegate before the release, the short name `spg` replaces `gwr`, and the repository moves to the GitHub organization `symplegate`. Decided (Andreas, 2027-01-01): the Git history stays, the images lie directly below `ghcr.io/symplegate/`, the site gets the address `https://symplegate.org/`, the SDK keeps an import path at GitHub, and the repository moves before the rename. Everything else here is a proposal until he decides it. Nothing is published by this spec; the repository stays private until he switches it.

Statements are marked. **Tested** means checked with the tool named, on 2026-12-27 unless another date stands there. **Documented** refers to the documentation, the license text or the source of a project. **Assessed** is neither. The assessments of trademark and copyright law are not legal advice.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| F-01 | One open-source license for the whole repository, with `LICENSE` and `NOTICE` in its root | License | MVP (license decided, Andreas, 2026-12-27) |
| F-02 | Every release artifact carries the licenses of the third-party code it contains | Third-party code | MVP |
| F-03 | CI fails if a dependency has a license that is not on the allowed list | Third-party code | MVP |
| F-04 | Rules for contributions in `CONTRIBUTING.md`; every commit is signed off | Contributions | MVP (sign-off decided, Andreas, 2026-12-29) |
| F-05 | Security reports through a private channel; `SECURITY.md` states the channel, the answer times and the supported versions | Security reports | MVP |
| F-06 | A code of conduct | Code of conduct | MVP (contact decided, Andreas, 2026-12-30) |
| F-07 | Forms for issues and a template for pull requests | Contributions | MVP |
| F-08 | The tree and the history hold no secret; CI scans every pull request | What becomes public | MVP |
| F-09 | Name, owner, module path, image names and site address are final before the first public release | Name, Home of the project | MVP (decided, Andreas, 2027-01-01) |
| F-10 | A statement of who decides and how someone becomes a maintainer | Contributions | Later |

## Scope

In scope:

- The license and what it needs in the repository.
- The check of the name and what a new name changes.
- Where the project lives: owner, module path, image names, domain.
- What becomes public with the repository, and what was found in it.
- The rules for contributions and for security reports. Their texts are in the root of the repository.
- The settings of the repository and the order of the steps.

Out of scope:

- When the release happens. Open decision 8 ties it to the first runnable version with policies.
- The release pipeline and its signatures ([spec 007](../007-artifact-signing/spec.md)).
- The documentation site ([spec 012](../012-documentation-site/spec.md)). It gets pages for contributors after the release.
- Announcements, a logo, funding and a foundation.

## State on 2026-12-27

Tested, with Git and the GitHub API:

- The repository `andreaseri/gatewright` is private and belongs to a user account. It has no `LICENSE`, `NOTICE`, `CONTRIBUTING.md`, `SECURITY.md` or code of conduct.
- `main` has 446 commits. The owner wrote 338 of them under a personal e-mail address, and 108 carry `Claude <noreply@anthropic.com>` as author.
- There are 65 pull requests, all opened by the owner, 64 of them merged. There are no issues and no comments. The pull request texts link to Claude sessions, which only the owner can open.
- CI runs five jobs with read-only permissions and without stored credentials.

## License

### Decided: Apache License 2.0

Decided (Andreas, 2026-12-27): Symplegate is published under the Apache License 2.0. Proposal: it covers the whole repository, that is code, schemas, catalog, documentation and specs.

- **It is the license of everything around Symplegate.** Envoy is under it (documented, its `LICENSE` and `NOTICE`). So are 9 of the 13 modules that `spg` links; the other 4 are under BSD licenses (tested, see Third-party code). A company that has approved Envoy's license has approved this one.
- **It grants patent rights.** Every contributor licenses the patents that the contribution needs, and loses that license by suing over the work (documented, section 3). A gateway runs inside companies, and their legal departments ask for this. The MIT license has no such clause.
- **It leaves own policies private.** Organizations write their own Wasm modules and `ext_proc` services against the custom policy contract and may keep them internal (concept, Repositories). A permissive license asks nothing of them.
- **It needs no contributor agreement.** A contribution is under the license of the project unless its author says otherwise (documented, section 5).
- **It keeps a foundation possible.** The CNCF wants all its projects under this license (documented, [CNCF](https://cncf.io/blog/2017/02/01/cncf-recommends-aslv2)).

Accepted drawback: anyone may build a closed product or a hosted service from Symplegate and give nothing back.

### Rejected

| License | What speaks for it | Why not |
| --- | --- | --- |
| MIT | the shortest text; no `NOTICE` | no patent grant; differs from Envoy without a gain |
| MPL 2.0 | changes to Symplegate's own files must be published; own policies stay private | less known in the Envoy ecosystem; the border between a changed file and an own file needs explaining for catalog files that `spg catalog import` copies |
| AGPL 3.0 | a changed Symplegate that serves users over a network must be published | many companies forbid AGPL software, and a gateway handles all their traffic; it raises the question whether own policies are covered (assessed) |
| Business Source License and similar | forbids competing services | not an open-source license, so it contradicts open decision 8 (assessed) |

All four are compatible with the dependencies (assessed).

### What the license needs in the repository

Proposal.

- `LICENSE`: the unchanged text of the Apache License 2.0.
- `NOTICE`: the name of the project and the line `Copyright 2026 The Symplegate Authors`. Git records who the authors are. Whoever redistributes Symplegate must pass the file on (documented, section 4).
- `sdk/NOTICE`: a copy of `NOTICE`. The SDK is a Go module in a subdirectory, and Go puts the `LICENSE` of the root into its archive, but not `NOTICE` (documented, [LICENSE files](https://go.dev/ref/mod#vcs-license); spec 019). `make licenses` fails when the two files differ.
- No header in each file. The license does not require one (assessed), and almost 12,000 test files would each need it. A release archive and every image contain `LICENSE` and `NOTICE`.
- `CODE_OF_CONDUCT.md` is not ours: its text is under CC BY-SA 4.0, as its last section says (see Code of conduct).
- `README.md` names the license and says that Envoy is a trademark of The Linux Foundation. Its guidelines ask third parties not to make a mark part of a product name, to prefer forms such as "for Envoy", and to acknowledge the owner (documented, [trademark usage](https://www.linuxfoundation.org/legal/trademark-usage)). "Built on Envoy" in running text describes a fact and stays (assessed). The Envoy logo is not used.
- The catalog files that `spg catalog import` copies into a configuration repository stay under the license. An organization may use and change them freely.

### Third-party code

Tested with `go list -deps` on commit `26112195`:

| Module | License | In |
| --- | --- | --- |
| `cel.dev/expr`, `github.com/cncf/xds/go`, `github.com/envoyproxy/go-control-plane/envoy`, `github.com/envoyproxy/protoc-gen-validate`, `github.com/santhosh-tekuri/jsonschema/v6`, `github.com/spf13/cobra`, `go.yaml.in/yaml/v4`, `google.golang.org/genproto/googleapis/api`, `google.golang.org/genproto/googleapis/rpc` | Apache 2.0 | `spg` |
| `github.com/spf13/pflag`, `golang.org/x/mod`, `golang.org/x/text`, `google.golang.org/protobuf` | BSD | `spg` |
| `google.golang.org/grpc` | Apache 2.0 | tests |
| `golang.org/x/net`, `golang.org/x/sys` | BSD | tests |
| `github.com/proxy-wasm/proxy-wasm-go-sdk` | Apache 2.0 | Wasm modules, the SDK |
| `github.com/tetratelabs/wazero` | Apache 2.0 | tests of the Wasm modules |

Planned by other specs, read from the latest release of each module:

| Module | License | Spec |
| --- | --- | --- |
| `github.com/sigstore/sigstore-go`, `github.com/google/go-containerregistry`, `github.com/google/cel-go`, `github.com/oasdiff/oasdiff`, `github.com/prometheus/client_golang` | Apache 2.0 | 004, 005, 007, 008, 009 |
| `github.com/jacoelho/xsd`, `github.com/pb33f/libopenapi`, `github.com/pb33f/libopenapi-validator`, `github.com/getkin/kin-openapi`, `github.com/daveshanley/vacuum`, `github.com/imfing/hextra` | MIT | 008, 010, 012 |
| `github.com/hashicorp/vault/api` | MPL 2.0 | 004 |

Copies in the tree:

- `third_party/jsonschema/`: Apache 2.0, with its `LICENSE`; `third_party/README.md` and a comment at each changed place state the change, as section 4 requires.
- `third_party/regexp/`: BSD 3-clause, the matching part of Go's `regexp`, with Go's `LICENSE`; `third_party/README.md` and a comment at each changed place state the changes.
- `third_party/kin-openapi/`: MIT, with its `LICENSE`; `third_party/README.md` and a comment at each changed place state the changes.
- `.claude/skills/`: MIT, with `LICENSE.mattpocock-skills`.
- FlexSearch and Mermaid come into `site/assets/js/vendor/` with spec 012. Each needs its license file next to it.

Rules:

- **Allowed licenses** for dependencies: Apache 2.0, BSD 2-clause and 3-clause, MIT, ISC and MPL 2.0. Anything else needs a decision. The Vault API module is under MPL 2.0, which permits linking unchanged files into a program under another license (assessed).
- **`make check` checks the list (F-03),** so CI needs no job of its own for it. It reads the license files of every module that a released binary or Wasm module links, for each system of a release. `third_party/licenses.txt` holds a hash for each license text that a person has read, with the name of the license. A text that is not in the file fails, and so does a name that is not on the list above. The hash leaves out the lines that name the owner of the copyright, so most new modules pass without a new line.
- **`LICENSE.docs`** covers the documents of a module, which no binary holds. The check skips it. One module has such a file, `github.com/opencontainers/go-digest`, under CC BY-SA 4.0.
- **Releases carry the notices (F-02).** Each binary archive and each image contains a file with the license texts of the linked modules. A Wasm module holds the same texts itself (spec 015, Wasm modules). The BSD and MIT licenses require their text to accompany a binary (documented, their texts).
- **Copied code** goes into `third_party/` with its license and a note of every change.
- **Test documents** need a license that permits redistribution. BiPRO documents have none and stay out of the repository (spec 010, plan). The W3C test suite for XSD needs the same check before it is stored.

### Rights to the code

- **No employer or client holds rights.** Andreas wrote Symplegate in his own time, not as part of a job and not for a client (Andreas, 2026-12-27). The question matters because an employer holds the economic rights to software an employee writes in the course of the job (assessed: in Germany, § 69b UrhG).
- **The examples are invented.** The tree names only invented hosts (`*.internal`, `example.com`) and addresses at `example.com` (tested with `git grep`). The description of BiPRO in spec 010 rests on an interface that an insurer published.
- **Code written with a language model.** Most of the code was written with Claude Code and reviewed by Andreas. Whether such text is protected by copyright is unsettled (assessed). The license grants whatever rights exist, so this does not block the release.

## Name

### What was checked

Tested on 2026-12-27. The sources are the registers and registries themselves.

| Where | Finding for "Gatewright" |
| --- | --- |
| Trade marks | [TMview](https://www.tmdn.org/tmview/), the search of the European trade mark offices, finds no mark whose name contains "gatewright". Searches of the same day returned marks of the EUIPO, the German DPMA, the French INPI and the USPTO. TMview is not an official register. |
| GitHub, repositories | 20 public repositories have the name in theirs, all created in 2026. |
| GitHub, [pgourlain/Gatewright](https://github.com/pgourlain/Gatewright) | "API Management and reverse proxy (YARP) for Kubernetes", MIT, C#. Created 2026-11-05. The NuGet package `Gatewright.Sdk` and the Helm chart `ghcr.io/pgourlain/charts/gatewright` reached 1.0.0 on 2026-11-26. |
| GitHub, `Ghostzy0/gatewright` | "go api gateway. reverse proxy, six rate-limiter strategies, jwt auth, circuit breaker, admin dashboard", MIT, Go. Created 2026-08-22. |
| GitHub, `gatewright-hq` | an organization with a gateway that turns OpenAPI documents into tools for language models; its repositories date from 2026-12-23 |
| GitHub, [rahilp/gatewright](https://github.com/rahilp/gatewright) | a task tracker for coding agents, MIT. It owns the npm package `gatewright` (0.14.0, about 300 downloads a month, since 2026-09-14). |
| GitHub, others | among them a control plane for AI agents (2026-05-09), [project controls for capital programmes](https://www.automatiqa.io/gatewright/) (2026-10-23), a DevSecOps pipeline and a tool that sets up monorepos |
| GitHub, organization `gatewright` | taken since 2026-06-29; no public repository, no public member |
| `gatewright.com` | an IT and R&D services firm in San Francisco: cloud and platform engineering, AI. Registered 2025-06-19. |
| `gatewright.app` | registered 2026-12-20 |
| `gatewright.org` | registered 2026-12-21 through united-domains. The API group of Gatewright and the namespace of its SOAP faults use it. It belongs to Andreas (confirmed 2026-12-27). |
| `gatewright.dev`, `.io`, `.net`, `.de` | not registered. The npm package names `gatewright.dev` as its site. |
| PyPI, crates.io, RubyGems, Hex, pub.dev | no package `gatewright` |

For the short name `gwr`: npm has a package `gwr` that installs a command of that name, a tool to open projects, last changed in 2022. PyPI has a library `gwr` for geographically weighted regression, crates.io a placeholder, Hex an experimental WebAssembly runtime. Homebrew's core tap has no formula `gwr`, and no package of Ubuntu 24.04 contains a file of that name.

### Assessment

No registered mark stands in the way. Three things speak against the name all the same.

- **Two other API gateways carry it.** One of them published version 1.0.0, with a package and a Helm chart, four weeks before the first commit of this repository. A user who searches for "Gatewright Helm chart" finds that one.
- **The names are gone.** The GitHub organization, the npm package, `.com` and `.app` belong to others.
- **Rights can exist without a register (assessed).** In Germany the title of a software product is protected from its first use (§ 5 (3) MarkenG). In the United States a mark is protected by use in commerce. Under both, the earlier user comes first. Whether any of the others would object is unknown; their projects are small. Any of them can also register the mark tomorrow.

The name was a common choice in 2026, and more projects may take it.

### Decided: Symplegate

Decided (Andreas, 2027-01-01): the project is renamed to Symplegate before the first public release, in this spelling.

Today a new name costs one pull request. After the release it costs every user a migration: the API group in every file, the module path, the image names and the identity that signs the releases.

The Symplegades are the Clashing Rocks of the Argonaut saga: two rocks that strike together when a ship tries to pass between them. Read aloud, Symplegate is "simple gate". Traefik spells "traffic" in the same way.

Tested on 2027-01-01. Each check is a search for the exact word.

| Where | Finding for "Symplegate" |
| --- | --- |
| Trade marks | TMview finds no mark whose name contains "symplegate" (2026-12-31). The [Global Brand Database](https://branddb.wipo.int/) of the WIPO has no entry of that name. |
| GitHub | no account and no repository of that name at the time of the check. Andreas created the organization `symplegate` the same night (tested with the search of the API, 2027-01-01). |
| Packages | none on npm, PyPI, crates.io, RubyGems and Hex; the Go proxy knows no module `github.com/symplegate/symplegate`, and Homebrew's core tap has no formula |
| `symplegate.org`, `symplegate.com` | not registered at the time of the check. Andreas registered both the same night (his word, 2027-01-01). |
| `symplegate.dev`, `.io`, `.net`, `.app` | not registered |
| The web | a search finds no use of the word |

Two things speak against the name. Both were in front of Andreas when he decided.

- **The spoken form.** Who only hears the name writes "simplegate". `simplegate.com` (registered 2004), `simplegate.io` (2019) and the GitHub account `Simplegate` belong to others, and 41 repositories have "simplegate" in their names, most of them for a "simple gateway". A mark SIMPLEGATE is registered in Japan in class 9 (Global Brand Database). A search of the web found no product of that name. `simplegate.org`, `.dev` and `.net` are not registered, so the project can register them and forward them.
- **"Symple" starts many marks.** The Global Brand Database lists 67 entries for the name "Symple", some of them in force for software. Whether one of them could object to "Symplegate" is a question for a trade mark attorney (assessed).

The check of a name is a search for the exact word. Before a mark is registered, or if the project grows, a search for similar marks by a trade mark attorney is worth its price.

### The short name

Decided (Andreas, 2027-01-01): the short name becomes `spg`. The command is `spg`, the shipped policies carry the prefix `spg-` (decision 29), and the variables begin with `SPG_`.

`spg` takes one letter from each syllable of Sym-ple-gate, as `gwr` took them from Gatewright. The rename replaces `gwr` wherever it stands, together with the long name. The binaries follow, such as `spg-agent`, and so do the names that Envoy and the metrics show, such as `spg.route` and `spg_agent_in_sync`.

Tested on 2027-01-01:

| Where | Result |
| --- | --- |
| Homebrew | no formula and no cask `spg` |
| Ubuntu 24.04 | no package contains a file named `spg` |
| npm | a package `spg`, a static page generator that installs a command of that name, last changed in 2022 |
| crates.io | a crate `spg`, a password generator that installs a command of that name, last changed in July 2026, 1,682 downloads |
| PyPI, RubyGems, Hex | a library `spg` each |
| This repository | no text file contains `spg` (`git grep -I -i` on `63eeeda2`) |

The two small commands are the kind of neighbor that `gwr` had (see the check of the old name). Andreas learned of the crate after his choice.

Rejected:

- `sym`, the first proposal. Andreas doubted it: the word sounds like one that a project should not occupy. Three packages install a command `sym`: one on npm that creates symbolic links, a crate that runs processes, and a gem for symmetric encryption with 720,000 downloads. Each reads the word differently, and a policy `sym-jwt` would sound like a symmetric JWT. In this repository 391 words in 71 files begin with "sym", most of them "symbol" and "symlink", and a search for the short name would find them all.
- `syg`. No package carries the name except a placeholder on npm. It is the Danish word for sick.
- `gwr`. It abbreviates a name that the project no longer has.
- "Symple" alone. npm and PyPI have packages of that name, and `symple.com` is registered since 1996.

### Other candidates

The first proposal, of 2026-12-27, kept the letters g, w and r in order, so that `gwr` would stay: Gatewrap, Gatewarrant and Gatewrit. Andreas then asked for names without that tie (2026-12-28): English, easy to say and to remember, with or without a link to the product, and later from myth.

These were free on GitHub, npm, PyPI and crates.io and as `.org`, `.dev`, `.io` and `.com`, with no mark in TMview, each on the day of its check: Gatewrap, Gatewarrant, Pikeward, Pikehawk, Tollboss, Switchpike, Gategander, Velociproxy, Quidproxy, Diplogate, Opscordon and Gatewyrm. Gatewyrm was the last proposal that kept `gwr`.

Palegate was his choice before Symplegate. Only `palegate.com` is taken, but PalGate, one letter shorter, is an app that opens gates and barriers by phone.

"Envoy" cannot be part of the name. It is a registered mark of The Linux Foundation, whose guidelines ask third parties not to make a mark part of a product name (documented, [trademark usage](https://www.linuxfoundation.org/legal/trademark-usage)).

Rejected after the check: Gatewrit (one syllable from the old name, `.com` taken), Zollwerk (German, and a German mark ZOLLWERK exists in classes 6, 12 and 35), Torwerk (a registered German mark in class 9, among others), Gateward and Gatewarden (30 repositories, among them a gateway for agents), Gatewerk (an organization with a product), Gateweaver, Gitwright, Sluicegate, Legation, Torwart. Real English words were nearly all taken, rare ones too: Tollbooth, Hallpass, Doorward and Stormdoor, the last two by other gateways.

### What the rename changes

- "gatewright" appears 51,761 times in 10,848 files, and `gwr` as a word or as the start of one 15,522 times in 2,977 files (tested on `63eeeda2` with `git grep -i -o`). Nearly half of the first are the API group `gatewright.org/v1alpha1` and the namespace of the SOAP faults, `https://gatewright.org/error`, most of them in test files. [A script](rename.sh) replaces them in one pull request, in the CLI, at a moment when no other branch is open. Two drafts stay open, the pull requests #129 and #132, whose features wait for V1. The same script converts their branches afterwards (plan, Renaming).
- The pull request has several commits. This spec first asked for one. The replacement is now a commit of its own that nobody edits, so a reviewer can repeat it, and an open branch can take it over without a conflict (tested with the branches of both drafts). What is built again and what a person changes follow in two more.
- The API group becomes `symplegate.org/v1alpha1`, and the namespace of the SOAP faults becomes `https://symplegate.org/error`. An API group should be a domain that the project controls (assessed, as for Kubernetes API groups).
- The owner changes in the same pull request: `andreaseri/gatewright` becomes `symplegate/symplegate` in the Go module path and in every link to the repository. The release prefix of the images becomes `ghcr.io/symplegate`, and the site moves to `https://symplegate.org/` (see Home of the project). The JSON Schema addresses, the project instructions and the project memory follow.
- The address for reports about the code of conduct becomes `conduct@symplegate.org`. The alias exists before the rename.
- The short name changes in the same pull request: `gwr` becomes `spg` in the command, in the prefix of the shipped policies, in the variables and in every other name built from it (see The short name).
- The candidates published before the rename do not work with the renamed `spg`: the chart refuses the new key in its values, and the validators read `x-gwr-config` (tested with the chart, read from the source of the validators, 2027-01-01). Every artifact gets a new candidate, and the old ones are deleted (Order of the steps).
- `gatewright.org` stays registered (proposal). The Git history names it in the API group and in the SOAP faults, and nobody else should answer there.

## Home of the project

A name that appears in what users configure must not change after the first release. Everything in this section is decided (Andreas, 2027-01-01).

- **Owner:** the GitHub organization `symplegate`. The repository moves there as `symplegate/symplegate`. A user account in the path would tie the project to one person in every address below. Andreas created the organization on 2027-01-01 and transfers the repository himself, before the pull request of the rename. Its run of CI then tests the billing and the rights of the organization. A workflow in the old repository could not publish below `ghcr.io/symplegate`, because its token holds for its own repository only (assessed).
- **Go module:** `github.com/symplegate/symplegate`. The path is written in `go.mod` and in every import, so it changes with the owner. The SDK is `github.com/symplegate/symplegate/sdk`. Rejected: an import path at `symplegate.org`. It would survive a change of the owner, but `go get` would then need the site of the project (assessed).
- **Images and charts:** `ghcr.io/symplegate/...`, the release prefix of the catalog (specs 014 and 015): `policies/<name>`, `validators/<name>`, `charts/symplegate` and `spg-agent`. Users type this address and write it into `allowedSources`, and the organization holds one project. Accepted drawback: a second project of the organization would share the prefix. Rejected: `ghcr.io/symplegate/symplegate/...`, which says the name twice. The definitions of the catalog name these images, and `spg catalog import` writes them into configuration repositories ([spec 014](../014-catalog-import/spec.md)).
- **Release identity:** the keyless identity that signs releases contains the path of the repository (spec 007, `subjectRegexp`). Platform teams copy it into `trust.signers`. A later move would break their verification.
- **Site and schemas:** `https://symplegate.org/`, served by GitHub Pages at the root of the domain. Andreas sets the domain in the settings of Pages; a workflow that deploys needs no `CNAME` file (documented, [GitHub Docs](https://docs.github.com/en/pages/configuring-a-custom-domain-for-your-github-pages-site/managing-a-custom-domain-for-your-github-pages-site)). The addresses of the JSON Schemas and the namespace of the SOAP faults must not change later. Both now lie on the host of the site, so `https://symplegate.org/error/` leads to its page about error responses.

The transfer keeps the issues, the pull requests, the releases and the settings. GitHub redirects links and Git operations from the old address until a repository of the old name exists there again. So nobody creates a repository `andreaseri/gatewright`. An owner of the target organization can give the repository its new name in the same step (documented, [GitHub Docs](https://docs.github.com/en/repositories/creating-and-managing-repositories/transferring-a-repository)). The page does not say that the installation of a GitHub App moves, so the Claude GitHub App is installed on the organization before the transfer (assessed). Packages may move or lose their link to the repository, depending on their registry (documented, same page). That does not matter here, because every artifact is built again under its new name.

## What becomes public

When a private repository becomes public, everyone sees the code, and the history and logs of GitHub Actions; anyone can fork it (documented, [GitHub Docs](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/managing-repository-settings/setting-repository-visibility)). The history and the pull requests are part of the repository and become public too (assessed).

Tested:

- **Secrets:** gitleaks 8.30.1 scanned all 380 commits that are not merges, the open pull request included. It reported 24 places, all of them test data: the key in `internal/render/test-key.pem` that exists only for `envoy --mode validate`, its copies in three golden files, a key in `internal/trust/certificates_test.go`, and the literal credentials of the test cases that check for literal credentials.
- **Pull requests:** their texts contain no e-mail address and no host other than `claude.ai`, `claude.com` and `github.com`.
- **Names:** the docs and specs name Andreas 657 times, as the person who decided.

Decided (Andreas, 2027-01-01): **the history stays.** It shows how each decision led to a spec and to code, and nothing in it is secret. Accepted drawback: the personal e-mail address in the commits and the old name become public. Rejected: a new repository with one first commit, which would have removed both.

Proposal:

- **Keep the name of the decider** in the docs. A public project may say who decided.
- **Scan in CI (F-08).** A step of the job `smoke` runs gitleaks on the commits of every pull request, merges included: a secret can come in while a person resolves a conflict. `.gitleaks.toml` allows the places in the test data, each by its rule and its path. The list also has the directory `testdata/bundles/`, whose keys are made for the tests: every release adds a bundle there (spec 004). A comment `gitleaks:allow` in a file does not count, and a file `.gitleaksignore` fails, so every exception stands in the list.
- **Scanned again on 2026-12-30** (tested, gitleaks 8.30.1): all 881 commits of all branches, merges included. It reported 28 places, and none of them is a secret. Besides the test data above they are the keys in the bundles of the tests, the key that signs the examples of the site, two example passwords in its pages, names in minified code, and paths in a test of the merge.

## Contributions

The text is [CONTRIBUTING.md](../../CONTRIBUTING.md). Its rules:

- **Issue first.** A change other than a small fix starts as an issue, so nobody builds what does not fit.
- **Spec before code.** A change in behaviour changes `spec.md` in the same pull request. This is the rule the project follows itself.
- **One topic per pull request,** with tests, and `make check` green. CI runs the Envoy checks.
- **Sign-off (F-04).** Decided (Andreas, 2026-12-29): every commit carries `Signed-off-by`, which certifies the [Developer Certificate of Origin 1.1](https://developercertificate.org/): the author has the right to submit the change under the license. Without the line the project has no statement of the author to point to in a dispute. Envoy does the same (documented, its `DCO` file). GitHub's own setting covers only commits made in the browser (documented, [GitHub Docs](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/managing-repository-settings/managing-the-commit-signoff-policy-for-your-repository)).
- **The check of the sign-off.** A step of the job `smoke` reads every commit of a pull request, also if only documents change. It wants a line with the address of the author or of the committer. The committer counts because a person may sign off what a program has written: commits from cloud sessions of Claude Code name Claude as author and committer, and a person who signs them off with `git rebase --signoff` becomes their committer. Merges need no line. Dependabot signs with another address than its commits carry, and the check knows both.
- **From when it holds.** The check came to `main` on 2026-12-30 (#118). It reads only the commits that a pull request adds, so the history stays as it is. At first it let through the pull requests and commits that were older than the check. Both exceptions went on 2026-12-31, when no such work was open any more.
- **Only a person signs off.** A tool leaves the line out unless the person it works for has told it to add it. The maintainer has told two kinds of sessions of Claude Code to add it to every commit (decided, Andreas, 2026-12-30): the sessions on their machine, and the cloud sessions of their own Claude project. A cloud session commits as Claude and signs every commit with a key of its own (tested in a session on 2026-12-30), so a sign-off of the maintainer would not count there. The sessions of that project therefore commit with the maintainer as author and committer, and without that signature. `CLAUDE.md` holds the order, and it covers nobody else.
- **No contributor license agreement.** It would only be needed to change the license later without asking every contributor. It keeps contributors away, and Apache 2.0 already permits commercial products. Andreas chose the sign-off over it (2026-12-29).
- **Language models are allowed.** The contributor has read and tested the change, signs it off and names the tool in the pull request.
- **Dependencies** need a reason and an allowed license.
- **Statements about Envoy** say whether they are documented, tested or assessed.
- **Own policies stay outside.** A policy for one organization belongs in its own repository; the catalog takes policies of general use.
- **Review:** Andreas reviews and merges. He answers within seven days. Decisions are recorded in `docs/concept.md`.
- **Questions** go to GitHub Discussions, bugs and agreed work to issues.

Forms (F-07), in `.github/`:

- Bug report: version of `spg`, of the agent and of Envoy; what was done, expected and seen; a small configuration.
- Feature request: the problem, who has it, a proposal.
- `config.yml` switches blank issues off and points to Discussions and to the security policy. Its links must be full addresses, so they name the owner and the repository and change with them.
- Pull request template: what changes and why, the spec that changed, how it was tested, a box for the sign-off.

Governance (F-10) follows when a second maintainer joins. Until then `CONTRIBUTING.md` says that one person decides.

## Security reports

The text is [SECURITY.md](../../SECURITY.md). Its rules:

- **Channel:** GitHub's private vulnerability reporting. The reporter clicks "Report a vulnerability" on the Security tab; only the maintainers see the report (documented, [GitHub Docs](https://docs.github.com/en/code-security/security-advisories/working-with-repository-security-advisories/configuring-private-vulnerability-reporting-for-a-repository)). It is available for public repositories and is switched on in the settings. Envoy names the same channel as its preferred one (documented, its `SECURITY.md`). No e-mail address is published at first.
- **Never in public:** no issue, discussion or pull request for a vulnerability.
- **Answer times:** a first answer within five working days, an assessment within fourteen days, a fix or a plan within ninety days. One maintainer cannot promise more.
- **Supported versions:** until the first release, the newest candidate only; from then on until 1.0, the latest release only.
- **In scope:** everything this repository releases, and the Envoy configuration that `spg` renders. Examples: a request that passes a policy it should not pass, a policy that fails open, a secret that reaches the bundle, a log or `config_dump`, an agent that applies a bundle against `enforce`, one group that reaches into another, one request that stops a validator.
- **Out of scope:** Envoy itself and other dependencies, which have their own channels; a configuration that ignores a documented warning; the limits the concept accepts, such as Envoy's rating of its Wasm extension.
- **Tests** only against the reporter's own installation. There is no hosted service.
- **Disclosure:** the fix is prepared in private, released, and then the advisory is published with credit to the reporter. No reward is paid.

Handling a report, for the maintainer:

1. Confirm receipt. Reproduce.
2. Rate the severity with CVSS.
3. Fix in the private fork that GitHub attaches to the advisory, with a test.
4. Release. Publish the advisory; request a CVE through it if users are affected (assessed: GitHub offers this in an advisory).
5. Add the case to the end-to-end tests.

## Code of conduct

Proposal (F-06): the [Contributor Covenant](https://www.contributor-covenant.org/) 3.0, the latest version (documented), as `CODE_OF_CONDUCT.md`. Two notes to the editor in its text are resolved, and nothing else changes: one asks for the way to report a breach, the other says that the steps against a breach are suggestions. They stay as suggested.

**The way to report.** Decided (Andreas, 2026-12-30): reports go to `conduct@` at the domain of the project, today `conduct@symplegate.org`, and the file prints the address. GitHub has no private messages (assessed), so a report needs mail. The address is an alias at the domain of the project, and the file names who reads its mail: today the maintainer. A second reader (open question 1) gets a forward, and the address stays. Rejected: a pointer to the address on the maintainer's GitHub profile. GitHub shows that address only to users who are logged in (documented, [GitHub Docs](https://docs.github.com/en/rest/users/users#get-a-user)), and it ties the reports to one person's mailbox.

## Repository settings

Set by the owner, or by a session that has the owner's yes; not code. Proposal, except where a decision is named:

- **Before the switch:** Dependabot alerts and Discussions on; the wiki off. A description and topics. The organization verifies the domain (spec 012) and allows public packages.
- **Right after the switch:** private vulnerability reporting, because `SECURITY.md` sends reporters there; secret scanning with push protection; the rulesets; the approval for workflows from forks. In the Free plan, GitHub has these only for a public repository (documented; its API refused the first and the rulesets, 2027-01-01). Dependabot security updates follow the same day, because strangers can read the code from then on. Their pull requests wait between the first final tag and `v0.1.0`, when only the pull request with the digests is merged (spec 015).
- **A ruleset for `main`:** changes only by pull request, no force push, no deletion. It requires no approval, because there is one maintainer, and nobody can approve their own pull request. It requires the jobs of `ci`: `smoke`, `check`, `e2e`, `pod` and `test-offline`. A job that `ci` skips counts as passed. `site` and `xsd-suite` are not required: they start only for some paths, and a required check that never starts blocks the merge (documented, [GitHub Docs](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)).
- **Two rulesets for the tags** of spec 015. The first has the rule "Restrict creations", and maintainers bypass it. The second has "Restrict updates", "Restrict deletions" and "Block force pushes", and nobody bypasses it. "Restrict updates" is not preselected, and without it a tag could move forward to a later commit (assessed). One ruleset cannot do both, because a bypass holds for all its rules (documented, [GitHub Docs](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository)).
- **Immutable releases** from the candidate `v0.1.0-rc.2` on, so that a candidate tries them before `v0.1.0` (decided, Andreas, 2027-01-01). The setting exists for a private repository too, and it holds only for later releases. GitHub then locks the tag and the files of a release once it is published, and the name of the tag cannot be used again, even after the release is deleted: a fault in `rc.2` leads to `rc.3` (documented, [GitHub Docs](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)). The workflow fits: it fills a draft and publishes it last (spec 015).
- **Workflows from forks** run only after a maintainer approves them; a setting of the repository says for whom (documented, [GitHub Docs](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/approve-runs-from-forks)). No workflow uses `pull_request_target`. Actions are pinned by commit, and Dependabot updates them.
- **Dependabot** proposes updates once a month, in one pull request for the actions and one for the Go modules in `/`, `/sdk` and `/wasm`, because each pull request costs a run of CI. It leaves out what a person updates: the types of Envoy, which go with the pinned Envoy; grpc, whose new versions can require newer types; the JSON Schema library and kin-openapi, of which `third_party/` holds changed copies; the XSD library, which must pass the W3C suite first (spec 010); the root certificates of the agent, which come with each release (spec 015); and the theme of the site, which goes with Hugo (spec 012).
- **GitHub Pages** as in spec 012. The address of the site goes into the settings of the repository once the site is online: until then the domain shows a page of the registrar.

## Order of the steps

1. Decide the license, the sign-off, the name, the short name, the owner and whether the history stays (done).
2. Confirm the rights to the code (done).
3. Register the domain (done), create the organization (done), transfer the repository to it, and rename in one pull request right after the transfer. Both follow spec 010 and the parts A and B of spec 019.
4. Add `LICENSE`, `NOTICE`, the three community files and the forms; add the checks for sign-off, licenses and secrets. Done, except for what waits for the public repository.
5. Reach the first runnable version with policies (open decision 8).
6. Switch immutable releases on before `v0.1.0-rc.2`. Once this candidate, the demo and the pages of spec 019 are done: set the settings that a private repository has. Delete what still has the old name: one release, five tags and five packages. Delete the merged branches. Done (2027-01-01). Still to check: whether the organization allows public packages.
7. Scan the commits and the logs of GitHub Actions for secrets: both become public. Then switch the repository to public, on a date that the owner chooses. On the same day, set the other settings, make the packages of spec 015 public and try an installation without a login.
8. Merge the pull request that takes the login out of the pages and of CI (tasks, To change at the switch). Then switch GitHub Pages on. The site shows the candidates and says on every page that Symplegate is in development (spec 012).
9. Tag the first release, `v0.1.0`, when the owner says so.

Decided (Andreas, 2027-01-01): the repository becomes public before the tags of the first release. So the rulesets protect these tags from the start, and everyone can try an installation without a login while the names can still change. The drawback: until `v0.1.0`, strangers see a project that has only candidates. Rejected: the switch after `v0.1.0`.

Decided (Andreas, 2027-01-01): the repository becomes public with `v0.1.0-rc.2`, and the site goes online with it. `v0.1.0` comes later, without a date. This replaces a decision of the same day, that the repository stays private for now. A candidate can still change, so the site and `README.md` say that Symplegate is in development.

Three things cannot be taken back. A fork stays public even if the repository becomes private again (documented, [GitHub Docs](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/managing-repository-settings/setting-repository-visibility)). A public package stays public (spec 015). Go's module mirror can keep every version it has served (spec 015). This is why the old candidates go before the switch (decided, Andreas, 2027-01-01): the old `v0.1.0-rc.1` names the old module path. `sdk/v0.1.0-rc.1` stays, because the examples require it. The branches hide nothing when they go: their commits stay in the pull requests.

Before step 9, `spg`, the Wasm modules, the validators, the Helm chart and the SDK get only candidates such as `v0.1.0-rc.1` ([spec 015](../015-release/spec.md)). A candidate does not fix the definitions of the catalog, so the names in them can still change with step 3. `v0.1.0` fixes them. After step 3 the definitions name images that do not exist yet, so new candidates follow the rename, in the order of spec 019 (plan, Release). Each tag needs the word of the owner.

## Changes to other specs

The rename makes them, but for two points of spec 012: the pages for contributors and the license in the footer.

- **Spec 007:** the release identity in the examples names the final owner and repository.
- **Spec 012:** the address of the site and of the schemas (done with this decision); pages for contributors; the license in the footer.
- **Spec 001 and all test data:** the API group and the module path, with the rename. The command, the prefix of the policies and the variables too: they become `spg`, `spg-` and `SPG_*`.
- **Concept:** open decisions 8 and 30, the layout of the tool repository, and decision 29, whose prefix becomes `spg-`.

## Acceptance criteria

1. `LICENSE` holds the unchanged license text, and `NOTICE` exists. Every release archive and image contains both.
2. CI fails on a pull request after which a released binary or Wasm module would link a module under a license that is not allowed. The review checks the license of a module that only tests use.
3. Every release archive and image contains the license texts of the modules its binary links.
4. CI fails on a pull request with a commit that lacks `Signed-off-by`.
5. CI fails on a pull request that adds a secret that gitleaks knows; the test data on the allow list passes.
6. `CONTRIBUTING.md`, `SECURITY.md` and `CODE_OF_CONDUCT.md` are in the root, and GitHub's community profile lists them.
7. The Security tab offers "Report a vulnerability".
8. A new issue offers the forms and no blank issue.
9. After the rename, no file and no path names the old name, short name, owner, module path or domain, except where a text tells their history (plan, Renaming). A test searches for them.
10. A direct push to `main` is refused, and so is a push that moves or deletes the tag of a release.

## Open questions

1. **A second person.** A report that reaches only one person can wait for weeks. Who else may read reports? The question also holds for the code of conduct, where a report can be about the maintainer.
