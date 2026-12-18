---
paths:
  - "cmd/**"
  - "internal/**"
  - "pkg/**"
  - "test/**"
  - "Taskfile.yaml"
  - "Dockerfile"
  - ".releaserc"
  - ".github/workflows/**"
---

# Docs check for every change and PR

Do this before you commit, when you open or update a PR, and when you review one (`/code-review`). It is part of
finishing the change, not a separate task. For where docs go and how to write them, see rule `docs`. This rule covers
what the *changed files* need; what the *session* decided and learned is skill `docs-capture`: run it too before the PR
is ready.

## 1. Find the docs the change touches

List the changed files (`git diff --name-only origin/main...HEAD`) and check the docs for each area:

| The change is in | Check |
|---|---|
| `internal/config/`, a config key or default | `docs/CONFIGURATION.md`, `test/config/.cheetah/*.yaml`, `.claude/rules/configuration.md` |
| `cmd/cheetah/commands/`, a command or flag | `docs/COMMAND_LINE_OPTIONS.md`, `docs/GETTING_STARTED.md` if the quick start uses it; a changed lifecycle log message, `docs/DEVELOPMENT.md` ("Trace the Pipeline Lifecycle") |
| `internal/scanner/`, `internal/processor/`, `internal/matcher/` | `docs/ARCHITECTURE.md`, `docs/CONFIGURATION.md` (`scanner`, `processor`, `fileMatcherConfigs`) |
| `internal/storage/`, a backend or its credentials | `docs/CONFIGURATION.md` (storage), `docs/GETTING_STARTED.md`, `docs/ARCHITECTURE.md` |
| `pkg/logx/` | `docs/DEVELOPMENT.md` ("Logging"), `docs/CONFIGURATION.md` (`log`) |
| `pkg/sniff/`, profiling | `docs/MEMORY_PROFILING.md`, `docs/DEVELOPMENT.md` ("Profiling") |
| `Taskfile.yaml` | `.claude/build-commands.md` (every task), `docs/DEVELOPMENT.md` ("Taskfile Commands") |
| `Dockerfile` | `docs/DEVELOPMENT.md` ("Docker Development"), `docs/GETTING_STARTED.md` |
| `.github/workflows/**` | `.github/workflows/docs/workflow-manifest.md` |
| `.releaserc`, the release workflow | `docs/DEVELOPMENT.md` ("Release Process"), `.claude/rules/github-actions.md` ("Releases") |
| A new or moved package or directory | `.claude/directory-structure.md`, `docs/DEVELOPMENT.md` ("Project Structure") |

## 2. Look for stale bits

For every name the change renames, removes or changes in behavior (type, function, config key and its default, flag,
environment variable, task, path), search the docs and fix what you find:

```bash
git grep -nF '<old name>' -- '*.md'
```

Fix a stale line in the doc you are already touching. For a doc you are not otherwise changing, fix it if the fix is
small, and say in the PR what you changed. Don't rewrite a whole doc without being asked.

## 3. New features need docs

A change that adds something a reader would look up needs a doc change in the same PR: a config key, a flag, a
command, an environment variable, a storage backend, a matcher type, a metric or log message an operator would search
for, or a behavior change in an existing feature.

- If a doc already covers the area, add to it.
- If none does, **don't skip it and don't invent a large doc**. Ask the author: say what the change adds, name the doc
  you would extend or the new `docs/<NAME>.md` you would write, and offer a short draft.

## 4. Say what you did

Tick "This PR updated documentation" in the PR template and add a line to the description, one of:

- `Docs: updated <paths>`
- `Docs: none needed, <reason>` (for example, a test-only change or an internal refactor with no documented behavior)
- `Docs: follow-up needed, <what> (#<issue>)`

and, if the branch had working docs, a line `Distilled: <wip doc> -> <where its insights went>` per doc (skill
`docs-capture`).

When reviewing someone else's PR, report a missing or stale doc as a finding, with the doc path and the line that is
now wrong.
