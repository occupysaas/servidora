# S6: Sophidora articles

Issue: [#18](https://github.com/occupysaas/servidora/issues/18)

- **Area:** Service desk
- **Size:** Medium
- **Needs:** [S1](s1-incidents.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Suggest and link Sophidora pages on an incident. Start an article from a resolved one.

## Out of scope

- Its own knowledge base.

## Code areas

- `internal/sophidora`

## Decisions needed

- What works when Sophidora isn't installed.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s6-knowledge-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s6-knowledge.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s6-knowledge`. The pull request says `Closes #18`.
