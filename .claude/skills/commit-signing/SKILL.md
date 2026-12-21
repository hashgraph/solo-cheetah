---
name: commit-signing
description: Use when setting up a new clone or worktree for committing, when a commit fails to sign, when a pull request's DCO or signature check fails, or when `git log --pretty='%h %G?'` shows a commit that isn't `G`. Offers the user the per-clone DCO prepare-commit-msg hook and the GPG signing set-up, and fixes commits that are missing either.
---

# Commit signing: GPG and DCO

Every commit is GPG-signed **and** carries a DCO `Signed-off-by:` trailer (`.claude/conventions.md`, "Sign every
commit, two ways"). `main` requires the `DCO` check, and a pull request is squash-merged, so its title becomes the
commit subject. Never bypass either with `--no-gpg-sign` or `--no-verify`; `.claude/settings.json` denies both.

## 1. The DCO hook, once per clone

A `prepare-commit-msg` hook appends the sign-off to every ordinary commit. It lives at `.git/hooks/prepare-commit-msg`,
per clone and not tracked: don't commit it and don't set `core.hooksPath`. Check whether it is there:

```bash
test -x .git/hooks/prepare-commit-msg && echo installed
```

If it isn't, **ask the user before installing it.** It is an executable that runs on every commit in this clone and its
worktrees, the user's own included, and it mostly helps the user's commits: yours pass `-s` anyway. Show the user this
script and offer to install it. Write it with exactly this content and `chmod +x` it only after the user says yes. If
they would rather do it themselves, give them the commands to run with `! <command>`:

```bash
#!/bin/bash
# Auto-append DCO Signed-off-by line if not already present.
# Only applies to regular commits (not merges, squashes, or amends with -C).

COMMIT_MSG_FILE="$1"
COMMIT_SOURCE="$2"

case "${COMMIT_SOURCE}" in
  merge|squash|commit) exit 0 ;;
esac

SOB="Signed-off-by: $(git config user.name) <$(git config user.email)>"

if ! grep -qF "${SOB}" "${COMMIT_MSG_FILE}"; then
  echo "" >> "${COMMIT_MSG_FILE}"
  echo "${SOB}" >> "${COMMIT_MSG_FILE}"
fi
```

A linked worktree shares the main clone's `.git/hooks`, so one install covers every worktree. Still pass `-s`
(`git commit -S -s`): the hook skips a sign-off that is already there, and `-s` covers a clone without the hook.

## 2. GPG signing, once per clone (or globally)

Use the key whose identity matches `git config user.email`; GitHub marks the commit unverified otherwise. Check first
with `git config commit.gpgsign` and `git config user.signingkey`. These settings change how the user's own commits are
made, and the user chooses the key: show the commands with the key you would pick, and run them only after the user says
yes (or let them run them with `! <command>`).

```bash
gpg --list-secret-keys --keyid-format long   # find the key for your committer email
git config user.signingkey <KEY-ID>
git config commit.gpgsign true
git config tag.gpgsign true
```

The key must also be on your GitHub account. GitHub's guides:
[generate a key](https://docs.github.com/en/authentication/managing-commit-signature-verification/generating-a-new-gpg-key),
[add it to GitHub](https://docs.github.com/en/authentication/managing-commit-signature-verification/adding-a-gpg-key-to-your-github-account),
[tell git about it](https://docs.github.com/en/authentication/managing-commit-signature-verification/telling-git-about-your-signing-key),
[vigilant mode](https://docs.github.com/en/authentication/managing-commit-signature-verification/displaying-verification-statuses-for-all-of-your-commits).

## 3. Check before you push

```bash
git log --pretty='%h %G? %s' origin/main..HEAD                       # every line G
git log --format='%h %(trailers:key=Signed-off-by,valueonly,separator=%x2C )' origin/main..HEAD
```

`%G?` is `G` for a good signature; `N` means unsigned. Every commit needs a `Signed-off-by:` that matches its author.

## 4. Fixing a commit that is missing one

Amending, force-pushing and `reset --hard` are denied in `.claude/settings.json`, so fix forward or ask the user:

- **The last commit, not yet pushed:** ask the user to run `git commit --amend -S -s --no-edit`, or do it yourself only
  if they say so.
- **Already pushed:** the DCO bot's page on the pull request offers a remediation commit
  (`git commit -S -s --allow-empty` with the `I, <name>, hereby add my Signed-off-by to this commit: <sha>` lines);
  rewriting history needs a force push, which is the user's call.
