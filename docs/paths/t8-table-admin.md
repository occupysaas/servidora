# T8: Pages to manage tables, forms and roles

Issue: [#12](https://github.com/occupysaas/servidora/issues/12)

- **Area:** Table engine
- **Size:** Large
- **Needs:** [T4](t4-roles-rules.md), [T6](t6-forms-lists.md)
- **For 0.1.0:** yes
- **Unblocks:** [Q1](q1-catalog.md), [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Create tables and fields, arrange forms, and give access without code.

## Out of scope

- Moving changes between servers.

## Code areas

- `web/src/admin`

## Decisions needed

- How to undo a mistake.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t8-table-admin-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t8-table-admin.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t8-table-admin`. The pull request says `Closes #12`.
