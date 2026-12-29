# W1: Flow builder

Issue: [#28](https://github.com/occupysaas/servidora/issues/28)

- **Area:** After 0.1.0
- **Size:** Large
- **Needs:** [Q3](q3-approvals.md), [T7](t7-save-rules.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Steps, conditions, waits, approvals and tasks, built in the app.

## Out of scope

- Scripting.

## Code areas

- `internal/flows`

## Decisions needed

- Whether SalesCompel's flow engine fits.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-w1-flows-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-w1-flows.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `w1-flows`. The pull request says `Closes #28`.
