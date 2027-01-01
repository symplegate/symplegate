# Rule languages compared

As of 2026-12-21. Basis for open decision 21: in which language does the platform team write governance rules? Compared are CEL, the Spectral ruleset format and Rego (OPA).

## Result

Decided (Andreas, 2026-12-21; recorded in [docs/concept.md](../../docs/concept.md)): CEL for rules about API definitions, the Spectral format for OpenAPI documents.

Symplegate is a new development without an existing OPA installation or Rego rules (Andreas, 2026-12-21). The main reason to choose Rego does not apply.

- **CEL** has the shortest rules for our case, is embedded in Kubernetes and Envoy, and is actively developed. Platform teams that write Kubernetes admission policies know it already.
- **Rego** is the most mature choice with the largest community and the most regular releases. It pays off when an organization already uses OPA or needs rules across many resources. For conditions on single fields it is longer.
- **The Spectral format** is what existing OpenAPI style guides are written in, and several API tools read it. The risk lies in the engines, not in the format: the original tool has a large backlog and mostly receives updates, and `vacuum` depends on one person. The engine is therefore an internal detail of `spg` and can be replaced without changing a rule.

If the Spectral format loses support, OpenAPI rules can move to CEL with a further `target: operation`. Rulesets would then need only one language.

## Same rules, three languages

Rule 1: hosts end with `.example.com`. Rule 2: contracts expire within one year. Rule 3: every operation has an `operationId`.

### CEL (rules 1 and 2)

```yaml
rules:
  host-domain:
    check: api.host.endsWith(".example.com")
    message: Hosts of external APIs end with .example.com
  contract-duration:
    target: contract
    check: contract.expires != null && contract.expires <= today + days(366)
    message: Contracts must expire within one year
```

### Spectral format (rule 3)

```yaml
extends: [[spectral:oas, recommended]]
rules:
  operation-operationId: error        # built-in rule, only the severity is set
```

It sees one document at a time. Rules 1 and 2 need values of the environment, inherited fields and contract files and are out of its reach.

### Rego (rules 1 to 3)

```rego
package symplegate.external_apis

violations contains {"rule": "host-domain", "api": api.name, "msg": "Hosts of external APIs end with .example.com"} if {
	some api in input.apis
	not endswith(api.host, ".example.com")
}

violations contains {"rule": "contract-duration", "api": api.name, "msg": "Contracts must expire within one year"} if {
	some api in input.apis
	some contract in api.contracts
	not expires_within_a_year(contract)
}

expires_within_a_year(contract) if {
	expires := time.parse_rfc3339_ns(contract.expires)
	today := time.parse_rfc3339_ns(input.today)
	expires <= time.add_date(today, 0, 0, 366)
}

violations contains {"rule": "openapi-operation-id", "api": api.name, "msg": sprintf("%s %s has no operationId", [method, path])} if {
	some api in input.apis
	some path, item in api.document.paths
	some method, operation in item
	method in {"get", "put", "post", "delete", "patch"}
	not operation.operationId
}
```

All examples were run once in throwaway scripts: CEL with `cel-go` v0.30.0, the Spectral rule with `vacuum` v0.43.2, Rego with OPA v1.12.0.

A CEL rule states what must be true. A Rego rule describes the violation, i.e. the opposite, and builds the finding itself. Rego can define helper functions and combine any data; CEL deliberately cannot.

## Rego for OpenAPI documents?

Rego can check OpenAPI documents, too. The security scanner KICS ships 194 OpenAPI checks in Rego (counted in v2.2.3). The question is what the platform team has to write itself. The same three rules in both forms:

