# H1: Changes

Issue: [#25](https://github.com/occupysaas/servidora/issues/25)

- **Area:** After 0.1.0
- **Size:** Large
- **Needs:** [Q3](q3-approvals.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Normal, standard and emergency changes, with risk, plan, approval and calendar.

## Out of scope

- Automatic risk scores.

## Code areas

- `seed/change`
- `web/src/changes`

## Decisions needed

- How clashes are found.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-h1-changes-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-h1-changes.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `h1-changes`. The pull request says `Closes #25`.
