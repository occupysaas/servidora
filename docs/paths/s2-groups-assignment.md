# S2: Groups and assignment

Issue: [#14](https://github.com/occupysaas/servidora/issues/14)

- **Area:** Service desk
- **Size:** Medium
- **Needs:** [S1](s1-incidents.md)
- **For 0.1.0:** yes
- **Unblocks:** [S7](s7-work-queue.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Assignment groups, and rules that pick one.

## Out of scope

- Schedules for on-call.

## Code areas

- `internal/assignment`

## Decisions needed

- Whether SalesCompel's assignment rules fit.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s2-groups-assignment-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s2-groups-assignment.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s2-groups-assignment`. The pull request says `Closes #14`.
