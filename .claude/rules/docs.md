---
paths:
  - "docs/**"
  - "**/README.md"
  - "CLAUDE.md"
  - ".claude/**"
  - "**/*.svg"
---

# Docs

The repository's docs describe **what is built and why**. GitHub issues in `hashgraph/solo-cheetah` hold what is
planned: requirements, designs not built yet, open work and open questions. When a feature ships, its design moves from
the issue and the working docs into the docs here (skill `docs-capture`).

## Which doc a topic goes in

| Doc | Holds |
|---|---|
| `README.md` | What Cheetah is, how to install and run it, links into `docs/`. No design. |
| `docs/GETTING_STARTED.md` | The quick start for a new user. |
| `docs/CONFIGURATION.md` | Every config key: type, default, example, and whether hot reload picks it up. |
| `docs/COMMAND_LINE_OPTIONS.md` | Every command and flag, and hot-reload behavior. |
| `docs/ARCHITECTURE.md` | The pipeline (scanner → processor → storage), components, concurrency, and the decisions behind them. |
| `docs/DEVELOPMENT.md` | Building, testing, local MinIO, logging, debugging, profiling, contributing, releasing. |
| `docs/MEMORY_PROFILING.md` | How memory was measured, and the numbers. |
| `CLAUDE.md`, `.claude/` | Agent guidance. `AGENT.md` is a symlink to `CLAUDE.md` for other agents. |
| `.github/workflows/docs/` | The workflow naming standard and the workflow manifest. |

- **One topic, one home.** Extend the doc that covers a topic; other docs link to it rather than repeat it.
- **Keep the reasons.** A design section says what it is, how it works, its invariants, the decisions and the
  rejected alternatives **with the reason**, and its known limits. The reasons are what a later reader can't get from
  the code: never drop them when you merge, shorten or rewrite a doc.
- **No archive.** Git history is the archive: delete an obsolete doc after moving what still matters.
- **Links resolve.** Check relative links and `#anchors` after you move or rename a heading.

## Working docs (specs, plans, brainstorms, review notes)

They go in **`docs/wip/`**, named `YYYY-MM-DD-<topic>-design.md` or `-plan.md`, committed on the branch so the PR can
be reviewed with them. They never reach `main`: before the PR is ready, run skill `docs-capture`.

## Diagrams

SVG in a `diagrams/` folder next to the doc, readable on GitHub's light and dark themes (an opaque background, a system
font stack, nothing loaded from outside). Keep the editable source (`.drawio`, `.excalidraw`) beside it. The existing
ASCII diagrams are fine to keep.

## Writing style

- Plain, short sentences; say what something is and does, then why. No marketing words, no filler.
- Name things exactly: real paths, types, commands, config keys and flags, in backticks. Link files with relative links.
- State what you checked in the code; cite `path:line` or the type where a reader would want to check.
- Prefer a list or table to a long paragraph; keep lines under 120 characters.
- Every config example must be valid: extensions not globs, camelCase keys, `S3_ACCESS_KEY` not `AWS_ACCESS_KEY_ID`.
- Don't name individuals in documents. No AI attribution.
