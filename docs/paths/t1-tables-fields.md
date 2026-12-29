# T1: Tables and fields

Issue: [#5](https://github.com/occupysaas/servidora/issues/5)

- **Area:** Table engine
- **Size:** Large
- **Needs:** [F4](f4-skeleton.md)
- **For 0.1.0:** yes
- **Unblocks:** [T2](t2-extend-tables.md), [T3](t3-records-api.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Define tables and fields as data: text, number, date, yes or no, choice, reference and journal.
- Add and change them while the server runs.

## Out of scope

- Extending tables (T2).

## Code areas

- `internal/tables`

## Decisions needed

- Limits on names, fields and tables.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t1-tables-fields-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t1-tables-fields.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t1-tables-fields`. The pull request says `Closes #5`.
