---
title: "Publish a service image"
description: "Publish the image with its health check and signature, and write its definition."
weight: 6
---

Push the image of a service to a registry, sign its digest and write the definition that pins it. Here you publish `json-depth-limit`. A platform team can then adopt the policy, and run the service in the pods of its gateways or, like `word-filter`, outside them.

## What you need

- The program and the Dockerfile of [Build a policy as a service](/docs/guides/custom-policies/local-service/).
- Docker, and the right to push to a registry, here below `registry.example.com/gateway/services/`.
- cosign 3, and a key pair of cosign. `sign.sh` says how to write one.

## Steps

{{% steps %}}

### Push the image

Build the program for the processor of the nodes that will run it. `build.sh` takes `GOARCH` for that. Then build the image and push it:

{{< example "policies/json-depth-limit/pack.sh" >}}

- The script builds the image for the processor of the program, and pushes it under the tag that you name.
- The last line of the push names the digest of the image: `sha256:` and 64 hexadecimal characters. The definition pins the image by it, and the pod starts `image@digest`. So the tag does not count.
- Push each version under a tag of its own, and never push a tag again. A released version never changes.
- The image keeps its health check through the push. Docker Compose starts the agent of a gateway only once each local service reports healthy, and an image without a health check stops the start.

### Sign the image

Sign the digest with your key, so that platform teams can check that the image is yours:

{{< example "policies/json-depth-limit/sign.sh" >}}

- Give the script the digest that the push printed, never a tag.
- Give `cosign.pub` to every platform team that runs the policy. Keep `cosign.key` out of the repository.
- cosign stores the signature next to the image, in the same repository. A copy with oras and `--include-referrers` takes it along.
- cosign also writes an entry into the public log of Sigstore. For a private policy, pass `--signing-config`, as the script says. A signature without an entry in that log passes `cosign verify` only with `--rekor-threshold=0`. Tell platform teams which way you signed.

The gateway checks no signature of an image. A platform team checks yours by hand when it [adopts the policy](/docs/guides/platform/adopt-a-policy/). An admission controller of its cluster can check it again whenever a pod starts.

### Write the definition

Keep the definition next to the code, one file per version, as `<name>/<version>.yaml`:

{{< example "policies/json-depth-limit/definition/json-depth-limit/1.0.0.yaml" >}}

- **`service`** is the name of the policy with the version of the image, here `json-depth-limit-1-0-0`. A new image gets a new name, so that old and new run side by side in the pod. A new version of the definition with the same image keeps the name.
- **`local`** names the image and its digest, and the `resources` of its container. A platform team can set other resources for its gateway. The service gets the memory of its container in bytes as `SPG_PROC_MEMORY_LIMIT`.
- **`needs`** lists the parts of the request that the service gets, here the headers and the body. A service that reads the body declares `reads-body`.
- **`timeout`** and **`onFailure`** say how long the service may take, and what the gateway does when it fails. The service gets both in its document, as `timeoutMs` and `onFailure`.

A platform team copies the file into its platform inputs. [Write a policy definition](/docs/guides/custom-policies/policy-definition/) explains the other fields.

### Let the image run outside the pods

A platform team can run the same image outside its pods, in a deployment of its own. The package `extproc` then reads these variables as well:

| Variable | Effect |
| --- | --- |
| `SPG_PROC_ADDRESS` | An address such as `:8443`. The service listens there for the gateways and opens no socket. |
| `SPG_PROC_TLS_CERT`, `SPG_PROC_TLS_KEY` | PEM files with the certificate and its key. With them the service speaks TLS, without them plain HTTP/2. |
| `SPG_PROC_TLS_CLIENT_CA` | A PEM file of CA certificates. With it the service accepts only callers with a certificate of one of them. |

`word-filter` runs this way. Its file for Docker Compose sets the variables:

{{< example "policies/word-filter/deploy/compose.yaml" >}}

- **`SPG_PROC_SERVICE`, `SPG_PROC_MEMORY_LIMIT` and `SPG_PROC_LISTEN`** keep their meaning. The deployment sets them.
- **Half a configuration stops the start.** The service does not start with only one of certificate and key, with a client CA but no certificate, with a TLS variable but no `SPG_PROC_ADDRESS`, or with one of the four variables set but empty. It does not start with files that it cannot use either. The message on standard error names the variable or the file.
- **The line `started`** says in `data` how the service listens: `address`, `tls` and `clientCertificates`.
- **New certificates need no restart.** The service reads the files again every minute.
- **No data files.** A policy that reads data files does not start with `SPG_PROC_ADDRESS`, because only the pod of a gateway has them.

Write the definition with `local` all the same. A platform team that runs the service outside its pods removes the block from its copy. The definition of `word-filter` is such a copy, because the examples run it only outside the pods. The files of its deployment name the image:

{{< example "policies/word-filter/definition/word-filter/1.0.0.yaml" >}}

### Keep the connections alive

A connection to a service outside the pods can die without a word. So if nothing has arrived on it for 10 seconds, the gateway asks with an HTTP/2 ping before its next call. Without an answer within 5 seconds, it gives the connection up.

- **The service accepts a ping every 5 seconds,** also while no call is open. A gRPC server with default settings accepts one every 5 minutes. It closes the connection at the third ping that comes too early, with every call on it.
- **The service ends each connection after about 5 minutes.** It tells the gateway to open a new one, and closes the old one once its calls have ended. No call is cut. A Kubernetes Service picks a pod for each connection, so new replicas then get calls too.

The package `extproc` does both. A service without it sets them itself, as [Build a policy without the SDK](/docs/guides/custom-policies/without-sdk/) shows.

### Say how you built it

Tell platform teams, next to the image and the definition:

- the commit of the source and the version of Go. A platform team that builds the same commit with the same Go and `build.sh` gets the same program, and can compare it with yours;
- the version of the SDK, which `go.mod` names;
- how you tested the service. `test.sh` runs its log test;
- whether the image also runs outside the pods.

{{% /steps %}}

## Check that it works

A platform team checks your signature with your public key:

{{< example "policies/configuration/verify.sh" >}}

spg checks your definition among the platform inputs. With the five example policies and a group that uses them all, it finds nothing:

{{< output "external-policies/validate" >}}

[Adopt a policy from another repository](/docs/guides/platform/adopt-a-policy/) shows the review, [Add a service to the pod of the gateway](/docs/guides/platform/services-in-the-pod/) the pod, and [Run a policy service of its own](/docs/guides/platform/services-of-their-own/) a deployment outside the pods.

## Related pages

{{< next-steps "docs/guides/custom-policies/local-service" "docs/guides/custom-policies/policy-definition" "reference/custom-policy-contract" >}}
