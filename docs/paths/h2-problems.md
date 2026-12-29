# H2: Problems

Issue: [#26](https://github.com/occupysaas/servidora/issues/26)

- **Area:** After 0.1.0
- **Size:** Medium
- **Needs:** [S1](s1-incidents.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Problems with linked incidents, a workaround and a known-error list.

## Out of scope

- Trend detection.

## Code areas

- `seed/problem`

## Decisions needed

- What reaches incidents when a problem is solved.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-h2-problems-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-h2-problems.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `h2-problems`. The pull request says `Closes #26`.
