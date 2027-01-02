# 012 Documentation Site

Status: draft

A website with the documentation for the users of Symplegate: teams that provide or call APIs, platform teams, and developers of policies. Its pages are Markdown files in this repository, a static site generator builds them, and GitHub Pages publishes them. This spec defines the structure of the site, the form of its pages, what each page contains, how reference pages are generated from the sources, and how the site is built, checked and published.

Background: [docs/concept.md](../../docs/concept.md), section "Documentation" of the platform wishlist, and open decision 30. `docs/` and `specs/` keep their purpose: decisions, and what gets built. The site tells users what exists and how to use it.

Requested by Andreas on 2026-12-27: use GitHub Pages in this repository for user documentation and a website, and work out its layout and content. The content of this spec is a proposal until he decides it. What is decided is marked as such. Statements about GitHub Pages, Hugo and Hextra are marked: **tested** means tried on 2026-12-27 with a preview of the site (98 pages, Hugo 0.156.0 and 0.173.1, Hextra 0.13.0), **documented** refers to the documentation or source of the project, **assessed** is neither.

## Requirements covered

| ID | Requirement | Covered here | Phase |
| --- | --- | --- | --- |
| D-01 | Documentation website for users, written in the tool repository and published with GitHub Pages | structure, build, publishing | MVP |
| D-02 | One fixed form per type of page | Page types | MVP |
| D-03 | Reference pages generated from the sources | Generated pages | MVP for commands, kinds and findings; with E-03 for policies |
| D-04 | The site describes what exists; planned pages are not published | What is published | MVP |
| D-05 | Checks in CI: build, links, examples, generated data | Checks | MVP |
| D-06 | Search without an external service, and a text index for language models | Generator | MVP |
| D-07 | Documentation per release | Versions | V1 |
| D-08 | Prose follows the principles of *On Writing Well* | Writing rules | MVP (decided, Andreas, 2026-12-27) |
| G-02 | JSON Schemas for editor autocompletion | the site serves the schemas at fixed addresses | MVP |
| E-03 | Policy catalog with version, schema, description and examples | one page per policy | V1 in the concept; the pages of the MVP policies with the MVP (decided, Andreas, 2026-12-31) |

## Scope

In scope:

- The structure of the site and the list of its pages, each with its content and its sources.
- The form of each type of page.
- Rules for writing and for examples.
- What is published and when.
- Reference pages generated from commands, schemas, finding codes and policy definitions.
- Build, checks and publishing with GitHub Pages.

Out of scope:

- The texts themselves. They are written with the features (see What is published).
- A portal for the APIs behind a gateway. The site documents Symplegate, not the APIs of an organization.
- Documentation of each Go function. The only public Go API is the SDK of spec 019, and the page SDK lists its packages and what each covers.
- `docs/concept.md`, `docs/runtime/` and the specs. They stay in the repository and are not part of the site.
- A blog and translations (see Open questions).

## Readers

| Reader | Wants to | Enters at |
| --- | --- | --- |
| API team | publish an API, protect it, offer plans, approve access | Guides, For API teams |
| Client team | register a client, get access, understand the answers of the gateway | Guides, For client teams |
| Platform team | set up repository and pipeline, set rules, deploy and operate gateways | Guides, For platform teams and Operate a gateway |
| Policy developer | build a policy that Envoy does not offer | Guides, Write your own policies |
| Someone who evaluates Symplegate | see what it is and whether it fits | Home, Overview |

Contributors are not readers of this site yet. The README and the specs serve them. Pages for them come later (spec 013, Changes to other specs).

## Structure

The top bar names three areas. Each has a sidebar of its own. An area without a published page is left out of the top bar.

```text
Home
Docs
├── Overview                  what it is, how it works, terms, project status
├── Get started               install, then three tutorials that build on each other
├── Concepts                  the model, one topic per page
└── Guides                    one task per page, grouped by reader
    ├── For API teams
    ├── For client teams
    ├── For platform teams
    ├── Operate a gateway
    └── Write your own policies
Policies                      one page per policy that Symplegate ships
Reference                     commands, resources, findings, formats
Impressum, Privacy            linked at the foot of every page
```

