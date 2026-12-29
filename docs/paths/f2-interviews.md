# F2: Talk to the people asking for it

Issue: [#2](https://github.com/occupysaas/servidora/issues/2)

- **Area:** Foundation
- **Size:** Small
- **Needs:** nothing
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Three to five talks: modules used every week, number of people working tickets, scripts and tables that must move.
- Notes without names or customer data.

## Out of scope

- Sales.

## Code areas

- `docs/research`

## Decisions needed

- What 0.1.0 must have for the first of them to try it.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f2-interviews-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f2-interviews.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f2-interviews`. The pull request says `Closes #2`.
