---
title: Gatewright
layout: hextra-home
description: Describe APIs, clients, contracts and policies as YAML in Git, and let gwr check every change and write the configuration for Envoy.
---

<div class="hx:mt-6 hx:mb-6">
{{< hextra/hero-badge link="docs/overview/status/" >}}
  Early stage: see what works today
{{< /hextra/hero-badge >}}
</div>

<div class="hx:mt-6 hx:mb-6">
{{< hextra/hero-headline >}}
  Your API gateway, described in Git
{{< /hextra/hero-headline >}}
</div>

<div class="hx:mb-12">
{{< hextra/hero-subtitle >}}
  Describe APIs, clients, contracts and policies as YAML.&nbsp;<br class="hx:sm:block hx:hidden" />gwr checks every change and writes the configuration for Envoy.
{{< /hextra/hero-subtitle >}}
</div>

<div class="gwr-home-buttons">
{{< hextra/hero-button text="Get started" link="docs/get-started/" >}}
{{< hextra/hero-button text="How it works" link="docs/overview/how-it-works/" style="background: transparent; color: inherit; border: 1px solid currentColor;" >}}
</div>

{{< hextra/feature-grid >}}
  {{< hextra/feature-card title="Git is the only source of truth" subtitle="Every change goes through a pull request, a check and a merge." >}}
  {{< hextra/feature-card title="You never write Envoy configuration" subtitle="You describe APIs and policies. gwr writes what Envoy needs." >}}
  {{< hextra/feature-card title="Policies per API" subtitle="Each API chooses its policies and their settings." >}}
  {{< hextra/feature-card title="Envoy's own filters first" subtitle="A standard policy uses a filter built into Envoy where one exists. A Wasm module or a service fills the gaps." >}}
  {{< hextra/feature-card title="Fail closed" subtitle="If a policy cannot run, the gateway rejects the request. Only a policy that runs as a service can choose to let it pass." >}}
  {{< hextra/feature-card title="No secrets in Git" subtitle="Files hold the paths of secrets, never the secrets." >}}
{{< /hextra/feature-grid >}}

<div class="gwr-home-api">
<div>

{{< example "sample/groups/billing/group.yaml" >}}

</div>
<div>

The team billing describes its API `invoices` in one file.

The file names the host that clients call, the backend behind it and two plans.

`gwr validate` checks the file in every pull request and names each problem with its file and line.

</div>
</div>

<div class="gwr-home-steps">

## Describe, check, deliver

{{< hextra/feature-grid >}}
  {{< hextra/feature-card title="1. Describe" subtitle="Teams write their APIs, clients and contracts as YAML in one repository." >}}
  {{< hextra/feature-card title="2. Check" subtitle="gwr validate checks every pull request against the model and the rules of the platform." >}}
  {{< hextra/feature-card title="3. Deliver" subtitle="gwr writes the files for Envoy and pushes them to a registry. An agent next to Envoy loads them." >}}
{{< /hextra/feature-grid >}}

## Where to start

{{< hextra/feature-grid >}}
  {{< hextra/feature-card title="I provide an API" subtitle="Approve access, set values per environment and see which policies apply." link="docs/guides/api-teams/" >}}
  {{< hextra/feature-card title="I call an API" subtitle="Register your client and request access to an API." link="docs/guides/consumers/" >}}
  {{< hextra/feature-card title="I run the platform" subtitle="Set up the repository, require policies and restrict labels." link="docs/guides/platform/" >}}
{{< /hextra/feature-grid >}}

</div>
