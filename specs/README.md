# Specifications

This directory holds the specifications that implementation follows, including implementation with Claude Code. `docs/` explains why something is the way it is. `specs/` states what gets built and when it is done.

## Layout

One directory per feature, numbered sequentially:

```text
specs/
├── 001-resource-model/
│   ├── spec.md     # what and why: requirements, examples, acceptance criteria
│   ├── plan.md     # how: architecture, modules, data structures, tests
│   └── tasks.md    # implementation steps as a checklist
└── 002-.../
```

## Rules

- **One spec, one bounded feature.** It must be understandable on its own and refers to `docs/` for background.
- **Requirements carry IDs** from `docs/concept.md` (e.g. A-03), so code, tests and concept stay aligned.
- **Acceptance criteria are testable**, ideally as example YAML with the expected result or error message.
- **`spec.md` changes before the code.** If the implementation deviates, the spec is updated first.
- **Status** is stated at the top of `spec.md`: draft, approved, implemented.
