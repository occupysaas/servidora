# Q2: Requests and their tasks

Issue: [#21](https://github.com/occupysaas/servidora/issues/21)

- **Area:** Requests
- **Size:** Large
- **Needs:** [Q1](q1-catalog.md), [T2](t2-extend-tables.md)
- **For 0.1.0:** yes
- **Unblocks:** [Q3](q3-approvals.md), [X1](x1-compatible-more.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- A request with one or more items, each with tasks in order.

## Out of scope

- Purchasing.

## Code areas

- `internal/requests`

## Decisions needed

- When a request counts as done.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-q2-requests-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-q2-requests.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `q2-requests`. The pull request says `Closes #21`.
