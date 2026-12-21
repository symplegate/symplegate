# Vendored agent skills

The skills in this directory are copied unchanged from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock.

- **License:** MIT, see [LICENSE.mattpocock-skills](LICENSE.mattpocock-skills)
- **Source commit:** [`6634aff`](https://github.com/mattpocock/skills/tree/6634aff3416b6cd9cc6ac825ab68349096ff35eb) (2026-12-19, plugin version 1.3.2)
- **Scope:** four of the 27 skills the author publishes, chosen for the specification phase:
  - `grill-with-docs`: interview that settles the open decisions of a design. Runs only when typed. Uses `grilling` and `domain-modeling`.
  - `grilling`: the interview itself.
  - `domain-modeling`: sharpens terminology and maintains a glossary.
  - `research`: answers a question from primary sources and cites them.
- **Layout:** the source groups skills as `skills/engineering/` and `skills/productivity/`. Here each skill sits directly at `.claude/skills/<name>/`, the path Claude Code documents for project skills.

## Updating

Copy the directories of the skills listed above from the source over the ones here and update the commit. When adding a skill, check which other skills it calls and copy those too. Local changes to a skill are lost in the process, so note them in this file if you make any.
