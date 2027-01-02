# 012 Tasks

Work through in order. Tick off each task when its check passes. The groups Scaffold to Workflow can be done now; Pages follows the features.

## Scaffold

- [x] `site/` with `hugo.yaml`, the theme as a vendored Hugo module, logo, `custom.css`; Hugo in `.tool-versions`; `make site`, `make site-serve`
- [x] FlexSearch and Mermaid as files in `assets/js/vendor/`, with their versions
- [x] Home page
- [x] The areas Docs, Policies and Reference with their sidebars
- [x] Outlines with `draft: true` for every page of the spec
- [x] Shortcode that lists the published pages of a section
- [x] The logo of 2027-01-02 in the top bar, black and white, without the title beside it; its mark as the icon
- [x] Headings in Comum Sans from `assets/fonts/`, with its license in `site/licenses/`

## Checks

- [x] Build without network access and without warnings
- [x] Internal links
- [x] No other host
- [x] No draft in the default build

## Generated data

- [x] `internal/sitedata` and `make site-data` for commands; shortcode for options
- [x] The same for kinds; shortcode for fields
- [x] `description` for every property of the JSON Schemas (spec 001)
- [x] The same for findings, with severity and meaning in the registry (spec 001): `site/data/findings/codes.yaml`, the shortcode `findings` (`TestSiteDataFindings`, `TestFindings`)
- [x] The same for policies: `site/data/policies/<name>.yaml` from `catalog/`, with what a lower level may do per setting; the shortcodes `policy-badges`, `policy-summary`, `settings` and `versions` (`TestSiteDataPolicies`)
- [x] Completeness test for kinds and commands
- [x] The same for codes and policies, with their data
- [x] The JSON Schemas below `/schemas/v1alpha1/`

## Examples

- [x] `site/examples/` with the sample organization
- [x] Shortcodes `example` and `output`
- [x] Test that runs the commands and compares the outputs
- [x] Commands in the files of an earlier one, and a registry for `spg push`
- [x] Files that a command writes, and changes before a command; shortcodes `written` and `change`
- [x] Signing a bundle before a command, with a key for the examples only

## Workflow

- [x] `site.yml`: build and checks on pull requests and on `main`
- [x] Deploy job behind `PAGES_DEPLOY`

## Pages that can be written now

- [x] Overview: What is Symplegate, How it works, Terms, Project status
- [x] Get started: Install spg, Validate your first configuration
- [x] Concepts: Configuration and inputs; Groups, APIs and clients; Contracts and plans; Policies; How policies are enforced; Environments and overrides
- [x] Guides for API teams: Set values per environment, Approve and manage access, See which policies apply to an API, Fix validation findings
- [x] Guides for client teams: Register a client, Request access to an API
- [x] Guides for platform teams: Set up a configuration repository, Require and forbid policies, Restrict labels, Grant exemptions
- [x] Write your own policies: Choose how to build a policy, Write a policy definition
- [x] Reference: `spg validate`, `spg explain`, `spg gateway list`, `spg schema export`; the kinds of specs 001 and 002; JSON Schemas
- [x] Reference: Findings, once the registry holds the meaning of every code

## Pages with their features

- [x] Spec 003: Gateway error responses, Log formats, Call an API through the gateway, Offer plans and limit traffic
- [x] Spec 003: the policy pages, each with an example; Policies in the main menu; the policies on Project status link to their pages
- [x] Spec 003: Custom policy contract, `spg render`, How a request passes the gateway, the other guides that use policies
- [x] Spec 004: Agent, Secrets and credentials, Operate a gateway, Rotate a client secret
- [x] Specs 001 and 004: Define environments and the secret store
- [x] Spec 005: Bundle format, `spg bundle`, `spg push`, From Git to the gateway, Roll back a change
- [x] Spec 007: Signatures and trust, Sign and verify bundles
- [x] Spec 010: `spg-oas-validation`, `spg-wsdl-validation`, Validate requests against OpenAPI or WSDL
- [x] Spec 019, for authors: Build a Wasm policy, Publish a Wasm module, Build a policy as a service, Publish a service image, Build a policy without the SDK, Log from a policy. For platform teams: Adopt a policy from another repository, Run Wasm policies, Add a service to the pod of the gateway, Run a policy service of its own. Reference: SDK. Choose how to build a policy, Custom policy contract and Environment change, and Deploy to Kubernetes and Import and adapt the policy catalog link the new pages. Choose how to build a policy and Environment change as soon as part B is on `main`, because it makes a sentence of each false. How a request passes the gateway, Log formats, Project status, Terms, `PolicyDefinition`, Write a policy definition, Bundle format and Secrets and credentials get what a service of its own, a policy from another repository and a policy without the SDK add. Build a Wasm policy and Log from a policy start from the drafts on the local branch `feature/wasm-guides-draft` of the documentation session. The shortcode and the checks follow part D of the tasks of spec 019
- [x] Spec 011: `Gateway`, `GatewayOverride`, `spg workload render`, Gateways and workloads, Define gateways, Deploy to Kubernetes
- [x] Spec 016: the two tutorials with a gateway. The first runs one on your machine with the format `compose`, so it does not wait for `spg run` (C-05). The second brings that gateway into a cluster with the chart
- [ ] V1, specs 008 and 009: API governance, `Ruleset`, Set rules for API definitions, Deprecate and retire an API

## Publishing

- [x] The banner that says that Symplegate is in development, until the first release
- [x] Impressum and Privacy, linked at the foot of every page
- [x] (owner) Before the site goes online: the secret `SITE_PROVIDER`, and `info@symplegate.org` receives mail (2027-01-02)
- [x] Pages site with the source "GitHub Actions", `PAGES_DEPLOY` set, when the repository is public (2027-01-02)
- [ ] The pages for contributors, and the license in the footer (spec 013, Changes to other specs)
- [ ] V1: versions per release
