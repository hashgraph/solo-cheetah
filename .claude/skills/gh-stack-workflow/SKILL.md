---
name: gh-stack-workflow
description: How stacked pull requests are created and maintained in this repository with the `gh stack` extension — linking already-open PRs into a stack, building a stack from scratch, rebasing a stack when a lower branch is amended, and the git traps that have actually cost work in these repositories (amending a base then rebasing the wrong way, worktrees pinning a branch, stale generated files and vendor trees, semantic conflicts git cannot see). Load this before opening a PR that builds on another PR's branch, or before rebasing anything in a chain.
---

# Stacked pull requests

A change that is too large for one reviewable PR is split into a chain, each PR building on the
one below. In this repository that chain must be a **real `gh stack` stack**, not a set of
hand-set base branches.

## The rule

Setting `--base <branch>` on `gh pr create`, or patching `base` through `gh api`, produces the
right *diff* and nothing else — no tracking metadata, no stack navigation between the PRs on
GitHub, and nothing that survives a reviewer merging out of order. The stack is what makes the
chain legible and mergeable as a unit.

Both are needed: the base makes each PR's diff show only its own work, and the stack makes the
chain a first-class thing on GitHub. `gh stack` sets the bases for you.

## The two commands you will actually use

### PRs already open — the common case

`gh stack link` adopts existing PRs without requiring local stack state. Arguments are
**bottom to top**, and may be PR numbers, branch names, or PR URLs:

```bash
gh stack link 150 151 152
# ✓ Updated stack to 3 PRs (stack #153)
```

It is idempotent and additive: re-running it on a chain that already forms a stack updates that
stack rather than creating a second one, and existing PRs are never removed. Branch arguments are
pushed automatically, and a branch with no PR yet gets one created with the correct base.

### Building a stack from branches

```bash
gh stack init 150-config-upload-timeout 151-processor-upload-timeout 152-docs-upload-timeout
gh stack submit
```

`init` adopts branches that exist and creates the ones that do not; the first is based on the
default branch and each subsequent one on its predecessor. Use `--base` for a different trunk.

Other verbs: `gh stack view`, `gh stack checkout`, `gh stack rebase`, `gh stack sync`,
`gh stack merge`, `gh stack modify`, `gh stack unstack`.

## Choosing the order

Order by **dependency, not by which branch was written first**. The question to ask is which
change has to exist for the next one to make sense.

In this codebase the dependency edges are usually
`internal/config` (a key, its default and validation) → `internal/core` / `internal/matcher` /
`internal/storage` (the behavior) → `internal/scanner` / `internal/processor` (the pipeline that
uses it) → `cmd/cheetah/commands` (the flag and the controller wiring) → `docs/` and
`test/config/.cheetah/`. A config key has to land before the processor reads it, and the processor
before the flag that exposes it. Splitting the other way produces a middle PR that does not compile
or test on its own. A config key and its `docs/CONFIGURATION.md` entry travel together: a PR must
not leave `main` with an undocumented key (rule `docs-check`).

## Rebasing a stack, and the traps

When a lower branch changes, every branch above it is stale. `gh stack rebase` handles the common
case. When doing it by hand, these have gone wrong before:

### An amended base needs `--onto`

If the lower branch was **amended** rather than extended, the old and new commits have different
trees, and a plain `git rebase <new-tip>` tries to replay the superseded commit as well —
producing spurious add/add conflicts on files both versions created.

```bash
# WRONG when the base was amended: replays the old commit too
git rebase --gpg-sign 4b333ba

# RIGHT: replay only the commits after the old tip
git rebase --gpg-sign --onto <new-base-tip> <old-base-tip>
```

### A failed checkout leaves you on the branch you were on

`git checkout <branch>` fails if a worktree holds that branch. Chained without `set -e`, the
rebase that follows then runs against whatever is checked out — which can rebase `main`.
Always assert the branch before rebasing:

```bash
set -e
git checkout -q "$b"
[ "$(git branch --show-current)" = "$b" ] || { echo "ABORT"; exit 1; }
git rebase --gpg-sign "$onto"
```

