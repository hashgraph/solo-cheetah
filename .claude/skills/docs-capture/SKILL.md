---
name: docs-capture
description: Use when finishing a feature or a working session, before opening or marking a PR ready, when a branch has working docs in docs/wip/ (specs, plans, brainstorms, review notes), when the user asks to "capture", "distill" or "write up" what was decided, and when adding, moving or renaming a package or top-level directory. Moves the session's decisions and insights into the permanent docs, then deletes the working docs.
---

# Capture decisions and insights into the docs

A session that builds a feature decides things the code can't show: why this design, what was tried and dropped,
numbers that were measured, invariants that must hold, traps that cost an hour. Working docs and the conversation hold
them; both are gone after the merge. This skill puts each one where the next reader will look. Rules for where docs go
and how they read: rule `docs`; what the changed files need: rule `docs-check`.

## When

- Before you open a PR, or mark one ready; again after a review round that changed the design.
- When a branch has files in `docs/wip/` (they must not reach `main`).
- At the end of a long session, even with no PR yet, when the user asks to wrap up.
- When cleaning up old working docs: the same steps, with the doc as the only source.

## 1. Collect

Gather candidates from every source, not just the files:

- the conversation: choices the user made, options you weighed and dropped and why, surprises, measurements, failed
  attempts and their cause, constraints the user stated;
- `docs/wip/*` and any plan or spec you wrote;
- the diff (`git diff --stat origin/main...HEAD`, then the parts that change behavior), commit messages, PR review
  comments;
- the GitHub issues the work closes (the design there may have moved on while building).

Write each as one line: the fact, then why it matters. Drop what the code or its doc comments already say plainly, what
is only about this session's process ("ran the tests twice"), and anything not true of the code as merged.

## 2. Sort each item into its home

| The item is | It goes to |
|---|---|
| How a component works, its invariants, its limits | `docs/ARCHITECTURE.md` (the section for that component) |
| A choice with alternatives, and why this one | the same section, as a decision **with the reason** and the rejected alternative |
| A config key, its default, or hot-reload behavior | `docs/CONFIGURATION.md`, and an example in `test/config/.cheetah/` |
| A command or flag | `docs/COMMAND_LINE_OPTIONS.md` |
| A measured number (throughput, memory, latency) | `docs/MEMORY_PROFILING.md` or `docs/ARCHITECTURE.md`, with how it was measured (command, machine, date) |
| A build, test or local-run step | `docs/DEVELOPMENT.md` and `.claude/build-commands.md` |
| A trap an agent will hit again | the matching `.claude/rules/<area>.md`, or `CLAUDE.md` if it spans areas |
| A trap local to one function | a comment at that spot, not a doc |
| A new or moved package or directory | `.claude/directory-structure.md` and `docs/DEVELOPMENT.md` ("Project Structure") |
| Work not done, an open question, a known bug | a GitHub issue in `hashgraph/solo-cheetah` (give the user the issue text; create it only if they agree) |

Check each fact against the code as it is on the branch before you write it, and cite the path or type.

## 3. Write, then delete the working docs

- Edit the target docs; keep their existing structure. Never drop an existing decision or its reason while editing
  around it.
- `git rm` the working docs. If one held something you chose not to carry, say what and why in the PR description.
- Check that `git ls-files docs/wip` prints nothing.
- In the PR description: `Distilled: <wip doc> -> <doc#section>, ...`, and the `Docs:` line from rule `docs-check`.
- Show the user the list from step 1 with where each item went, so they can catch a decision you missed.
