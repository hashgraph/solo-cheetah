# Workflow Manifest

Every workflow in `.github/workflows/`, named per [`naming-standards.md`](naming-standards.md). Update this table in the
same pull request that adds, removes or renames a workflow, one row per workflow.

| File | `name:` | Trigger | What it does |
|------|---------|---------|--------------|
| `100-user-deploy-release-artifact.yaml` | `100: [USER] Deploy Release` | `workflow_dispatch` (`go-version`, `dry-run-enabled`) | semantic-release from the dispatched branch (`.releaserc`): writes `internal/version/VERSION`, runs `task hash`, `task sign`, `task sbom` and `task sign:sigstore`, publishes the GitHub release with `bin/*` (binaries, hashes, GPG signatures, SPDX SBOMs, Sigstore bundles), attests the binaries' provenance and SBOMs, then builds and pushes the multi-arch image to `ghcr.io/hashgraph/solo-cheetah/cheetah` with BuildKit SBOM and provenance, cosign-signs it by digest and attests its provenance |
| `200-flow-pull-request-checks.yaml` | `200: [FLOW] PR Checks` | `pull_request` (opened, reopened, synchronize), `workflow_dispatch` | Calls `800-call-code-compiles.yaml` (job `Build`) then `800-call-unit-test.yaml` (job `Unit Tests`), both labelled `Standard` |
| `200-flow-pull-request-formatting.yaml` | `200: [FLOW] PR Formatting` | `pull_request_target` (opened, reopened, edited, synchronize), `workflow_dispatch` | Job `Title Check`: the PR title must be a Conventional Commits subject. Runs on `pull_request_target`, so it must never check out the pull request's code |
| `300-flow-merge-queue-controller.yaml` | `300: [FLOW] Merge Queue` | `push` to `trunk-merge/**` | The Trunk merge queue's gate: the same build and unit tests as the PR checks, labelled `Merge Queue` (`.trunk/trunk.yaml` requires them) |
| `800-call-code-compiles.yaml` | `800: [CALL] Code Compiles` | `workflow_call` (`go-version`, `custom-job-label`) | `task build` (every OS and architecture), then `task lint:check` |
| `800-call-unit-test.yaml` | `800: [CALL] Unit Test` | `workflow_call` (`go-version`, `custom-job-label`) | `task test:unit` (`-race`), then appends `unit-test-report.md` to the job summary |

## Required checks

Branch rules on `main` require these **job names** (the check context), not workflow or file names:

- `Build / Standard` and `Unit Tests / Standard`: from `200-flow-pull-request-checks.yaml` (caller job / callee job label).
- `Title Check`: from `200-flow-pull-request-formatting.yaml`.
- `DCO` and `StepSecurity Required Checks`: external apps.

`.trunk/trunk.yaml` requires `Build / Merge Queue` and `Unit Tests / Merge Queue` from
`300-flow-merge-queue-controller.yaml`.

Renaming a workflow or its file is safe. Renaming one of those jobs, or a `custom-job-label`, blocks every pull request
until the ruleset (or `.trunk/trunk.yaml`) is updated to match.
