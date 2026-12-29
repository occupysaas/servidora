# T5: Record history

Issue: [#9](https://github.com/occupysaas/servidora/issues/9)

- **Area:** Table engine
- **Size:** Medium
- **Needs:** [T3](t3-records-api.md)
- **For 0.1.0:** yes
- **Unblocks:** [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Who changed which field, when, from what to what.
- An administration log for tables, roles and rules.

## Out of scope

- Undo.

## Code areas

- `internal/history`

## Decisions needed

- How long it is kept.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t5-history-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t5-history.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t5-history`. The pull request says `Closes #9`.
