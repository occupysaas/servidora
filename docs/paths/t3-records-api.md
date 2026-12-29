# T3: Records API, compatible with the Table API

Issue: [#7](https://github.com/occupysaas/servidora/issues/7)

- **Area:** Table engine
- **Size:** Large
- **Needs:** [T1](t1-tables-fields.md)
- **For 0.1.0:** yes
- **Unblocks:** [T4](t4-roles-rules.md), [T5](t5-history.md), [T6](t6-forms-lists.md), [T7](t7-save-rules.md), [X1](x1-compatible-more.md), [X2](x2-import-files.md), [X3](x3-client-checks.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Create, read, edit, delete and list records of any table, on the paths and with the parameters that programs written for ServiceNow's Table API use.
- Filters, sorting, paging and following references.
- Our own OpenAPI file, with the source of each operation.

## Out of scope

- Other ServiceNow APIs (X1).

## Code areas

- `internal/records`
- `api/`

## Decisions needed

- Which filter operators are in 0.1.0.
- Record ids that fit both programs and imported data.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-t3-records-api-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-t3-records-api.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `t3-records-api`. The pull request says `Closes #7`.
