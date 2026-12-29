# S3: Service level targets

Issue: [#15](https://github.com/occupysaas/servidora/issues/15)

- **Area:** Service desk
- **Size:** Large
- **Needs:** [S1](s1-incidents.md)
- **For 0.1.0:** yes
- **Unblocks:** [P1](p1-reports.md), [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Response and resolution targets with business hours, holidays, pause and warning.
- Correct across time zones and clock changes, tested with a set clock.

## Out of scope

- Contracts.

## Code areas

- `internal/sla`

## Decisions needed

- What happens to a running target when its definition changes.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s3-slas-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s3-slas.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s3-slas`. The pull request says `Closes #15`.
