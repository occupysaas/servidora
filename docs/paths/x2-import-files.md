# X2: Import from exported files

Issue: [#31](https://github.com/occupysaas/servidora/issues/31)

- **Area:** Moving from ServiceNow
- **Size:** Large
- **Needs:** [T3](t3-records-api.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Import a customer's own exported files into any table: match columns, preview, run and report.
- Run again without duplicates.

## Out of scope

- Connecting to a ServiceNow site.

## Code areas

- `internal/imports`
- `web/src/imports`

## Decisions needed

- How references between files are matched.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-x2-import-files-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-x2-import-files.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `x2-import-files`. The pull request says `Closes #31`.
