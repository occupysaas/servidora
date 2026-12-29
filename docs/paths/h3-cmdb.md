# H3: Configuration items

Issue: [#27](https://github.com/occupysaas/servidora/issues/27)

- **Area:** After 0.1.0
- **Size:** Large
- **Needs:** [T2](t2-extend-tables.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Items, classes and relationships, with a map of what depends on what.
- Import from a file, matching existing items.

## Out of scope

- Finding devices on the network.

## Code areas

- `internal/cmdb`

## Decisions needed

- The first classes.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-h3-cmdb-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-h3-cmdb.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `h3-cmdb`. The pull request says `Closes #27`.
