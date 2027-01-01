---
title: "spg bundle"
description: "Pack rendered files into a bundle."
weight: 6
---

spg bundle checks the directory of a [bundle](/docs/overview/terms/#bundle) that [spg render](/reference/cli/spg-render/) wrote and packs it as an OCI image layout, which [spg push](/reference/cli/spg-push/) uploads. It adds the [revision](/docs/overview/terms/#revision), the hash of the Git commit that was rendered, to the manifest of the bundle. spg bundle changes nothing in the rendered directory. It needs no network, no Git and no secret store.

## Synopsis

{{< synopsis "spg-bundle" >}}

## Examples

### Pack what spg render wrote

spg render writes the files of the gateway `main` for `prod` into `out/`. The pipeline passes the date of the commit as `--now`, so every run for this commit writes the same files:

{{< output "spg-bundle/render" >}}

spg bundle checks `out/`, adds the revision to its manifest and writes the layout into `bundle/`:

{{< output "spg-bundle/bundle" >}}

The summary line counts the five files of `out/` and names the gateway, the environment and the revision. The [digest](/docs/overview/terms/#digest) names the bundle. spg push uploads the bundle under this digest, and cosign signs it if the environment requires a signature. [Bundle format](/reference/bundle/) describes the layout and [when the digest changes](/reference/bundle/#digest).

### Pass the whole revision

`git log --oneline` shows a short hash of each commit, often 7 characters. spg bundle wants at least 12:

{{< output "spg-bundle/short-revision" >}}

Pass the whole hash, the output of `git rev-parse HEAD`. The [immutable tag](/docs/overview/terms/#immutable-tag) of a bundle, such as `prod-3f2c1ab9e0d4`, holds the first 12 characters. A whole hash and a shortened one give two bundles of the same commit with the same tag, and spg push refuses the second.

### Write into an empty directory

spg bundle writes only into a directory that is empty or does not exist. Here `bundle/` holds the layout of the run before:

{{< output "spg-bundle/not-empty" >}}

Remove the old layout, or name another directory.

### Pack the directory as spg render wrote it

spg bundle refuses a file that the manifest does not list. The Finder of macOS writes `.DS_Store` into a directory that you open:

{{< output "spg-bundle/unlisted" >}}

A file that someone edited after spg render no longer has the SHA-256 that the manifest gives it. Here someone edited `out/envoy/rds/billing.yaml` by hand:

{{< output "spg-bundle/edited" >}}

Render again into an empty directory, and pass the directory from job to job as it is. [Checks](#checks) lists every code.

## Inputs

The one argument is the directory that spg render wrote. It must hold the manifest `bundle.json`, which spg render writes last. spg bundle needs nothing else: the gateway, the bundle, the environment and the [reference date](/docs/overview/terms/#reference-date) stand in the manifest.

- spg bundle lists every entry below the directory. It follows no symbolic link below it, but the directory itself may be a link.
- It reads each listed file only once and packs the bytes that it checked. A file that changes during the run cannot enter the bundle unchecked. It does not read a file that the manifest does not list.
- It compares names byte by byte, also on a file system that ignores the case of letters. It ignores no name, not even `.DS_Store`.
- The modes of the files do not matter, as long as spg can read them. Many pipelines lose them between two jobs.
- An empty directory below it is no error, because a bundle holds only files.
- It sets no limit for the size of the listed files. spg render has checked their size.

A [preview](/docs/overview/terms/#preview) packs like any other bundle. The summary line then says `partial`. [spg push](/reference/cli/spg-push/) refuses a preview with `BUNDLE_PARTIAL`, and the agent with `AGENT_PARTIAL`.

### Checks

spg render checks its files with the same rules before it writes them. spg bundle checks them again, because the directory can change before it runs: a pipeline passes it from one job to the next, a tool adds a file, a person edits one. The agent checks the files by the same rules and would refuse the bundle on the gateway. spg bundle stops it in the pipeline.

It checks in four steps. A step runs only if the one before found nothing, so a changed file gives one finding, not a second one for its content:

1. **Links and special files.** No entry is a symbolic link or anything else that is neither a file nor a directory.
2. **The form of the manifest.** `bundle.json` is in the form in which spg render writes it. It has no field that this release of spg does not know, and no `revision` yet.
3. **The fields and the files.** Every field has a valid value. Every listed file exists and has the SHA-256 that the manifest gives it. Every file of the directory is listed. The name of each directory `@<digest>` below `files/` matches its files. The [time slices](/docs/overview/terms/#time-slice) follow each other in order.
4. **What the files hold.** Each file for Envoy has the form, the names and the fields that spg render writes. Each placeholder of a secret is a whole value, and `credentials` lists it with the files that hold it.

| Code | Meaning |
| --- | --- |
| [`BUNDLE_PATH`](/reference/findings/#BUNDLE_PATH) | An entry is a symbolic link or a special file. Or the manifest lists a path that no bundle has, such as one with `..`, or a path below `schedule/` in `files`. |
| [`BUNDLE_FORMAT`](/reference/findings/#BUNDLE_FORMAT) | `bundle.json` or a file for Envoy is not in the form of spg. Or `bundle.json` has a field that spg does not know, a missing or invalid value, or a `revision` already. Or a placeholder is no whole value, or `credentials` does not list it with its files. |
| [`BUNDLE_UNLISTED_FILE`](/reference/findings/#BUNDLE_UNLISTED_FILE) | The directory holds a file that the manifest does not list, such as `.DS_Store`. |
| [`BUNDLE_DIGEST`](/reference/findings/#BUNDLE_DIGEST) | A listed file is missing or has another content, or the files of a directory `@<digest>` do not give that digest. |
| [`BUNDLE_SCHEDULE`](/reference/findings/#BUNDLE_SCHEDULE) | The time slices are out of order, or one writes or removes a file that it may not. |
| [`BUNDLE_NAME`](/reference/findings/#BUNDLE_NAME) | A file below `envoy/` has a name that no bundle has, or holds a name or a field that spg render never writes. |

Each finding points to line 1, column 1 of the file that is wrong, or of `bundle.json` if the manifest is wrong or a listed file is missing. From a file, the message quotes only paths, fields, names and the ids of placeholders.

Most findings mean that the directory is no longer what spg render wrote. Render it again into an empty directory, with the release of spg that bundles it.

## Options

{{< options "spg-bundle" >}}

- The directory, `--revision` and `-o` are required. An empty value is invalid.
- `--revision` is the hash of the commit that was rendered, as Git writes it: 12 to 64 of the characters `0-9` and `a-f`. The manifest keeps it as you give it.
- `-o` is a directory that is empty or does not exist. It must not lie in the rendered directory.

## Output

{{< tabs >}}

{{< tab name="Text" >}}
One line per finding, then the summary line, as for [spg validate](/reference/cli/spg-validate/#output). The summary counts the files of the directory, `bundle.json` included. After a run without an error, the parenthesis says what spg bundle packed: the gateway, the bundle if the gateway has `bundles`, the environment, `partial` for a preview, the revision and the digest. After an error, it is missing.
{{< /tab >}}

{{< tab name="JSON" >}}
The findings and the counts, as for spg validate. After a run without an error, `digest` follows `summary`:

{{< output "spg-bundle/json" >}}
{{< /tab >}}

{{< tab name="JUnit" >}}
One `testsuite` named `spg bundle`, with one `testcase` per file of the directory and one `failure` per error. JUnit does not show the digest:

{{< output "spg-bundle/junit" >}}
{{< /tab >}}

{{< /tabs >}}

spg bundle names no tag, because only spg push sets tags.

spg bundle writes `oci-layout`, three files below `blobs/sha256/` and, last, `index.json`. If one of them or the report cannot be written, it removes what it wrote.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | spg bundle wrote the layout |
| 1 | at least one finding; each one is an error |
| 2 | spg could not pack: a missing or invalid option, a directory that spg cannot read or that holds no `bundle.json` as a regular file, an `-o` that is not empty or lies in the directory, or a file that spg cannot read or write |

With exit code 1 or 2, spg bundle writes no layout. With exit code 2, spg writes one line to standard error and nothing to standard output.

## See also

{{< next-steps "reference/bundle" "reference/cli/spg-push" "docs/concepts/delivery" >}}
