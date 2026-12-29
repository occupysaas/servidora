# X1: More compatible APIs

Issue: [#30](https://github.com/occupysaas/servidora/issues/30)

- **Area:** Moving from ServiceNow
- **Size:** Large
- **Needs:** [T3](t3-records-api.md), [S5](s5-comments-files.md), [Q2](q2-requests.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Files, totals, import tables and the service catalog, ranked by what customers' programs call.

## Out of scope

- Scripts and plugins.

## Code areas

- `internal/compat`

## Decisions needed

- The order, from the interviews (F2).

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-x1-compatible-more-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-x1-compatible-more.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `x1-compatible-more`. The pull request says `Closes #30`.
