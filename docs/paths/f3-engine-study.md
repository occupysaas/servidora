# F3: Table engine study

Issue: [#3](https://github.com/occupysaas/servidora/issues/3)

- **Area:** Foundation
- **Size:** Large
- **Needs:** [F1](f1-source-policy.md)
- **For 0.1.0:** yes
- **Unblocks:** [F4](f4-skeleton.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Try SalesCompel's `metadata`, `records` and `policy` packages as the starting engine.
- Prove one table can extend another, with shared fields and separate ones.
- Measure adding a field to a table with a million rows.
- Decide: start from SalesCompel, or write new.

## Out of scope

- A finished engine.

## Code areas

- `spikes/engine`
- `docs/compat/decisions.md`

## Decisions needed

- How an extended table is stored.
- What of Salesforce's model must not come along, such as record ids and SOQL.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f3-engine-study-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f3-engine-study.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f3-engine-study`. The pull request says `Closes #3`.
