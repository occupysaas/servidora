# S1: Incidents

Issue: [#13](https://github.com/occupysaas/servidora/issues/13)

- **Area:** Service desk
- **Size:** Medium
- **Needs:** [T2](t2-extend-tables.md), [T4](t4-roles-rules.md), [T6](t6-forms-lists.md)
- **For 0.1.0:** yes
- **Unblocks:** [S2](s2-groups-assignment.md), [S3](s3-slas.md), [S4](s4-email.md), [S5](s5-comments-files.md), [S6](s6-knowledge.md), [H2](h2-problems.md), [G1](g1-gidora-bugs.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Incident as a table on the engine, with states, impact, urgency and priority.
- No code path that only incidents use.

## Out of scope

- Major incidents.

## Code areas

- `seed/incident`

## Decisions needed

- The states and the priority table.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s1-incidents-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s1-incidents.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s1-incidents`. The pull request says `Closes #13`.
