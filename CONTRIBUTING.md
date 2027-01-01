# Contributing to Symplegate

This page says how a change gets into Symplegate.

## Ask, report, propose

- **A question or an idea:** start a discussion.
- **A bug:** open an issue with the bug form. Say which versions of `spg`, the agent and Envoy you run, what you did, what you expected and what happened. A small configuration that shows the bug helps most.
- **A security problem:** do not open an issue. Follow [SECURITY.md](SECURITY.md).
- **A feature:** open an issue before you write code. It saves your time if the change does not fit.

## How the project works

Symplegate is built from specifications.

- `docs/concept.md` records the decisions and their reasons.
- `specs/<nnn-feature>/spec.md` says what gets built. `plan.md` says how, and `tasks.md` lists the steps.
- A change in behaviour changes `spec.md` first, in the same pull request as the code.

One person, Andreas Eri, maintains the project and decides what goes in.

## Make a change

1. Fork the repository and create a branch.
2. Install the Go version named in `.tool-versions`. The README shows how.
3. Make the change. Keep one topic per pull request.
4. Add a test for new behaviour. A bug fix gets a test that fails without the fix.
5. Run `make check`. It runs gofmt, go vet, staticcheck, the tests, and checks of the imports and the licenses.
6. Sign off every commit (see below).
7. Open the pull request. Say what changes and why, which spec you changed and how you tested.

CI also runs the rendered configuration through Envoy, sends requests through a running Envoy, runs both validators and the example policies behind it, and fuzzes the validator packages that a pull request changes. You can run each yourself with `make envoy-validate`, `make e2e`, `make e2e-validators` and `make fuzz`; `make e2e-validators` needs Docker.

## Rules for the content

- Everything is in English: code, comments, docs and commit messages.
- A statement about Envoy says where it comes from: **documented** with a link, **tested** with the version, or **assessed**.
- Prose is plain. One thought per sentence, the simplest word that fits, active verbs.
- Examples use invented names and the hosts `example.com` or `*.internal`. No real hosts, clients or keys.
- A policy that serves one organization belongs in that organization's repository. The catalog takes policies of general use.

## Sign your work

Every commit needs a line like this:

```text
Signed-off-by: Ada Example <ada@example.com>
```

`git commit -s` adds it. With the line you certify the [Developer Certificate of Origin 1.1](https://developercertificate.org/): you wrote the change, or you have the right to submit it, under the license of the project. Use a name you are known by and an address that reaches you.

CI checks every commit of a pull request except merges. The address must be that of the commit's author or committer, as `git commit -s` writes it.

To add a missing line to the last commit, run `git commit --amend -s`. To add it to every commit of your branch, run the command that the failed check prints. It drops merges and what you changed in them; `git diff ORIG_HEAD` shows what is missing. Then push with `git push --force-with-lease`.

## License

Symplegate is under the [Apache License 2.0](LICENSE). Your contribution is under the same license. There is no contributor license agreement to sign.

## Code written with a language model

You may use one. You are the author all the same: read the change, test it, and sign it off. The tool must not sign off on its own. Name it in the pull request.

## Dependencies and copied code

- A new dependency needs a reason in the pull request and one of these licenses: Apache 2.0, BSD, MIT, ISC or MPL 2.0. `make check` fails if a release would link a module with any other. It also fails for a license text that it does not know, and prints the line to add to `third_party/licenses.txt` once you have read the text. The review checks the license of a module that only tests use.
- Copied code goes into `third_party/` with its license file and a note of every change in `third_party/README.md`.
- Test documents need a license that allows redistribution.

## Secrets

CI looks for secrets in every commit. If it finds one, replace the secret first, because a pushed commit can be read, and then take it out of the commits. Test data that looks like a secret goes on the list in `.gitleaks.toml`.

## Review

The maintainer answers within seven days. A review may ask for changes; push them as new commits to the same branch. The maintainer merges.

## Conduct

The [code of conduct](CODE_OF_CONDUCT.md) applies to everyone in the project.
