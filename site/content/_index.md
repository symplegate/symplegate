---
title: Gatewright
layout: hextra-home
description: Describe APIs, clients, contracts and policies as YAML in Git. gwr checks every change and writes the configuration for Envoy.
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
  {{< hextra/feature-card title="Policies per API" subtitle="Each API chooses its policies, their order and their settings." >}}
  {{< hextra/feature-card title="Envoy's filters first" subtitle="A policy uses a filter built into Envoy. Own code fills only the gaps." >}}
  {{< hextra/feature-card title="Fail closed" subtitle="If a security policy fails, the gateway rejects the request." >}}
  {{< hextra/feature-card title="No secrets in Git" subtitle="Files hold references to secrets, never the secrets themselves." >}}
{{< /hextra/feature-grid >}}

<div class="gwr-home-api">
<div>

{{< example "sample/groups/billing/group.yaml" >}}

</div>
<div>

The team billing describes its API `invoices` in one file.

The file names the host that callers use, the backend behind it and two plans for clients.

`gwr validate` checks the file in every pull request and names each problem with its file and line.

</div>
</div>

<div class="gwr-home-steps">

## Describe, check, render

{{< hextra/feature-grid >}}
  {{< hextra/feature-card title="1. Describe" subtitle="Teams write their APIs, clients and contracts as YAML in one repository." >}}
  {{< hextra/feature-card title="2. Check" subtitle="gwr validate checks every pull request against the model and the rules of the platform." >}}
  {{< hextra/feature-card title="3. Render" subtitle="gwr render turns the configuration of a gateway into files for Envoy." >}}
{{< /hextra/feature-grid >}}

## Where to start

{{< hextra/feature-grid >}}
  {{< hextra/feature-card title="I provide an API" subtitle="Approve clients, set values per environment and see which policies apply." link="docs/guides/api-teams/" >}}
  {{< hextra/feature-card title="I call an API" subtitle="Register your client and request access to an API." link="docs/guides/consumers/" >}}
  {{< hextra/feature-card title="I run the platform" subtitle="Set up the repository, require policies and restrict labels." link="docs/guides/platform/" >}}
{{< /hextra/feature-grid >}}

</div>
