---
title: "spg push"
description: "Upload a bundle and move the tag of the environment."
weight: 7
---

spg push uploads a [bundle](/docs/overview/terms/#bundle) to a registry and moves the [tag](/docs/overview/terms/#tag) of its environment to it. The [agents](/reference/agent/) of the environment follow that tag. With `--existing`, spg push takes a bundle that is in the registry already and moves the tag to it. If the environment asks for a signature, it checks the signature first. It needs no Git and no secret store.

## Synopsis

{{< synopsis "spg-push" >}}

## Examples

### Push a bundle

The pipeline renders the gateway `main` for `prod` and packs the files with the [revision](/docs/overview/terms/#revision), as on [spg bundle](/reference/cli/spg-bundle/#pack-what-spg-render-wrote):

{{< output "spg-push/render" >}}

{{< output "spg-push/bundle" >}}

spg push uploads the directory that spg bundle wrote:

{{< output "spg-push/push" >}}

The summary line names the [digest](/docs/overview/terms/#digest) of the bundle, which spg bundle printed, and the two tags that spg push set:

- `prod-3f2c1ab9e0d4` is the [immutable tag](/docs/overview/terms/#immutable-tag): the environment and the first 12 characters of the revision. It never moves, so you can always return to this bundle.
- `prod` is the tag of the environment. The agents of `prod` follow it.

spg push sets the immutable tag first and moves the tag of the environment last. So the agents never see a bundle that is only partly uploaded. spg push also writes a [receipt](#receipt).

The last push wins, so a pipeline that ends late moves the tag back to its older bundle. Run the pushes to one environment one after another, in the order of the commits, as [From Git to the gateway](/docs/concepts/delivery/#push) explains.

### Push again

A run that stopped early can run again as it is. Until its last request, the tag of the environment has not moved:

{{< output "spg-push/push-again" >}}

The registry holds the immutable tag with this digest. spg push uploads nothing and only moves `prod`, even if it points to this bundle already.

### Push a revision only once

Because the immutable tag never moves, spg push refuses other content under a revision that the registry holds. Here [spg render](/reference/cli/spg-render/) ran for the same commit with `--now 2027-01-16`. Another [reference date](/docs/overview/terms/#reference-date) gives another bundle, and spg bundle packed it with the same revision:

{{< output "spg-push/conflict" >}}

spg push sends nothing more. A newer release of spg also gives another bundle for the same commit, because the bundle names the release, and so does a [shortened revision](/reference/cli/spg-bundle/#pass-the-whole-revision). To return to the bundle that exists, use `--existing`. To change it, make a new commit.

### Push a bundle that needs a signature

An environment can require signed bundles. Here `prod` names the signer `config-pipeline-prod` under `trust.verify.bundle`, in the default mode `enforce`:

{{< example "spg-push-signed/platform/environments/prod.yaml" >}}

spg render records this in the [manifest](/reference/bundle/#manifest) as `signature.required`, so this bundle has another digest than the one of the first example. spg push refuses to move the tag, because the agents would get an unsigned bundle:

{{< output "spg-push-signed/push" >}}

spg push checks this before its first request, so it has uploaded nothing. With `--hold`, it uploads the bundle and sets only the immutable tag:

{{< output "spg-push-signed/hold" >}}

Sign the digest with cosign 3. cosign stores the signature in the same repository as the bundle. An empty signing configuration keeps cosign away from the public Sigstore services:

```sh
cosign signing-config create --out signing-config.json
cosign sign --yes --key "$KEY" --signing-config signing-config.json \
  registry.example.com/gateway/bundles/main@sha256:4c418db40df08e64b8d65571b94647276e9f70d06c4c8fbc88e540111a1dff9e
```

`$KEY` is the private key of `config-pipeline-prod`: a file, whose password cosign reads from `COSIGN_PASSWORD`, or a key in a KMS. Sign the digest, not a tag, so that nobody can swap the bundle in between. In a pipeline, `--format json` gives the digest in the field `digest`.

Then `--existing` checks the signature against the signers of `prod` and moves the tag. Without a signature it refuses:

{{< output "spg-push-signed/existing" >}}

The finding points to the entry that demands the signature. It names the signer and the digest to sign. Once cosign has signed that digest, the same call moves `prod` and names both tags:

{{< output "spg-push-signed/existing-signed" >}}

[Sign and verify bundles](/docs/guides/platform/sign-and-verify/#sign-in-the-pipeline) puts spg push `--hold`, cosign and spg push `--existing` into a pipeline.

With `mode: enforce`, spg push ends with exit code 2 if the registry does not give the signatures. With `mode: warn`, it moves the tag without a valid signature, and also when the registry does not give the signatures. It then reports `PUSH_SIGNATURE_INVALID` as a warning. [Signatures and trust](/docs/concepts/signing/#modes) compares the modes.

### Return to an earlier bundle

`--existing` also moves the tag back. A later commit, `8d41c07b`, has moved `prod` to its bundle. This call returns `prod` to the bundle of `3f2c1ab9`:

{{< output "spg-push/existing" >}}

The environment `prod` of this example requires no signature, so spg push moves the tag without a check. [Roll back a change](/docs/guides/platform/rollback/) shows the whole procedure.

## Inputs

spg push takes its bundle from one of two places:

- **`<layout>`** is the directory that spg bundle wrote, an OCI image layout. spg push takes the one bundle in it. It ignores the other entries of `index.json`, such as signatures, and does not upload them. A layout without a bundle, or with two different ones, is exit code 2.
- **`--existing <tag>`** names the immutable tag of a bundle in the repository of `--to`. A tag that does not exist, a tag that names no bundle and the tag of an environment, such as `prod`, are exit code 2. So is a tag that is not the immutable tag of its own bundle. A bundle of `test` under the tag `prod-3f2c1ab9e0d4` would otherwise move `test`, though you named `prod`.

spg push checks the manifest of the bundle. It does not unpack the files: spg bundle has checked them, the digest covers them, and the agent checks them again. As an error, each of these findings stops spg push before a tag moves. For a layout, the first four stop it before the first request:

| Code | Meaning |
| --- | --- |
| [`BUNDLE_FORMAT`](/reference/findings/#BUNDLE_FORMAT) | The manifest is not in the form that spg bundle writes, has a version or a field that this spg does not know, or has a revision that is not 12 to 64 of the characters `0-9` and `a-f`. |
| [`BUNDLE_PARTIAL`](/reference/findings/#BUNDLE_PARTIAL) | The bundle is a [preview](/docs/overview/terms/#preview). |
| [`BUNDLE_REVISION_MISSING`](/reference/findings/#BUNDLE_REVISION_MISSING) | The bundle has no revision. |
| [`PUSH_SIGNATURE_REQUIRED`](/reference/findings/#PUSH_SIGNATURE_REQUIRED) | The environment requires a signature, and `--hold` is missing. `--existing` checks the signature instead. |
| [`PUSH_TAG_CONFLICT`](/reference/findings/#PUSH_TAG_CONFLICT) | The immutable tag names a bundle with other content. |
| [`PUSH_SIGNATURE_INVALID`](/reference/findings/#PUSH_SIGNATURE_INVALID) | With `--existing`: the bundle has no valid signature from a signer of the environment. With `mode: warn` it is a warning, and the tag moves. |

With `--existing`, spg push ignores fields that it does not know. So you can return to a bundle of an older or a newer release of spg.

A preview holds only part of the configuration. The summary lines of spg render and spg bundle say `partial`, and spg push refuses it:

{{< output "spg-push/preview" >}}

With `--existing`, spg push also needs the [environment](/reference/resources/environment/) of the bundle, for its signers:

- It takes the name of the environment from the bundle, and the `Environment` of that name from the `--platform` inputs. If they lack it, spg push ends with exit code 2 and names the environments that they hold.
- It reports the findings that spg validate has for that `Environment`, except [`ENV_SERVICE_UNUSED`](/reference/findings/#ENV_SERVICE_UNUSED), which depends on the policy definitions. It reports no others. A mistake in another resource does not stop a rollback. A file that is no valid YAML does (`LOAD_YAML`), because it could hold the `Environment`.
- It accepts `--source` and does not read it, so a pipeline can pass the same inputs to every command.

spg reads the files below a platform input as [spg validate](/reference/cli/spg-validate/#inputs) does.

### Registry access

spg push contacts the registry of `--to` and the hosts that the registry names: its token service, and a storage to which it redirects a download. It sends the bundle to no other host, and your login only to the registry and its token service. If the registry redirects an upload or a change to another address, spg push ends with exit code 2.

- **Login.** spg push reads it from `config.json` in the directory that `DOCKER_CONFIG` names, by default `~/.docker`. This is the file that `docker login` writes. spg push takes the entry for the host of `--to` with its port. Without one, it takes the first entry, sorted by key, that names the host with a scheme or a path. It reads `auth`, `username` with `password`, `identitytoken` and `registrytoken`. Without the file or the entry, it sends no login. There is no option and no variable for a password.
- **No credential helper.** spg starts no other program, so a login that a credential helper keeps does not reach it. If the registry refuses the login, the message names the file and says whether it has an entry for the host or names a helper.
- **TLS.** spg push speaks TLS with every host and checks its certificate. Only a registry at `localhost` or in `127.0.0.0/8` gets plain HTTP. spg trusts the CA certificates of the system, or those that `SSL_CERT_FILE` and `SSL_CERT_DIR` name. `HTTPS_PROXY` and `NO_PROXY` work as for other programs.
- **Limits and repeats.** Connecting may take 30 seconds, and starting TLS as long again. A request ends after 60 seconds without a byte in either direction, and the whole run after 10 minutes. After `429`, a status from 500 on other than `501`, or a missing or partial answer, spg push repeats the step up to five times. It waits 1, 2, 4, 8 and 16 seconds, or longer if `Retry-After` asks for it. If the wait would end after the 10 minutes, it gives up at once. Before it repeats a step, it checks what the registry holds already, because a request without an answer can have worked. An unknown host, a refused connection or an untrusted certificate ends the run at once.

An error of the registry ends spg push with exit code 2 and the line `spg: cannot push to <repository>: <reason>`. The reason names the host that failed, with the status and the error code of the registry. If the answer to the last request is missing, the tag may have moved, and the line says so. Run the same call again.

## Options

{{< options "spg-push" >}}

- Name a layout or `--existing`, not both. `--to` is required.
- `--to` has the form `<host>[:<port>]/<path>`, as `bundle.repository` of the gateway. The first part must be a host: a name with a dot or a port, or `localhost`. A missing host, a scheme, a tag, a digest, a capital letter in the path or a `/` at the end is exit code 2. For a gateway with `bundles`, the path ends with the name of the bundle.
- `--hold` does not go with `--existing`.
- `--platform` and `--source` go only with `--existing`, which needs at least one `--platform`.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line per finding, then the summary line. spg push counts one file, the bundle. A finding points to line 1, column 1 of the layout, such as `bundle:1:1`. With `--existing` it points to `<repository>:<tag>`, because the bundle lies in the registry. `PUSH_SIGNATURE_INVALID` points to `bundle` under `trust.verify` of the environment.

After a success, the summary line names the digest and the tags that the run set or found, the immutable tag first.
{{< /tab >}}

{{< tab name="JSON" >}}
One object with the findings and the counts. After a success, `digest` and `tags` follow `summary`. After an error both are missing.

{{< output "spg-push/json" >}}
{{< /tab >}}

{{< tab name="JUnit" >}}
One `testsuite` named `spg push`, with one `testcase` for the bundle and one `failure` per error. An environment with a finding gets a `testcase` of its own. JUnit shows no digest.

{{< output "spg-push/junit" >}}
{{< /tab >}}

{{< /tabs >}}

### Receipt

The call that moves the tag of the environment writes `push-receipt.json`: spg push without `--hold`, and spg push `--existing`. The receipt records which bundle the environment got. It lies in the directory that holds the layout, here next to `bundle/`, and with `--existing` in the current directory. It is not part of the bundle. After the first example, run at 10:42:07 UTC on 2027-01-15, it holds:

{{< written "spg-push/push/push-receipt.json" >}}

- `revision` is the revision as spg bundle got it.
- `pushedAt` is the time in UTC, to the second, after the tag moved.
- For a gateway with `bundles`, the receipt has `bundle` after `gateway`.

spg push replaces an older receipt as a whole. Before its first request, it makes sure that it can write the file. If the tag has moved and the receipt still cannot be written, spg push ends with exit code 2 and says so. Run the same call again. After any other error it writes no receipt, and an older one stays.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the tags point to the bundle: both, or with `--hold` the immutable tag; warnings are allowed |
| 1 | at least one error; no tag has moved |
| 2 | spg push could not run: an unknown option or value, a layout, platform input or login file that it cannot read, a tag that does not exist or is no immutable tag, an environment that the platform inputs lack, a receipt that it cannot write, or an error of the registry |

With exit code 2, spg writes one line to standard error and nothing to standard output. Here nobody has pushed the commit to `test`:

{{< output "spg-push/existing-missing" >}}

## See also

{{< next-steps "reference/cli/spg-bundle" "docs/guides/platform/rollback" "docs/guides/platform/sign-and-verify" "docs/concepts/delivery" "docs/concepts/signing" >}}
