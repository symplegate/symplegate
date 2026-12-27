---
title: "Install gwr"
description: "Build the gwr binary from source for your machine or your pipeline."
weight: 1
---

You build gwr from its source code and get one binary, which runs the same on your machine and in a pipeline.

## What you need

- Git and make
- Go in the version that the file `.tool-versions` of the repository names, or [asdf](https://asdf-vm.com) to install it

## Steps

{{% steps %}}

### Get the source

```sh
git clone https://github.com/andreaseri/gatewright.git
cd gatewright
```

### Install Go with asdf

Skip this step if you have the version of Go that `.tool-versions` names. Otherwise install it with asdf:

```sh
asdf plugin add golang
asdf install golang
```

### Build gwr

```sh
make build
```

make checks the version of Go, downloads the Go modules that gwr uses and writes the binary `bin/gwr`. With another version of Go it stops and names the version it needs.

### Put gwr where you run it

{{< tabs >}}
{{< tab name="Your machine" >}}
Copy the binary into a directory on your `PATH`, such as `/usr/local/bin`:

```sh
sudo cp bin/gwr /usr/local/bin/
```
{{< /tab >}}
{{< tab name="A pipeline" >}}
A pipeline job runs the same binary. Build it in the job with the steps above, or build it once and put it into the image that your jobs use.

To build for the system of your runners, set `GOOS` and `GOARCH`:

```sh
GOOS=linux GOARCH=amd64 make build
```

gwr needs no network and no Git, and it starts no other program. A job needs only the binary and the files of your configuration.
{{< /tab >}}
{{< /tabs >}}

{{% /steps %}}

## Check that it works

Run gwr with `--help`. It lists its commands:

{{< output "install/help" >}}

## Related pages

{{< next-steps "docs/get-started/first-configuration" "reference/cli/gwr-validate" >}}
