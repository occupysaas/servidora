# S7: Work queue

Issue: [#19](https://github.com/occupysaas/servidora/issues/19)

- **Area:** Service desk
- **Size:** Medium
- **Needs:** [S2](s2-groups-assignment.md)
- **For 0.1.0:** yes
- **Unblocks:** [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- One page for staff: mine, my group's and overdue, with quick actions.

## Out of scope

- Chat.

## Code areas

- `web/src/queue`

## Decisions needed

- The default order.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s7-work-queue-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s7-work-queue.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s7-work-queue`. The pull request says `Closes #19`.
