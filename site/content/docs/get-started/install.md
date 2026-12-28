---
title: "Install gwr"
description: "Build the gwr binary from source for your machine or your pipeline."
weight: 1
---

You build gwr from source into one binary. It runs the same on your machine and in a pipeline.

## What you need

- Git and make
- Go in the version that the repository's file `.tool-versions` names, or [asdf](https://asdf-vm.com) to install it

## Steps

{{% steps %}}

### Get the source

```sh
git clone https://github.com/andreaseri/gatewright.git
cd gatewright
```

### Install Go with asdf

Skip this step if you have the version of Go that `.tool-versions` names.

```sh
asdf plugin add golang
asdf install golang
```

### Build gwr

```sh
make build
```

make checks the version of Go. With another version it stops and names the version it needs. Otherwise it downloads the Go modules that gwr uses and writes the binary `bin/gwr`. It also writes `bin/gwr-agent`, the [agent](/reference/agent/) that runs next to Envoy.

### Put gwr where you run it

{{< tabs >}}
{{< tab name="Your machine" >}}
Copy the binary into a directory on your `PATH`, such as `/usr/local/bin`:

```sh
sudo cp bin/gwr /usr/local/bin/
```
{{< /tab >}}
{{< tab name="A pipeline" >}}
Build gwr in the job with the steps above, or build it once and put it into the image that your jobs use.

To build for the system of your runners, set `GOOS` and `GOARCH`:

```sh
GOOS=linux GOARCH=amd64 make build
```

To check and render, a job needs only the binary and the files of your configuration: no network, no Git, no other program.
{{< /tab >}}
{{< /tabs >}}

{{% /steps %}}

## Check that it works

Run gwr with `--help`. It lists its commands:

{{< output "install/help" >}}

## Related pages

{{< next-steps "docs/get-started/first-configuration" "reference/cli/gwr-validate" >}}
