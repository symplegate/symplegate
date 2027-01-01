---
title: "Install spg"
description: "Get the spg binary for your machine or your pipeline."
weight: 1
---

spg is one binary. It runs the same on your machine and in a pipeline.

## What you need

- Linux or macOS, on amd64 or arm64
- [gh](https://cli.github.com), the command line of GitHub, logged in with an account that can read the [repository](https://github.com/symplegate/symplegate). The repository is private, so every download needs a login.

## Steps

{{% steps %}}

### Download spg

`v0.1.0-rc.1` is a [candidate](/docs/overview/status/#candidates) for the first release. It still carries the old name of the project, so the commands below find no archive. Until the next candidate is out, [build spg from source](#build-spg-from-source).

{{< tabs >}}
{{< tab name="Linux" >}}
```sh
gh release download v0.1.0-rc.1 --repo symplegate/symplegate \
  --pattern 'spg_*_linux_amd64.tar.gz' --pattern checksums.txt
```

On arm64, write `arm64` in place of `amd64`.
{{< /tab >}}
{{< tab name="macOS" >}}
```sh
gh release download v0.1.0-rc.1 --repo symplegate/symplegate \
  --pattern 'spg_*_darwin_arm64.tar.gz' --pattern checksums.txt
```

On a Mac with an Intel processor, write `amd64` in place of `arm64`.
{{< /tab >}}
{{< /tabs >}}

### Check the download

{{< tabs >}}
{{< tab name="Linux" >}}
```sh
sha256sum --ignore-missing -c checksums.txt
```
{{< /tab >}}
{{< tab name="macOS" >}}
```sh
shasum -a 256 --ignore-missing -c checksums.txt
```
{{< /tab >}}
{{< /tabs >}}

The command prints the name of the archive and `OK`. If it prints `FAILED`, delete the archive and download it again.

### Put spg where you run it

{{< tabs >}}
{{< tab name="Your machine" >}}
Unpack the binary and move it into a directory on your `PATH`, such as `/usr/local/bin`:

```sh
tar -xzf spg_*.tar.gz spg
sudo mv spg /usr/local/bin/
```
{{< /tab >}}
{{< tab name="A pipeline" >}}
Download spg in the job with the steps above, or put the binary into the image that your jobs use. In a job, gh takes the login from the variable `GH_TOKEN`: a token that can read the repository.

To check and render, a job needs only the binary and the files of your configuration: no network, no Git, no other program.
{{< /tab >}}
{{< /tabs >}}

{{% /steps %}}

## Check that it works

`spg --version` prints the version that you downloaded, such as `spg v0.1.0-rc.1`. With `--help`, spg lists its commands:

{{< output "install/help" >}}

## Build spg from source

Build spg yourself to use a change that is in no release yet. You need Git, make and Go in the version that the repository's file `.tool-versions` names.

```sh
git clone https://github.com/symplegate/symplegate.git
cd symplegate
make build
```

make stops if you have another version of Go, and names the one it needs. Otherwise it downloads the Go modules that spg uses and writes `bin/spg` and `bin/spg-agent`, the [agent](/reference/agent/). To build for another system, set `GOOS` and `GOARCH`, such as `GOOS=linux GOARCH=amd64 make build`.

## Related pages

{{< next-steps "docs/get-started/first-configuration" "docs/get-started/local-gateway" "reference/cli/spg-validate" >}}
