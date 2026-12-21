# Conventions

Repository-wide conventions. Area rules load with the files they cover (`.claude/rules/<area>.md`, by their `paths:`);
`docs/ARCHITECTURE.md` describes the design in depth.

- **Open source, Apache 2.0.** `LICENSE` is Apache-2.0 and the repository is public (`hashgraph/solo-cheetah`). Source
  files carry no license header today. If one is ever added, it is `SPDX-License-Identifier: Apache-2.0` in the file
  type's comment syntax; never a proprietary or confidential header copied from another repository.
- **Nothing sensitive reaches a log line, error or metric.** Storage access keys, secret keys and blob URLs with
  credentials never appear in output or in committed config. Example configs refer to environment variables
  (`S3_ACCESS_KEY`, `GCS_SECRET_KEY`, `BLOB_URL`), resolved at runtime by `overrideWithEnv()`; the MinIO defaults in
  `Taskfile.yaml` (`solo-cheetah` / `changeme`) are for local development only.
- **Configuration is camelCase YAML** (`batchSize`, `maxProcessors`, `stopOnError`), and a scanner `pattern` is a file
  extension (`.rcd_sig`), never a glob. Rule `configuration` has the details.
- **One concern per pull request.** Keep each PR small enough to review in one sitting, tests included; split larger
  work into a stack (skill `gh-stack-workflow`).
- **`go.mod` / `go.sum` changes are explained.** The PR template asks that every dependency change be explained to and
  approved by a repository manager. Don't add a dependency without a reason; prefer the standard library. The
  vendored code is committed with it (`task vendor`), so reviewers can read exactly what changes.
- **American English in prose.** Documentation, comments, commit messages, and PR and issue text use American
  spellings: `behavior`, `color`, `license`, `-ize`. Identifiers and external names are exempt.
- **GitHub Actions.** Every external action is pinned by full SHA with a `# vX.Y.Z` trailing comment, preferring the
  `step-security/*` fork; Dependabot keeps the SHAs fresh. Workflow boilerplate: `defaults.run.shell: bash`, explicit
  least-privilege `permissions:`, `concurrency:` on triggered workflows, `runs-on: solo-linux-medium`, and
  `step-security/harden-runner` as the first step of every job. File names and `name:` follow
  `.github/workflows/docs/naming-standards.md` (`NNN-<kind>-<name>.yaml`). Rule `github-actions` has the details.
- **Conventional commits, everywhere.** Commit subjects and PR titles match Conventional Commits
  (`type(scope): short description`), checked on PR titles by `Title Check` in `200-flow-pull-request-formatting.yaml`.
  PRs are squash-merged, so the title becomes the commit subject. semantic-release (`.releaserc`, the
  `conventionalcommits` preset) reads it: `feat` bumps the minor version; `fix` and `perf` the patch; a breaking change
  (`feat(storage)!: ...`) is configured to bump only the minor while the project is pre-1.0; `docs`, `refactor`,
  `test`, `build`, `ci`, `style` and `chore` release nothing. Subjects are imperative, at most 72 characters, with no
  trailing period.
- **Every PR has a backing issue.** The PR template's "Related Issues" carries `Closes #N`. If no issue exists, create
  one first (when the user asks), describing the problem in its own terms.
- **Branch naming.** `<issue_number>-<short-description>` in kebab-case, from a freshly pulled `main`. Release
  branches are `release/X.Y`; `alpha/*`, `beta/*`, `rc/*` and `ci/*` cut prereleases (`.releaserc`).
- **Stacked PRs are real `gh stack` stacks**, not hand-set `--base` branches. Skill `gh-stack-workflow`.
- **Sign every commit, two ways.** Commits are (1) GPG-signed (`git commit -S`) and (2) carry a DCO `Signed-off-by:`
  trailer (`git commit -s`, or the per-clone hook from skill `commit-signing`). `main` requires the `DCO` check. Never
  bypass either with `--no-gpg-sign` or `--no-verify`; `.claude/settings.json` denies both.
- **Fix forward.** `git commit --amend`, force pushes and `git reset --hard` are denied for the agent: add a commit, or
  ask the user. Address review feedback in additional commits; the squash merge folds them together.
- **Never attribute work to the agent.** No "Generated with Claude Code", no `Co-Authored-By: Claude`, no similar
  marker, anywhere in the repository or its history.
- **Never add to a central list in the agent setup.** A skill (`.claude/skills/<name>/SKILL.md`) or rule
  (`.claude/rules/<area>.md`) is its own file, found from its frontmatter: don't list it in `CLAUDE.md` (`AGENT.md` is a symlink to it).
  Shared lists (`.claude/settings.json` permissions, `.github/workflows/docs/workflow-manifest.md`) take one entry per
  line or row; add yours without reordering its neighbors.
- **Working docs never merge.** Plans, specs, brainstorms and review notes go in `docs/wip/YYYY-MM-DD-<topic>-{design,plan}.md`
  on the branch; before the PR is ready, skill `docs-capture` moves what they decided into the permanent docs and
  deletes them.
- **Security issues are reported privately**, to the maintainers, never in a public issue or pull request.
