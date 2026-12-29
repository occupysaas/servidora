# P1: Reports and a dashboard

Issue: [#24](https://github.com/occupysaas/servidora/issues/24)

- **Area:** Reports
- **Size:** Medium
- **Needs:** [S3](s3-slas.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Open work, age, volume and targets met, from any table.

## Out of scope

- Scheduled reports.

## Code areas

- `internal/reports`
- `web/src/reports`

## Decisions needed

- Whether SalesCompel's reports fit.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-p1-reports-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-p1-reports.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `p1-reports`. The pull request says `Closes #24`.
