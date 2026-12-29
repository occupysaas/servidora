# Q1: Service catalog and request forms

Issue: [#20](https://github.com/occupysaas/servidora/issues/20)

- **Area:** Requests
- **Size:** Large
- **Needs:** [T8](t8-table-admin.md)
- **For 0.1.0:** yes
- **Unblocks:** [Q2](q2-requests.md), [Q4](q4-portal.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Items in categories, each with its own form, for the people who may see it.

## Out of scope

- Prices and stock.

## Code areas

- `internal/catalog`
- `web/src/catalog`

## Decisions needed

- Which kinds of questions a form can have.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-q1-catalog-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-q1-catalog.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `q1-catalog`. The pull request says `Closes #20`.
