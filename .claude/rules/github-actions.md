---
paths:
  - ".github/**"
  - ".trunk/**"
  - ".releaserc"
---

# GitHub Actions

- **Pin by SHA.** Every external action in `.github/workflows/*.yaml` is pinned by full commit SHA, not by tag, with a
  `# vX.Y.Z` trailing comment. Dependabot (`.github/dependabot.yml`, daily) keeps the SHA fresh.
- **Prefer StepSecurity forks.** Where StepSecurity maintains a hardened fork of an upstream action (`step-security/*`),
  use it, pinned to the **same version** the upstream pin used. If the fork doesn't carry that exact version tag, keep
  the upstream action (still SHA-pinned) rather than silently bumping the version.
- **Harden every job.** `step-security/harden-runner` is the first step of every job.
- **Boilerplate.** `defaults.run.shell: bash`; explicit least-privilege `permissions:` (default `contents: read`,
  escalate per job); `concurrency:` on triggered workflows, `cancel-in-progress: true` for pull request and merge-queue
  runs and `false` for `100-user-*`.
- **Runners.** Jobs run on the self-hosted `solo-linux-medium` runners, not GitHub-hosted ones.
- **`pull_request_target` never checks out the PR.** `200-flow-pull-request-formatting.yaml` runs with the base
  repository's token; it must only read the event payload.
- **Naming.** Workflows follow [`.github/workflows/docs/naming-standards.md`](../../.github/workflows/docs/naming-standards.md).
  Filename `ddd-<code>-<name>.yaml`: lowercase, hyphen-separated, name ≤ 30 chars. Workflow `name:` is
  `"ddd: [CODE] Title"`, title ≤ 21 chars. `ddd` is the category: `000` user-centric, `100` operational
  (dispatch-only), `200` pull request checks, `300` triggered on `main` (and the merge queue), `700` AI helpers, `800`
  reusable, `900` cron. `<code>` describes the trigger: `user`/`flow`/`call`/`cron`/`disp`
  (`[USER]`/`[FLOW]`/`[CALL]`/`[CRON]`/`[DISP]` in `name:`). Example:
  `200-flow-pull-request-formatting.yaml` → `"200: [FLOW] PR Formatting"`. Reusable workflows are referenced as
  `uses: ./.github/workflows/800-call-<name>.yaml`.
- **Keep the manifest current.** [`.github/workflows/docs/workflow-manifest.md`](../../.github/workflows/docs/workflow-manifest.md)
  lists every workflow; update it when adding, removing or renaming one.
- **Required checks are job names.** `main` requires `Build / Standard`, `Unit Tests / Standard` and `Title Check`,
  plus `DCO` and `StepSecurity Required Checks`; `.trunk/trunk.yaml` requires `Build / Merge Queue` and
  `Unit Tests / Merge Queue`. Renaming a workflow or its file is safe; renaming one of those jobs or a
  `custom-job-label` blocks every PR until the ruleset is updated.
- **Releases.** `100-user-deploy-release-artifact.yaml` runs semantic-release (`.releaserc`), which writes
  `internal/version/VERSION` and runs `task hash`, `task sign` (GPG), `task sbom` (syft) and `task sign:sigstore`
  (keyless cosign); the workflow then attests the binaries (`actions/attest-build-provenance`, and `actions/attest`
  with `sbom-path`), builds and pushes the image with BuildKit SBOM and provenance, signs it by digest with cosign, and
  attests it. It needs `id-token: write` and `attestations: write` for the keyless signing, and
  `artifact-metadata: write` for the image's Linked Artifacts storage record. Secrets: `GH_ACCESS_TOKEN`,
  `GPG_KEY_CONTENTS`, `GPG_KEY_PASSPHRASE`. The agent never dispatches it (`gh workflow run` is denied).
- **No CodeQL.** Static analysis comes from the Wiz scanners (SAST, IaC, secrets, vulnerabilities) that run on every
  pull request.
- **CODEOWNERS.** `/.github/` needs `@hashgraph/release-engineering` and `@hashgraph/release-engineering-managers`;
  `/.github/workflows/` also `@hashgraph/platform-ci`.
