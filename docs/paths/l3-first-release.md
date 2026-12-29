# L3: Release 0.1.0

Issue: [#35](https://github.com/occupysaas/servidora/issues/35)

- **Area:** Release
- **Size:** Small
- **Needs:** [F2](f2-interviews.md), [S3](s3-slas.md), [S7](s7-work-queue.md), [T5](t5-history.md), [L1](l1-release-pipeline.md), [L2](l2-security-review.md)
- **For 0.1.0:** yes
- **Notes:** maintainer-only

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Release notes, quickstart, known gaps and the website entry.

## Out of scope

- More compatible APIs (X1).

## Code areas

- `docs/`
- CHANGELOG.md

## Decisions needed

- Which interviewee tries it first.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l3-first-release-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l3-first-release.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l3-first-release`. The pull request says `Closes #35`.
