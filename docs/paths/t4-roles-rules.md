# T4: Roles and access rules

Issue: [#8](https://github.com/occupysaas/servidora/issues/8)

- **Area:** Table engine
- **Size:** Large
- **Needs:** [T3](t3-records-api.md)
- **For 0.1.0:** yes
- **Unblocks:** [T8](t8-table-admin.md), [S1](s1-incidents.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Roles, groups, and rules for tables, rows and fields.
- The same check for the API, lists, search, reports and email.
- Tests with someone who isn't allowed, for every read path.

## Out of scope

- Scripts in rules.

## Code areas

- `internal/access`

## Decisions needed

- What happens when no rule matches. The safe default is no access.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t4-roles-rules-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t4-roles-rules.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t4-roles-rules`. The pull request says `Closes #8`.
