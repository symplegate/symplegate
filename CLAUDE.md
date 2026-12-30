# Notes for Claude Code

- Implement according to the specs in `specs/<nnn-feature>/`. Read `spec.md`, then `plan.md`, work through `tasks.md` and tick off completed steps.
- Background and decisions are in `docs/concept.md`. If they conflict, the spec wins; report the conflict instead of silently deviating.
- Record decisions in `docs/concept.md`, not as ADRs. Do not create `docs/adr/`, even when a skill such as `domain-modeling` suggests it.
- If the implementation deviates from the spec, update `spec.md` first.
- CI fails for a commit that no person has signed off (`CONTRIBUTING.md`, Sign your work). Never add `Signed-off-by` for yourself, and for the person you work for only if they have told you to. The maintainer has: if `git config user.name` prints `andreaseri`, commit with `git commit -s`. For anyone else, ask before you push. The line counts only with the address of the author or the committer. In a cloud session both are Claude, so leave the line to the person there.
- Everything in this repository is written in English: code, comments, docs, specs, branch names, commit messages and pull requests.
- Name every new branch `feature/<descriptive-branch-name>`, or `fix/<descriptive-branch-name>` for a bug fix, for example `feature/plan-and-contract-rules` or `fix/empty-group-name`. Existing branches keep their names.
- Write prose by the principles of William Zinsser's *On Writing Well*: docs, specs, user documentation, commit messages and pull requests. One thought per sentence, the plainest word that fits, no clutter, active verbs, no summary at the end, and cut every text after writing it. The rules as applied to the documentation site are in `specs/012-documentation-site/spec.md`, section "Writing rules".