```yaml
# Spectral format
rules:
  operation-operationId:
    description: Every operation has an operationId
    severity: error
    given: $.paths[*][get,put,post,delete,patch]
    then: { field: operationId, function: truthy }
  paths-kebab-case:
    description: Paths use lower case and hyphens
    severity: error
    given: $.paths[*]~
    then:
      function: pattern
      functionOptions: { match: "^(/|[a-z0-9-.]+|{[a-zA-Z0-9_]+})+$" }
  response-properties-camel-case:
    description: Properties in responses use camelCase
    severity: error
    given: $.paths[*][*].responses[*].content[*].schema.properties[*]~
    then: { function: casing, functionOptions: { type: camel } }
```

```rego
# Rego
package openapi

methods := {"get", "put", "post", "delete", "patch"}

deny contains sprintf("%s %s: every operation needs an operationId", [method, path]) if {
	some path, item in input.paths
	some method, operation in item
	method in methods
	not operation.operationId
}

deny contains sprintf("%s: paths use lower case and hyphens", [path]) if {
	some path, _ in input.paths
	not regex.match(`^(/|[a-z0-9-.]+|\{[a-zA-Z0-9_]+\})+$`, path)
}

deny contains sprintf("%s %s: property %s is not camelCase", [method, path, name]) if {
	some path, item in input.paths
	some method in methods
	some response in item[method].responses
	some media in response.content
	some name, _ in resolve(media.schema).properties
	not regex.match(`^[a-z][a-zA-Z0-9]*$`, name)
}

# local references only, one level
resolve(schema) := object.get(input, split(trim_prefix(schema["$ref"], "#/"), "/"), {})

resolve(schema) := schema if not schema["$ref"]
```

Both were run on a document with the path `/invoiceItems` without `operationId` and a property `invoice_id` in a shared schema, used by two operations (`vacuum` v0.43.2, OPA v1.12.0):

| | Spectral format | Rego |
| --- | --- | --- |
| Findings | 3, each with line and column | 4, without a line; the property is reported once per operation |
| References (`$ref`) | resolved by the engine | resolved by a function of our own, here only one level and only within the file |
| Standard rules | `spectral:oas` and rulesets for the OWASP API Security Top 10 built in | none in OPA; KICS checks are written for KICS |
| Existing style guides | can be used directly | have to be rewritten |
| Comparison with the gateway | not possible, sees only the document | possible |

