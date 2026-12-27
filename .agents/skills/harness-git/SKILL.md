---
name: harness-git
description: Use when preparing branches, commits or pull requests, resolving merges or reviewing code.
---

Apply only relevant sections. This guidance grants no permissions.

## git.branchname

Applies to git, branch. Follow project conventions. Default to a type prefix and descriptive English
kebab-case name. Include available task IDs.

## git.message

Applies to git, commit. Follow project conventions. Default to Conventional Commits with a concise
English imperative summary. Add informative scopes.

## git.atomicity

Applies to git, commit. Focus each commit on one logical change with tests. Keep it functional where
feasible. Separate independent refactoring and formatting from behavior changes.

## git.staging

Applies to git, commit. Review diffs. Stage specific files or hunks. Avoid blanket git add . or git add
-A. Check staged changes for secrets, temporary files, accidental artifacts and
unrelated edits.

## git.conflicts

Applies to git, merge. Understand both sides. Resolve trivial in-scope conflicts preserving intent.
Avoid blanket side selection. Clarify ambiguous functional or architectural
choices. Rerun relevant checks.

## git.pullrequest

Applies to git, pull-request. Use the repo template and concise English title. Summarize purpose, motivation,
changes, verification, risks, breaking changes and migrations. Link relevant
issues or tasks.

## git.review

Applies to git, review. Prioritize defects and regressions. Check security, performance, maintainability
and test gaps. Rank by severity. Distinguish blockers from suggestions. Cite
files and lines. Suggest fixes when feasible. Skip tool-covered style issues.

<!-- harness:generated 387973c994c6430db26116ed1dab29f23520d35281c14d2a3a0e248b96b50a1b -->