Free the worktree first (`git worktree remove --force <path>`; `git worktree prune`) rather than
working around the refusal. Note `git reset --hard` is denied by policy — recover a moved branch
with `git switch --detach <sha>` then `git branch -f <name> <sha>`.

### A green run can hide a broken tree

Three things here are generated and can disagree with the sources after a rebase:

- `vendor/` (committed): a `go.mod` / `go.sum` conflict resolved by hand can leave
  `vendor/modules.txt` describing the old module set ("inconsistent vendoring"), or worse, building
  against it. Never resolve a conflict inside `vendor/` by hand: settle `go.mod` and `go.sum`, run
  `task vendor`, and commit what it writes.
- `internal/version/COMMIT` and `VERSION`, written by `go generate`.
- the Go build and test caches: a cached `ok` replays for inputs Go thinks are unchanged.

After resolving conflicts in a stack, trust a clean run, not an incremental one:

```bash
go mod tidy && git diff --exit-code -- go.mod go.sum
task vendor && git status --short -- vendor   # commit anything it lists
task vendor:check && task generate
go build ./... && go test -race -count=1 ./internal/... ./pkg/... ./cmd/...
```

### Don't hand-merge `go.sum`

Take the lower branch's `go.mod` and `go.sum`, re-apply only the upper branch's own dependency
change with `go get`, then `go mod tidy` and `task vendor`. A hand-merged `go.sum` can pass locally and fail
`go mod verify` in CI, and a dependency change still needs a repository manager's approval on the
PR that introduces it.

### Semantic conflicts git cannot see

Two branches can change the same contract in **different files** — which produces no textual
conflict and breaks only once they are stacked. The shape to watch for here: a config key's
`yaml` tag in `internal/config/`, its validation in `validator.go`, its row in
`docs/CONFIGURATION.md` and its use in `test/config/.cheetah/*.yaml`, with no compiler link
between the tag and the YAML. Two stacked branches each renaming "the" key are editing different
places, so a rebase merges cleanly and the example configs silently stop setting it. The same
applies to storage type constants in `internal/storage/const.go` and matcher names in
`internal/matcher/`. Check every place after any rebase that touched one. Where a duplicate really
is the same declaration (a test helper added in both), resolve by removing the copy from the
**upper** branch: the lower one already provides it, and deleting it there would break that branch
standalone.

## Verifying

After linking or rebasing, confirm each PR's base is the branch below it and that a stack number
was reported:

```bash
gh stack view
gh pr list --state open --limit 60 --json number,baseRefName,title \
  --jq '.[] | "\(.number)  base=\(.baseRefName)  \(.title)"'
```

Every PR still needs a Conventional Commits title (`Title Check`, `200-flow-pull-request-formatting.yaml`),
DCO sign-offs on every commit, the `Build / Standard` and `Unit Tests / Standard` checks, and is
squash-merged through the Trunk merge queue; stacking replaces none of that, nor CODEOWNERS review.
Most paths fall through to the `*` rule (`@hashgraph/release-engineering`), and `.github/workflows/`
additionally needs `@hashgraph/release-engineering-managers` and `@hashgraph/platform-ci`, so a
stack that touches workflows needs those reviewers on every PR in the chain, not just the bottom one.

Run `gh` as **`env -u GITHUB_TOKEN gh ...`**. Where `GITHUB_TOKEN` is exported as a fine-grained
PAT (`github_pat_…`), `gh` prefers it over the credential from `gh auth login` and calls that need
broader scope — `gh pr edit`, `gh pr checks`, `statusCheckRollup` — fail with
*"Resource not accessible by personal access token"*. That is the environment shadowing the
credential, not a repository restriction: unset the variable and `gh` falls back to the credential
`gh auth login` stored.

`gh api -X PATCH repos/hashgraph/solo-cheetah/pulls/<n> -F body=@file` remains the better tool for
a body edit regardless — but note it **overwrites** the body, so read the current one first.