- **Four types of pages,** after [Diátaxis](https://diataxis.fr/): a tutorial teaches by doing, a guide solves one task, a concept explains, a reference is looked up. A page has exactly one type. Impressum and Privacy have none.
- **Guides are grouped by reader.** Readers know who they are before they know the terms.
- **Policies are an area of their own,** not a part of Reference. Teams look them up most, and the catalog grows.
- **The sidebar has at most three levels.**
- **An address is the path of the page,** in lower case with hyphens, e.g. `/docs/concepts/policies/`. A page keeps its address. A page that moves leaves a redirect.
- **Later:** an area "Project" with releases, roadmap, contributing and security.

## Layout

**Home page,** from top to bottom:

1. A badge that links to the project status.
2. A headline, one sentence, and two buttons: "Get started" and "How it works".
3. Six cards with the ground rules of the concept's vision.
4. One API as YAML next to three sentences.
5. Three steps: describe, check, deliver.
6. Three entries by reader: "I provide an API", "I call an API", "I run the platform".

The home page claims nothing that is not released. What is still being built stands on the page Project status.

**Every other page:**

| Place | Content |
| --- | --- |
| Top bar | the logo with the name, Docs, Policies, Reference, search, link to the repository; from V1 the version |
| Left | the sidebar of the area, with the current page marked |
| Middle | breadcrumb, title, text, links to the previous and the next page |
| Right | "On this page" with the headings, and "Edit this page" |
| Foot | links to Impressum and Privacy, on the home page too |

On a small screen the sidebar becomes a menu and the right column disappears. The site has a light and a dark form and follows the setting of the reader's system. The logo is black in the light form and white in the dark one. Headings are set in Comum Sans, the typeface of the logo. The text keeps the font of the reader's system.

**Elements of a page:**

| Element | Used for |
| --- | --- |
| Code block with a file name and a copy button | every example |
| Tabs | alternatives side by side, e.g. the output formats or Helm and Kustomize |
| Numbered steps | tutorials and guides |
| Callout | a warning or one fact the reader must not miss; two per page at most |
| Cards | the next steps at the end of a page |
| Diagram (Mermaid) | relations and flows in concepts |
| Badges | category, direction and "can reject" on a policy page |

## Page types

Every type has fixed parts in a fixed order, so readers find the same thing in the same place.

| Type | Parts |
| --- | --- |
| Tutorial | what you build and what you need, in two or three sentences; numbered steps, each with its command and the output to expect; next steps |
| Guide | the task as the title ("Publish an API"); the result in one sentence; what you need; steps; how to see that it worked; related pages |
| Concept | what the thing is and why it is so; a diagram where relations matter; related guides and reference pages. No steps. |
| Policy page | badges; what the policy does in one paragraph; summary (category, where it runs, what carries it out, latest version); example; settings; behaviour; answers a caller can get; how settings of several levels merge; versions |
| Command page | synopsis; examples; inputs; options; output; exit codes; see also |
| Resource page | summary (`apiVersion`, `kind`, identity, input, schema); example; fields, level by level; findings; related kinds |

A guide does not explain a concept, and a concept gives no steps. Each links to the other.

## Pages

The site has 109 pages. 38 were written first, because specs 001 and 002 are implemented and `spg gateway list` and `spg schema export` exist (decided, Andreas, 2026-12-27). Findings followed once the registry held the severity and meaning of every code (spec 001, Validation rules), and the policy pages once `make site-data` wrote their tables from `catalog/`. The others wait for their feature. "Written" says when: `now`, `with its source`, or `with the feature`, and the phase if it is not the MVP. Types are those above; `generated` is a reference page built from the sources.

**Documentation / Overview**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| What is Symplegate | `docs/overview/what-is-symplegate` | concept | now | What Symplegate is, who it is for and what it leaves to other tools. | concept: Vision; README |
| How it works | `docs/overview/how-it-works` | concept | now | The way of a change from a pull request to a running gateway. | concept: Delivery |
| Terms | `docs/overview/terms` | reference | now | Every term of Symplegate on one page. | concept: Resource Model; spec 001 |
| Project status | `docs/overview/status` | concept | now | What works today, what is being built and what is planned. | concept: feature tables with phases; status line of every spec |

**Documentation / Get started**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Install spg | `docs/get-started/install` | guide | now | Get the spg binary for your machine or your pipeline. | README; concept: Versions and Releases; spec 007 |
| Validate your first configuration | `docs/get-started/first-configuration` | tutorial | now | Write one environment and one API, check them with spg validate and read the result of spg explain. | spec 001; spec 002 |
| Run a gateway locally | `docs/get-started/local-gateway` | tutorial | with the feature | Start Envoy and the agent on your machine and send a first request. | concept: R-03; specs 003, 004, 005, 016 |
| Deploy a first gateway to Kubernetes | `docs/get-started/kubernetes` | tutorial | with the feature | Bring the gateway of the tutorial into a cluster. | specs 004, 011, 016 |

**Documentation / Concepts**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Configuration and inputs | `docs/concepts/configuration` | concept | now | What a configuration consists of and how spg finds it. | spec 001: Inputs, Files; concept: Explicit Inputs Instead of a Fixed Layout |
| Groups, APIs and clients | `docs/concepts/groups-apis-clients` | concept | now | How a configuration is divided among teams and how its parts refer to each other. | spec 001: Group, Groups and references |
| Contracts and plans | `docs/concepts/contracts-and-plans` | concept | now | How a client gets access to an API and at which service level. | spec 001: Contract, Plans and contracts; spec 002: time slices; concept: Relationships |
| Policies | `docs/concepts/policies` | concept | now | What a policy is, how an API uses one and in which order policies run. | concept: Draft: Standard Policy Format, Names of Policies; specs 001, 002 |
| How policies are enforced | `docs/concepts/policy-enforcement` | concept | now | How the platform and groups require, forbid and place policies for many APIs. | concept: Enforcing Policies; spec 002 |
| Environments and overrides | `docs/concepts/environments` | concept | now | How one configuration serves test and production. | spec 001: Environment, GroupOverride, Overrides |
| Secrets and credentials | `docs/concepts/credentials` | concept | with the feature | Why no secret stands in a file and how the gateway gets them. | concept: Credentials; spec 001: Messages and secrets; spec 004 |
| From Git to the gateway | `docs/concepts/delivery` | concept | with the feature | Render, bundle, push and the agent in detail. | concept: Delivery; specs 003, 004, 005 |
| Gateways and workloads | `docs/concepts/gateways` | concept | with the feature | Which APIs a gateway serves and what runs in its pod. | spec 011; concept: Agent as Sidecar, Local ext_proc Services |
| How a request passes the gateway | `docs/concepts/request-flow` | concept | with the feature | What happens between the load balancer and your backend. | spec 003; docs/runtime |
| Signatures and trust | `docs/concepts/signing` | concept | with the feature | What can be signed, who signs and who verifies. | spec 007 |
| API governance | `docs/concepts/governance` | concept | with the feature (V1) | Rules for how APIs are defined, documented, changed and retired. | specs 008, 009 |

**Documentation / Guides / For API teams**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Publish an API | `docs/guides/api-teams/publish-an-api` | guide | with the feature | Add an API to your group and bring it to the gateway. | spec 001; spec 003 |
| Define routes | `docs/guides/api-teams/routes` | guide | with the feature | Give paths and methods settings of their own. | spec 001: Group; spec 003: Routes |
| Protect an API | `docs/guides/api-teams/protect-an-api` | guide | with the feature | Let only known callers in. | spec 003; A-01, A-02, A-03, A-05 |
| Validate requests against OpenAPI or WSDL | `docs/guides/api-teams/validate-requests` | guide | with the feature | Reject requests that do not match your API document. | spec 010; specs 008, 009 |
| Offer plans and limit traffic | `docs/guides/api-teams/plans-and-rate-limits` | guide | with the feature | Define service levels for clients and limits for the API. | spec 001: Plans and contracts; spec 003; T-01 |
| Set CORS and headers | `docs/guides/api-teams/cors-and-headers` | guide | with the feature | Allow browsers to call the API and control which headers pass. | spec 003; V-07, V-08, X-01 |
| Set values per environment | `docs/guides/api-teams/environment-values` | guide | now | Use another backend or limit in production. | spec 001: GroupOverride |
| Approve and manage access | `docs/guides/api-teams/approve-access` | guide | now | Decide which clients may call your API. | spec 001: Contract; concept: Suspending, Revoking and Expiring Contracts |
| See which policies apply to an API | `docs/guides/api-teams/explain-policies` | guide | now | Use spg explain to see the policies of an API or route, where each one comes from and what changes over time. | spec 002: explain |
| Fix validation findings | `docs/guides/api-teams/fix-findings` | guide | now | Read what spg validate reports and correct it. | spec 001: Validation rules, Output |
| Deprecate and retire an API | `docs/guides/api-teams/retire-an-api` | guide | with the feature (V1) | Announce the end of an API and name its successor. | spec 008: lifecycle |

**Documentation / Guides / For client teams**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Register a client | `docs/guides/consumers/register-a-client` | guide | now | Make your application known to the gateway. | spec 001: Group, clients |
| Request access to an API | `docs/guides/consumers/request-access` | guide | now | Ask the team of an API for a contract. | spec 001: Contract; spec 006 (open) |
| Call an API through the gateway | `docs/guides/consumers/call-an-api` | guide | with the feature | Send credentials and understand the answers of the gateway. | spec 003: Error format, client-contract |
| Rotate a client secret | `docs/guides/consumers/rotate-credentials` | guide | with the feature | Replace a secret without an outage. | spec 004; spec 001: credential.version |

**Documentation / Guides / For platform teams**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Set up a configuration repository | `docs/guides/platform/configuration-repository` | guide | now | Choose an arrangement and give every team its place. | spec 001: Inputs; concept: Explicit Inputs |
| Set up the pipeline | `docs/guides/platform/pipeline` | guide | with the feature | Check every pull request and deliver after the merge. | concept: Delivery, CLI for Pipelines; G-11 |
| Define environments and the secret store | `docs/guides/platform/environments-and-secrets` | guide | with the feature | Describe test and production and connect Vault. | spec 001: Environment; spec 004 |
| Import and adapt the policy catalog | `docs/guides/platform/policy-catalog` | guide | with the feature | Bring the policies of a release into your repository. | concept: Names of Policies; spec 014 |
| Adopt a policy from another repository | `docs/guides/platform/adopt-a-policy` | guide | with the feature | Review a policy that someone else publishes, and copy its definition into your platform inputs. | spec 019: Adopting a policy |
| Require and forbid policies | `docs/guides/platform/require-and-forbid` | guide | now | Set rules for many APIs at once. | spec 002: Bindings |
| Restrict labels | `docs/guides/platform/labels` | guide | now | Say which labels exist and which every API must set. | spec 002: LabelDefinition |
| Grant exemptions | `docs/guides/platform/exemptions` | guide | now | Allow one API to deviate from a rule for a limited time. | spec 002: Exemptions |
| Define gateways | `docs/guides/platform/gateways` | guide | with the feature | Decide which gateway serves which APIs. | spec 011; C-18 |
| Deploy to Kubernetes | `docs/guides/platform/deploy-kubernetes` | guide | with the feature | Produce the workload of a gateway and install it. | specs 004, 011, 016 |
| Run Wasm policies | `docs/guides/platform/run-wasm-policies` | guide | with the feature | Let the agent pull and check modules, from their registry or from a mirror. | spec 019; specs 004, 007 |
| Add a service to the pod of the gateway | `docs/guides/platform/services-in-the-pod` | guide | with the feature | Run a policy service next to Envoy, on Kubernetes or with Compose. | spec 019; specs 011, 016 |
| Run a policy service of its own | `docs/guides/platform/services-of-their-own` | guide | with the feature | Reach a policy service outside the pod, with or without TLS. | spec 019: A service of its own, A service of its own on the library; spec 001: Environment |
| Sign and verify bundles | `docs/guides/platform/sign-and-verify` | guide | with the feature | Let the gateway accept only what your pipeline signed. | spec 007 |
| Roll back a change | `docs/guides/platform/rollback` | guide | with the feature | Return to the previous version in a minute. | concept: Delivery; spec 005 |
| Upgrade Symplegate and Envoy | `docs/guides/platform/upgrade` | guide | with the feature | Bring a new release into operation in the right order. | concept: Versions and Releases; spec 004: Upgrades and versions |
| Set rules for API definitions | `docs/guides/platform/governance-rules` | guide | with the feature (V1) | Check APIs and their documents against your guidelines. | spec 008 |

**Documentation / Guides / Operate a gateway**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Check status and health | `docs/guides/operations/status-and-health` | guide | with the feature | See which version a gateway runs and whether it is healthy. | spec 004 |
| Read the logs | `docs/guides/operations/logs` | guide | with the feature | Find a request in the logs of Envoy, the policies and the agent. | spec 003: Logging of custom policies; O-01, O-04, E-14 |
| Collect metrics | `docs/guides/operations/metrics` | guide | with the feature | Scrape the metrics of Envoy and the agent. | spec 004; O-05 |
| Troubleshooting | `docs/guides/operations/troubleshooting` | guide | with the feature | From a symptom to its cause. | specs 003, 004 |

**Documentation / Guides / Write your own policies**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Choose how to build a policy | `docs/guides/custom-policies/choose` | concept | now | Built-in filter, Wasm module or service, and where a service runs: what fits when, and who chooses. | concept: Choosing an Implementation Type; spec 019: Three ways to run a policy |
| Write a policy definition | `docs/guides/custom-policies/policy-definition` | guide | now | Describe what your policy offers to teams. | spec 001: PolicyDefinition; spec 002 |
| Build a Wasm policy | `docs/guides/custom-policies/wasm` | guide | with the feature | Small, fast logic on headers, inside Envoy, in a repository of your own. | spec 019: The SDK; spec 003: custom policies; concept: Custom Policy Contract |
| Publish a Wasm module | `docs/guides/custom-policies/publish-wasm` | guide | with the feature | Push the module, pin it by its digest, sign it and write its definition. | spec 019: Packing a module, What an external policy consists of |
| Build a policy as a service | `docs/guides/custom-policies/local-service` | guide | with the feature | Read bodies or use large libraries, in a process of its own. | spec 019: The SDK; specs 010, 011; concept: Local ext_proc Services |
| Publish a service image | `docs/guides/custom-policies/publish-service` | guide | with the feature | Publish the image with its health check and signature, and write its definition. | spec 019: What an external policy consists of, Three ways to run a policy, A service of its own on the library |
| Build a policy without the SDK | `docs/guides/custom-policies/without-sdk` | guide | with the feature | Keep the contract in any language, without the helpers. | spec 019: The contract is the only requirement, A service of its own, A service of its own on the library |
| Log from a policy | `docs/guides/custom-policies/logging` | guide | with the feature | The lines every policy must write, and the test that checks them. | spec 003: Logging of custom policies; spec 019 |

**Policies**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| spg-client-contract | `policies/spg-client-contract` | generated | with the feature | Identifies the calling client by ID and secret and checks its contract. | spec 003; A-02, A-03 |
| spg-jwt | `policies/spg-jwt` | generated | with its source | Checks a JSON Web Token: signature, issuer, audience and expiry. | spec 003: jwt_authn; A-01 |
| spg-ip-allow-list | `policies/spg-ip-allow-list` | generated | with the feature | Lets only callers from the listed networks in. | spec 003; A-05 |
| spg-rate-limit | `policies/spg-rate-limit` | generated | with the feature | Limits the requests per time for an API or a route. | spec 003; T-01 |
| spg-contract-rate-limit | `policies/spg-contract-rate-limit` | generated | with the feature | Applies the limit of the plan that the client's contract names. | spec 003; T-01 |
| spg-size-limit | `policies/spg-size-limit` | generated | with the feature | Rejects requests whose body is too large. | spec 003; V-05 |
| spg-oas-validation | `policies/spg-oas-validation` | generated | with the feature | Checks requests against the OpenAPI document of the API. | spec 010; V-01 |
| spg-wsdl-validation | `policies/spg-wsdl-validation` | generated | with the feature | Checks SOAP messages against the WSDL of the API, including MTOM. | spec 010; V-02 |
| spg-cors | `policies/spg-cors` | generated | with the feature | Answers the cross-origin requests of browsers. | spec 003; V-08 |
| spg-header-mutation | `policies/spg-header-mutation` | generated | with the feature | Sets, changes and removes headers. | spec 003; X-01, V-07 |
| spg-access-log | `policies/spg-access-log` | generated | with the feature | Writes one log line per request, with selected headers. | spec 003; O-01 |
| spg-soap-fault | `policies/spg-soap-fault` | generated | with the feature | Turns every error response into a valid SOAP fault. | spec 003; O-09 |

**Reference / CLI**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| spg validate | `reference/cli/spg-validate` | generated | now | Check a configuration against the resource model and the platform's rules. | spec 001: Command |
| spg explain | `reference/cli/spg-explain` | generated | now | Show the policies of an API and where they come from. | spec 002: explain |
| spg gateway list | `reference/cli/spg-gateway-list` | generated | now | List the bundles of every gateway per environment. | spec 011 |
| spg schema export | `reference/cli/spg-schema-export` | generated | now | Write the JSON Schemas into a directory. | spec 001 |
| spg render | `reference/cli/spg-render` | generated | with the feature | Produce the Envoy configuration as files. | spec 003 |
| spg bundle | `reference/cli/spg-bundle` | generated | with the feature | Pack rendered files into a bundle. | spec 005 |
| spg push | `reference/cli/spg-push` | generated | with the feature | Upload a bundle and move the tag of the environment. | specs 005, 007 |
| spg workload render | `reference/cli/spg-workload-render` | generated | with the feature | Produce the workload of a gateway. | spec 011 |
| spg catalog import | `reference/cli/spg-catalog-import` | generated | with the feature | Copy the standard definitions of a release into a configuration. | spec 014 |

**Reference / Resources**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Group | `reference/resources/group` | generated | now | Everything a group owns - its clients, its APIs with plans, policies and routes. | spec 001; schemas/v1alpha1/group.json |
| GroupOverride | `reference/resources/group-override` | generated | now | The values of a group for one environment. | spec 001; groupoverride.json |
| Contract | `reference/resources/contract` | generated | now | Grants a client one API with one plan. | spec 001; contract.json |
| Environment | `reference/resources/environment` | generated | now | An environment with its secret store, its trust and its services. | specs 001, 007, 019; environment.json |
| PolicyDefinition | `reference/resources/policy-definition` | generated | now | The template of a policy: interface and implementation. | specs 001, 002; policydefinition.json |
| Policy | `reference/resources/policy` | generated | now | A configured use of a definition that several APIs share. | specs 001, 002; policy.json |
| PolicyBinding | `reference/resources/policy-binding` | generated | now | Requires, forbids or places policies for many APIs. | spec 002; policybinding.json |
| Exemption | `reference/resources/exemption` | generated | now | A time-limited exemption from a rule. | spec 002; exemption.json |
| LabelDefinition | `reference/resources/label-definition` | generated | now | The allowed values of a label. | spec 002; labeldefinition.json |
| Ruleset | `reference/resources/ruleset` | generated | with the feature (V1) | Rules for the definition of APIs. | spec 008; ruleset.json |
| Gateway | `reference/resources/gateway` | generated | with the feature | A gateway: its APIs, images, bundles and resources. | spec 011; gateway.json |
| GatewayOverride | `reference/resources/gateway-override` | generated | with the feature | The values of a gateway for one environment or bundle. | spec 011; gatewayoverride.json |

**Reference**

| Page | Path | Type | Written | Content | Sources |
| --- | --- | --- | --- | --- | --- |
| Findings | `reference/findings` | generated | with its source | Every code that spg reports, with its severity and meaning. | specs 001, 002, 003, 011: rule tables; internal/finding |
| Gateway error responses | `reference/error-responses` | reference | with the feature | The answers that the gateway creates itself. | spec 003: Error format |
| Log formats | `reference/log-formats` | reference | with the feature | The fields of every log line. | spec 003: Logging of custom policies; spec 004 |
| Custom policy contract | `reference/custom-policy-contract` | reference | with the feature | What every Wasm module and service receives and returns. | concept: Custom Policy Contract; specs 003, 019 |
| SDK | `reference/sdk` | reference | with the feature | The packages that help a policy keep the contract, and their versions. | spec 019: The SDK |
| Agent | `reference/agent` | reference | with the feature | Settings, endpoints and metrics of the agent. | spec 004 |
| Bundle format | `reference/bundle` | reference | with the feature | What a bundle contains. | spec 005 |
| Helm chart | `reference/helm-chart` | reference | with the feature | The options of the chart that runs a gateway in Kubernetes. | spec 016 |
| JSON Schemas | `reference/schemas` | reference | now | The schemas of all kinds, for editors and other tools. | spec 001: schema export; G-02 |
| Compatibility | `reference/compatibility` | reference | with the feature | The versions that work together. | concept: Versions and Releases; specs 004, 011 |

**Legal pages**

Decided (Andreas, 2027-01-01): the site has both pages, with as little data about the provider as the law allows.

| Page | Path | Content |
| --- | --- | --- |
| Impressum | `impressum` | Name, address, country and email address of the provider. |
| Privacy | `privacy` | Who is responsible, what GitHub Pages processes, what the browser stores, what happens to an email, and the rights of a reader. |

- **Impressum is partly in German.** German law requires the page, and its readers look for these words: the title, "Angaben gemäß § 5 DDG", "Kontakt" and the country. Everything else in this repository is in English.
- **The email address is `info@symplegate.org`** (decided, Andreas, 2027-01-01).
- **Name and address are not in this repository** (proposal). Git would keep them for good, in every clone and every fork. They are the secret `SITE_PROVIDER` of the repository, one line each, and the build reads them from the environment as `params.provider`. A secret, because the log of a job shows a variable and hides a secret. Only a build that goes online gets it, because anyone can download what another build leaves behind. Every other build says that the published site shows them, and so does a copy on your machine.
- **The site does not go online without them.** With `PAGES_DEPLOY` set, the build of `main` fails if the secret is missing.
- **No search finds the two pages:** not that of the site, and not a search engine that heeds `noindex`. `llms.txt` and `sitemap.xml` leave them out. The links at the foot lead to them.
- **Privacy claims only what was checked:** in a browser, on the built site, and in the documentation of GitHub. Who adds something that stores or sends data changes this page too.

## Writing rules

Decided (Andreas, 2026-12-27): the texts follow the principles of William Zinsser's *On Writing Well*. Applied to this site:

- **Simple.** One thought per sentence. The plainest word that fits.
- **No clutter.** Every word does work. No fillers ("in order to", "note that"), no hedges ("quite", "basically"), no inflated words ("utilize", "leverage").
- **Active verbs and concrete nouns.** Few adjectives and adverbs.
- **Unity.** The reader is "you". The tense is the present. A page makes one point, and its first sentence says which.
- **No summary at the end.** A page ends when everything is said. Links to the next steps are no summary.
- **For a reader without knowledge of Symplegate.** One step after the other, in the order in which the reader does them.
- **Rewritten.** Every text is cut after it is written.

Rules for this site beyond the book:

- **English,** like everything in this repository.
- **One term per thing,** used as the page Terms defines it.
- **What the reader sees and does, not how it is built.** Envoy's configuration appears on no page. The names of Envoy's filters appear on policy pages ("carried out by") and in the concept "How a request passes the gateway", nowhere else.
- **One sample organization on all pages:** the groups `billing` and `sales/orders`, the API `invoices`, the client `orders-app`, hosts below `example.com`, in the example arrangement of spec 001. No name, host or data of a real organization (open decision 8).
- **Examples are real.** Every command, every output and every file that a command writes comes from a run (see Checks). A YAML example passes `spg validate`, or the page calls it an excerpt.
- **No secrets,** also none that only look real.
- **No announcements.** Only the page Project status says what is planned.
- **Statements about Envoy's behaviour** come from the specs and only if they are tested or documented there.
- **Feature IDs, spec numbers and decisions** do not appear on the site.

## What is published

- **A page is published when its feature exists:** in a release, and before the first release on `main` with the tasks of its spec ticked.
- **A planned page is an outline** with `draft: true`: its title, its description and the points of the table above. Hugo leaves drafts out of a build unless `--buildDrafts` is given (tested). The preview shows them, the published site does not.
- **A section page lists its published pages** with a shortcode, not by hand, so it never links to a draft.
- **Documentation is part of done.** A pull request that changes what a user sees changes the page in the same pull request. From the day the site exists, the task list of every spec ends with a task for its pages.
- **The page Project status** lists what works, per command and per policy.

## Generated pages

A reference page consists of text written by hand and of tables generated from the sources. A tool writes the data into `site/data/`, and the page places it with a shortcode. The data is committed. `make site-data` writes it again, and CI fails if that changes a file, as with golden files. A reviewer therefore sees in the pull request what changes for users.

| Pages | Source | Generated |
| --- | --- | --- |
| Commands | the commands of `spg` (cobra) | synopsis, options with defaults |
| Resources | `schemas/v1alpha1/<kind>.json` | fields with type, required, default and description |
| Findings | the registry of codes in `internal/finding` | code, severity, meaning |
| Policies | `catalog/policy-definitions/<name>/<version>.yaml` | badges and summary from `interface` and `implementation`, settings from `configSchema` with what a lower level may do, versions |

**A policy page names what carries the policy out:** the filter of Envoy, the image of a Wasm module, or a service by its name and, if it runs in the pod of the gateway, its image. A filter whose name starts with `spg.` is no filter of Envoy, so the page names the part of Envoy that spg renders for it: `envoy.filters.http.local_ratelimit` for `spg.contract_rate_limit`, `envoy.filters.http.custom_response` and the local replies of Envoy for `spg.soap_fault`, and the access log `envoy.access_loggers.stdout` for `spg.access_log`. The summary and the settings come from the highest version.

**The site serves the JSON Schemas** (G-02). The build serves the files of `schemas/` at `/schemas/v1alpha1/`, the kinds and below them `adapters/`, so an editor can load `<site>/schemas/v1alpha1/group.json`. These are the files that `spg schema export` writes, byte for byte, and a check compares them with its output. The schemas refer to each other with relative `$ref`, so they work from that address as they are.

## Changes needed in other specs

- **Spec 001:** every field of the schemas of the kinds has a `description` for users, and notes for developers stand in `$comment`. Editors show the text on hover, and the resource pages are built from it. Before the site, 16 of 328 fields had one (counted on 2026-12-27).
- **Spec 001:** the registry of finding codes in `internal/finding` gets, per code, its severity and one sentence of meaning. Before, a finding got its severity where it was reported, not from its code (found on 2026-12-27). Spec 001 now states the registry (Validation rules).
- **Concept, catalog (E-03):** the text of a policy page lives in `site/content/policies/`, the definition in `catalog/` (see Open questions).
- **All specs:** a task for the pages of the spec at the end of `tasks.md`, added with the site.

## Sources in the repository

```text
site/
├── hugo.yaml                  # configuration
├── go.mod, go.sum             # pin the theme as a Hugo module
├── content/
│   ├── _index.md              # home page
│   ├── docs/                  # overview, get-started, concepts, guides
│   ├── policies/
│   └── reference/
├── examples/                  # the sample configurations that pages show, and the outputs of their commands
├── data/                      # generated: commands, kinds, findings, policies
├── layouts/_shortcodes/       # tables from data, files from examples
├── assets/                    # custom.css, js/vendor/ with FlexSearch and Mermaid, fonts/ with Comum Sans
└── static/                    # logo; schemas/ is copied in at build time
```

- **`site/`, not `docs/`.** `docs/` holds the concept and the runtime notes for developers. In one directory they would be published too, or need exceptions.
- **A module of its own.** `site/go.mod` holds no Go code. `go test ./...` in the root does not enter it, because a directory with its own `go.mod` is another module (documented, Go modules reference).
- **Pages also show `examples/policies/`** in the root, the example policies of spec 019. The site keeps no copy of them.

## Generator

Decided (Andreas, 2026-12-27): [Hugo](https://gohugo.io/) with the theme [Hextra](https://imfing.github.io/hextra/). The candidates were:

| Candidate | For | Against |
| --- | --- | --- |
| Hugo with Hextra | one binary, no Node or Python tool chain; the theme is pinned like a Go dependency, with a checksum; sidebar, search in the browser, dark mode, tabs, steps, diagrams, a text index for language models and the parts of a home page come with the theme (tested) | templates in Go's template language; Hextra is at 0.13 and maintained mostly by one person (assessed) |
| Astro Starlight | built for documentation, good defaults, search, translations | a Node tool chain and its lockfile to keep current; versions only through a community plugin (assessed) |
| Docusaurus | versions and translations built in, large community | the heaviest tool chain (React) and more than this site needs (assessed) |
| Material for MkDocs | long the usual choice | in maintenance mode since November 2025 (documented, its blog); its successor Zensical is at 0.1.8 and classified as beta (documented, PyPI, 2026-12-24) |
| Jekyll, built into GitHub Pages | needs no workflow | Ruby; no search and no versions without extra work (assessed) |

What the preview showed:

- **Pin Hugo and Hextra together.** Hextra 0.13.0 requires Hugo 0.146.0 or newer (documented, `theme.toml`) and builds with Hugo 0.156.0, the version its own build uses (tested). With Hugo 0.173.1, the newest, the build fails as long as "Edit this page" is on: the theme reads an internal field that this Hugo no longer gives to templates. Without the link it builds (tested). An update therefore moves both versions in one pull request.
- **No network at build time.** By default the theme fetches FlexSearch and Mermaid from a CDN during the build. With `params.search.flexsearch.js` and `params.mermaid.js` set to files in `assets/js/vendor/`, the build fetches nothing but the theme module. After `hugo mod vendor` it builds with no network and an empty cache (tested).
- **No other host at run time.** The built site loads scripts, styles and the search index from itself only (tested: a browser that opened a page and searched requested no other host).
- **Search** finds text inside pages and shows the heading it stands under (tested).
- **`llms.txt`** lists every page with its first sentence (tested).
- **Areas outside `docs/`** get the sidebar only with `cascade: { type: docs }` in their `_index.md` (tested).
- **The home page** needs about ten lines of own CSS for the parts below the cards (tested).
- **Size.** 98 pages build in one second. Every HTML file has about 200 KB, because it carries the whole navigation (tested).
- **Diagrams** render from Mermaid text in the page (tested).

## Checks

`make site` builds the site, `make site-serve` shows it locally with drafts. The Hugo version stands in `.tool-versions`. CI runs on every pull request that touches `site/`, `schemas/`, `catalog/`, `examples/` or `cmd/spg/`:

1. **Build.** Without network access and without warnings.
2. **Links.** Every internal link of the built site leads to a file of the site. In the preview all 21,297 did (tested with a script).
3. **Generated data.** `make site-data` changes no file.
4. **Examples.** The sample configurations lie as files under `site/examples/`, and pages show them with a shortcode, not as copied text. A Go test runs the commands of every tutorial and guide against them and compares the output with the files that the pages show. A page can therefore not differ from what `spg` does. A command can run in the files that an earlier command of its example left, so that a page shows `spg render`, `spg bundle` and `spg push` one after another. `spg push` reaches a registry at `registry.example.com` in the process of the test, which each example starts empty. A command can name the files that it writes, such as the receipt of `spg push`. The test compares them too, and a page shows them with a shortcode. In such a file, the test replaces a time of the run with a fixed one. A command can also put a file of its example into its directory before it runs, new or in place of one, so that a page shows a change without a second copy of the configuration (decided, Andreas, 2026-12-29). Before a command, the test can sign a bundle in that registry as `cosign sign` does, with a key that only the tests hold, so that a page shows `spg push --existing` with a valid signature (decided, Andreas, 2026-12-29). What a running gateway writes, such as `/status`, log lines and metrics, comes from a run with the agent and Envoy, and no test compares it, except the answers and lines of the trial that the pages of spec 019 show (decided, Andreas, 2026-12-28; spec 019). The fourteen pages that spec 019 lists under Documentation go further (spec 019, The documentation tests itself). They type no command, file or output. A test of the site fails for a fenced block on them that is no diagram. The shortcode `example` also shows the files of `examples/policies/` in the root of the repository. So a page shows the scripts that the trial of spec 019 runs, not a copy. The trial records its answers and the lines of the policies below `site/examples/external-policies/trial/`. It fails if one differs from the committed file, and `SPG_UPDATE_GOLDEN=1 make e2e-validators` rewrites them. A test of `spg` records the document of each policy below `documents/` in the same way, and `make golden-update` rewrites it. The commands of `spg` against `examples/policies/configuration/` stand in `site/examples/external-policies/commands.yaml` and run with the others. They run in a copy of `examples/policies/`, and the files that these tests record count as read. A test of the site also fails for an example policy that no published page shows, and for one of these pages that names an example policy but shows none of its files. The two tutorials with a gateway run the released images. So tests also check that their examples hold the definitions that `spg catalog import` writes, and that the page copies the Wasm module with the digest that the definition of the reader names. With a digest written on the page, a reader whose `spg` carries another definition would copy the wrong module, and the gateway would not become ready.
5. **Completeness.** Every kind has a resource page, every command a command page, every finding code an entry, and every policy of the catalog a policy page. A published policy page shows the badges, the summary, the settings and the versions of its own policy. The outline of a policy page may come before its definition, the published page may not.
6. **No other host.** No script, style, font or image of the built site comes from another host.

## Publishing

- **A workflow deploys.** `.github/workflows/site.yml` builds the site, uploads it with `actions/upload-pages-artifact` and publishes it with `actions/deploy-pages`. The source of the Pages site is "GitHub Actions" (documented, [GitHub Docs](https://docs.github.com/en/pages/getting-started-with-github-pages/creating-a-github-pages-site)). A push to `main` deploys. A pull request only builds and checks.
- **Address.** Decided (Andreas, 2027-01-01): `https://symplegate.org/`, the root of the project's domain (spec 013, Home of the project). `baseURL` in `hugo.yaml` names it. Rejected: the address of a project site below `github.io`, which names the owner of the repository. The namespace of the SOAP faults is `https://symplegate.org/error` (spec 003), so `/error/` leads to the page Error responses.
- **A private repository needs a paid plan.** GitHub Pages is available for public repositories with GitHub Free, and for private ones with GitHub Pro, Team or Enterprise (documented, [GitHub Docs](https://docs.github.com/en/pages/getting-started-with-github-pages/what-is-github-pages)).
- **The site is public either way.** A Pages site is reachable from the internet also if its repository is private (documented, [GitHub Docs](https://docs.github.com/en/pages/getting-started-with-github-pages/creating-a-github-pages-site)). Only an organization with GitHub Enterprise Cloud can restrict who reads a site (documented, [GitHub Docs](https://docs.github.com/en/enterprise-cloud@latest/pages/getting-started-with-github-pages/changing-the-visibility-of-your-github-pages-site)).
- **The site goes online when the repository becomes public,** before the first release (decided, Andreas, 2027-01-01; spec 013, Order of the steps). Until then the workflow builds and checks the site in every pull request and keeps the result as a build artifact; nothing is deployed.
- **Until the first release, a banner says so.** On top of every page it reads "Symplegate is in development. Everything may still change." and links to Project status. It is the banner of Hextra, which a reader can close. The browser remembers that in its local storage. The pull request with the versions of the first release removes the banner, and the page Privacy no longer names it.

## Versions

V1. Until the first release the site has one version, built from `main`.

From the first release on, the root of the site shows the latest release, `/v<major>.<minor>/` an older one and `/next/` the state of `main`. The top bar offers the choice. Hextra's own site has such a menu (documented); its guide does not describe how to set it up, so this must be tried before V1 (assessed). The JSON Schemas get the same addresses per version.

## Acceptance criteria

1. `make site` builds the site without network access and without a warning.
2. The default build contains no page with `draft: true`; a build with `--buildDrafts` contains all 109 pages.
3. Every internal link of the built site leads to a file of the site.
4. No script, style, font or image of the built site comes from another host.
5. After `make site-data` the working tree has no changes.
6. The commands of every tutorial, run against its files under `site/examples/`, give exactly the output that the page shows.
7. Every sample configuration passes `spg validate` with exit code 0. One that shows a mistake gives exactly the findings that its page shows.
8. A test fails if a kind, a command, a finding code or a policy of the catalog has no page.
9. The files below `/schemas/v1alpha1/` equal the output of `spg schema export`.
10. Every page links to Impressum and Privacy. Both show name and address on the published site only.
11. A pull request builds the site and deploys nothing. A push to `main` deploys, once publishing is switched on.
12. The home page, a tutorial, a policy page and a resource page are readable in the light and the dark form and at a width of 390 px, without scrolling sideways. Checked by eye before the first publication.

## Open questions

1. **When to publish.** Decided: when the repository becomes public (Publishing).
2. **Policy texts.** Does the text of a policy page live in `site/`, as proposed, or next to its definition in `catalog/`?
3. **Policy pages in the MVP.** E-03 is V1 in the concept. The pages of the MVP policies belong to the MVP, because a policy without a page cannot be used, and a feature is done when its pages are complete (decided, Andreas, 2026-12-31).
4. **Language.** English only, as proposed? A German version doubles the writing. Hextra can hold several languages (documented).
5. **Logo.** Decided: the logo that Andreas supplied on 2027-01-02, a mark of two panels with the name beside it. The icon in the browser tab shows the mark alone, white on a black tile, so that it reads on a light and on a dark tab bar. Its typeface, Comum Sans, sets the headings. Whether it sets the text too is open.
