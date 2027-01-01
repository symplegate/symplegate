---
title: "PolicyDefinition"
description: "One version of a policy: what it offers to teams and how the gateway carries it out."
weight: 5
---

A `PolicyDefinition` describes one version of a policy. Its `interface` tells teams what the policy does and which settings it takes. Its `implementation` tells the gateway how to carry it out. A policy entry names a definition with `ref`, such as [`spg-client-contract@1`](/policies/spg-client-contract/). [Policies](/docs/concepts/policies/) explains how APIs use policies. [Write a policy definition](/docs/guides/custom-policies/policy-definition/) shows how to describe your own. A policy from another repository comes with its definition. [Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) shows how to copy it into your platform inputs. [Custom policy contract](/reference/custom-policy-contract/) says what a Wasm module or a service receives.

| Property | Value |
| --- | --- |
| `apiVersion` | `symplegate.org/v1alpha1` |
| `kind` | `PolicyDefinition` |
| Identity | `metadata.name` and `metadata.version`, such as `spg-client-contract` and `1.3.0` |
| Input | `--platform`; in the arrangement of these pages `platform/policy-definitions/<name>/<version>.yaml` |
| Schema | [policydefinition.json](/schemas/v1alpha1/policydefinition.json) |

## Example

This example is a shorter form of `spg-client-contract`. It runs on the request in the phase `auth`, can reject a request, provides the fact `client-identity` and takes no settings. The definition that spg carries has the setting `idHeader`.

{{< example "resource-policy-definition/platform/policy-definitions/spg-client-contract/1.3.0.yaml" >}}

## Fields

`metadata.version` has the form `MAJOR.MINOR.PATCH`, digits only. An entry names a definition as `<name>@<major>` or as `<name>@<major>.<minor>.<patch>`. The first form takes the highest version with that major. The second takes exactly that version. The prefix `spg-` belongs to the standard policies.

`configSchema` is a JSON Schema of draft 2020-12. These extensions say how spg treats a setting:

| Keyword | Values | Meaning |
| --- | --- | --- |
| `x-merge` | `min`, `max`, `intersect`, `override` | How a lower level may change the setting: `min` to a value no higher, `max` to one no lower, `intersect` to a subset, `override` to any value. Without it, the setting is locked. |
| `x-type` | `credential`, `file`, `duration`, `cidr` | The setting holds `{ credential: <path> }`, the path of a file, a duration such as `5s`, or a network such as `10.0.0.0/8`. |
| `x-from` | `api.openapi`, `api.wsdl` | If no level sets the setting, it takes the path in this field of the API. It is valid only with `x-type: file`. |

{{% fields "policydefinition" %}}

## Findings

spg validate reports these codes for a definition, for every version, whether an API uses it or not. Any resource can also get `SCHEMA` when it breaks the JSON Schema of its kind. Any file can also get `LOAD_YAML`.

| Code | Severity | Meaning |
| --- | --- | --- |
| `LOAD_NAME` | error | `metadata.name` is not a valid name. |
| `LOAD_DUPLICATE` | error | Another definition has the same name and version. |
| `SOURCE_KIND` | error | A source holds the definition; only a platform input may. |
| `POLICY_NAME_RESERVED` | error | The name starts with `spg-`, but this version of spg knows no standard policy of that name. |
| `DEF_SCHEMA_INVALID` | error | `configSchema` is no valid JSON Schema of draft 2020-12, holds an unknown keyword, refers outside itself, or uses an extension wrongly. |
| `DEF_MERGE` | error | An `x-merge` does not fit the type of its setting, such as `min` on a plain string; `x-merge` or `x-from` stands where spg does not read it; or two parts of the schema contradict each other for one setting. |
| `DEF_WHEN` | error | `when` of a capability names no boolean setting at the top of `configSchema`. |
| `DEF_PHASE` | error | `defaultPhase` names a phase that its direction does not have, or a direction that `directions` lacks. |
| `DEF_FACT_UNPROVIDED` | warning | An item of `requires` is a fact that no definition provides. |
| `DEF_SERVICE_IMAGE_CONFLICT` | error | Two definitions name the same `service`, but only one has `local`, or their `local.image` or `local.digest` differ. |
| `DEF_NEEDS` | error | An item of `needs` is unknown or does not fit the type, the directions or the capabilities, such as `requestBody` without `reads-body`; or an `extProc` definition lacks the headers of one of its directions. |
| `DEF_ADAPTER_UNKNOWN` | error | `implementation.filter` names no filter that spg knows, or the type is `extAuthz`, which spg cannot render. |
| `DEF_ADAPTER_SCHEMA` | error | `configSchema` or `directions` does not fit what the built-in filter accepts, or a setting has `x-type: file` in a `wasm` definition or in an `extProc` definition without `local`: a module and a service outside the pods read no files. |
| `RENDER_CREDENTIAL_TARGET` | error | An `extProc` definition marks a setting `x-type: credential`, but such a policy receives no credentials. |

## Related kinds

{{< next-steps "reference/resources/policy" "reference/resources/policy-binding" "reference/resources/exemption" >}}
