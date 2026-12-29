# T2: Tables that extend others

Issue: [#6](https://github.com/occupysaas/servidora/issues/6)

- **Area:** Table engine
- **Size:** Large
- **Needs:** [T1](t1-tables-fields.md)
- **For 0.1.0:** yes
- **Unblocks:** [S1](s1-incidents.md), [Q2](q2-requests.md), [H3](h3-cmdb.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- A base task table with number, state, assignment, priority and dates.
- Tables that extend it, and queries across all of them.

## Out of scope

- Changing a table's parent later.

## Code areas

- `internal/tables`

## Decisions needed

- How a list of all tasks stays fast.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t2-extend-tables-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t2-extend-tables.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t2-extend-tables`. The pull request says `Closes #6`.