That OPA reports no line numbers and does not resolve references is also what the author of an OPA bundle for OpenAPI describes ([Nordic APIs, 2022](https://nordicapis.com/how-to-validate-openapi-definitions-with-open-policy-agent-and-rego/)). `spg` could resolve references and look up lines itself, but would then build what Spectral engines already do.

**Where a general language is better:** comparing the document with the gateway. Example: the document promises a bearer token, but no `spg-jwt` policy runs. This works in Rego and in CEL alike, not in the Spectral format:

```yaml
# CEL
check: >-
  api.document.securitySchemes.all(n, api.document.securitySchemes[n].scheme != "bearer")
  || api.routes.exists(r, r.policies.exists(p, p.name == "spg-jwt"))
```

```rego
# Rego
package cross

deny contains sprintf("%s: the document promises %s, but no spg-jwt policy runs on the gateway", [api.name, name]) if {
	some api in input.apis
	some name, scheme in api.document.components.securitySchemes
	scheme.scheme == "bearer"
	not has_policy(api, "spg-jwt")
}

has_policy(api, definition) if {
	some route in api.routes
	some policy in route.policies
	policy.name == definition
}
```

The Spectral format therefore stays useful with either choice, also without an existing style guide: for the content of the document, with ready-made rules, references and line numbers. If Rego is chosen, it replaces CEL, not the Spectral format.

## Adoption

| | CEL | Rego (OPA) | Spectral format |
| --- | --- | --- | --- |
| Used in | Kubernetes API ([documented](https://kubernetes.io/docs/reference/using-api/cel/)), Google Cloud IAM ([Google](https://opensource.googleblog.com/2024/06/common-expressions-for-portable-policy.html)), Envoy RBAC and access log filters ([rbac.proto](https://github.com/envoyproxy/envoy/blob/v1.36.2/api/envoy/config/rbac/v3/rbac.proto)) | OPA, Gatekeeper, Conftest | Postman ([documented](https://learning.postman.com/docs/api-governance/configurable-rules/spectral/)), Azure API Center and IBM OpenAPI Validator ([API Evangelist](https://apievangelist.com/2026/08/05/the-tool-is-one-implementation-among-many/)) |
| Named users | – | 53 entries in [ADOPTERS.md](https://github.com/open-policy-agent/opa/blob/main/ADOPTERS.md), e.g. Netflix, Goldman Sachs, Atlassian, Cloudflare | Dutch government API design rules ([API Evangelist](https://apievangelist.com/2026/07/29/i-am-forking-spectral/)) |
| Trend | growing: Kyverno made its CEL policies stable in 1.17 and deprecated the old JMESPath-based ones ([CNCF](https://www.cncf.io/blog/2026/02/18/announcing-kyverno-1-17/)); Azure Policy added CEL next to Rego ([Microsoft](https://techcommunity.microsoft.com/t5/azure-governance-and-management/introducing-kubernetes-native-policy-validation-with-cel-and-vap/ba-p/4534585)) | established; in Kubernetes, CEL now covers part of its field | the format is getting its own specification, independent of the tool ([Spotlight](http://spotlight-rules.com/)) |
| Governance | specification and implementations in the GitHub organization `cel-expr`, started by Google | CNCF project, graduated in 2021 | SmartBear (Stoplight); Spotlight fork at API Commons |

There is no comparable count of users for the three: CEL is embedded in other products and leaves no files of its own.

## Releases, community and activity

GitHub and Go module proxy, 2025-12-21 to 2026-12-21. "People" are commit authors without bots.

| | `cel-go` | OPA | Spectral (tool) | `vacuum` (Go engine) |
| --- | --- | --- | --- | --- |
| Current version | v0.33.5, 2026-12-16 | v1.23.3, 2026-12-16 | 6.17.1, 2026-11-06 | v0.43.2, 2026-12-15 |
| Releases in 12 months | 15, irregular | 37, a minor version every month | 7 | 98, several per week at times |
| Stable major version | no (0.x) | yes, since December 2024 | yes | no (0.x) |
| Stars | 3,186 (specification: 4,092) | 12,610 | 3,272 | 1,167 |
| Commits | 390 | 1,319 | 213, of which 91 by bots | 662 |
| People | 42 | at least 114 | 38 | 28 |
| Share of the most active person | 55 % | about 31 % | 23 % | 90 % |
| Issues closed / open | 98 / 56 | 426 / 238 | 65 / 198 | 131 / 14 |
| License | Apache-2.0 | Apache-2.0 | Apache-2.0 | MIT |

For OPA, the search returned only part of the commits, so its number of people is a lower bound.

## Risks

- **CEL:** `cel-go` is still 0.x and changed its module path in 2026 from `github.com/google/cel-go` to `cel.dev/cel-go`. The language itself is specified separately. Most commits come from two people.
- **Rego:** the founders and several developers of OPA moved from Styra to Apple in August 2025; the project stays with the CNCF ([OPA blog](https://blog.openpolicyagent.org/note-from-teemu-tim-and-torin-to-the-open-policy-agent-community-2dbbfe494371)). The monthly releases have continued since.
- **Spectral (tool):** in July 2026, the API Evangelist started a fork because of little maintenance, telemetry and a security report without an answer ([post](https://apievangelist.com/2026/07/29/i-am-forking-spectral/)). The author runs the fork, so this is not a neutral source; the report was closed two days later. The project still publishes releases, but 43 % of its commits are automatic updates. `spg` would not use this tool.
- **`vacuum`:** 90 % of the commits come from one person. If it is abandoned, `spg` needs another engine for the same format. The Spectral files of the platform stay valid.
