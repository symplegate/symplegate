# Notes for Claude Code

- Implement according to the specs in `specs/<nnn-feature>/`. Read `spec.md`, then `plan.md`, work through `tasks.md` and tick off completed steps.
- Background and decisions are in `docs/concept.md`. If they conflict, the spec wins; report the conflict instead of silently deviating.
- Record decisions in `docs/concept.md`, not as ADRs. Do not create `docs/adr/`, even when a skill such as `domain-modeling` suggests it.
- If the implementation deviates from the spec, update `spec.md` first.
- Everything in this repository is written in English: code, comments, docs, specs, branch names, commit messages and pull requests.
- Name every new branch `feature/<descriptive-branch-name>`, or `fix/<descriptive-branch-name>` for a bug fix, for example `feature/plan-and-contract-rules` or `fix/empty-group-name`. Existing branches keep their names.
