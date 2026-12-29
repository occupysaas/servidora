# T7: Rules when a record is saved

Issue: [#11](https://github.com/occupysaas/servidora/issues/11)

- **Area:** Table engine
- **Size:** Medium
- **Needs:** [T3](t3-records-api.md)
- **For 0.1.0:** no
- **Unblocks:** [W1](w1-flows.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Required fields, default values, and set-a-field rules with conditions.

## Out of scope

- Scripting.
- Multi-step flows (W1).

## Code areas

- `internal/rules`

## Decisions needed

- Whether SalesCompel's formula engine fits.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t7-save-rules-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t7-save-rules.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t7-save-rules`. The pull request says `Closes #11`.
