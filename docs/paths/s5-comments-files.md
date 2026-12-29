# S5: Comments, work notes and files

Issue: [#17](https://github.com/occupysaas/servidora/issues/17)

- **Area:** Service desk
- **Size:** Medium
- **Needs:** [S1](s1-incidents.md)
- **For 0.1.0:** yes
- **Unblocks:** [S4](s4-email.md), [Q4](q4-portal.md), [X1](x1-compatible-more.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Comments that the requester sees, notes that only staff see, and files.
- Tests that a note never reaches a requester.

## Out of scope

- Rich text beyond Gidora's.

## Code areas

- `internal/journal`
- `web/src/records`

## Decisions needed

- How notes look different enough from comments.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s5-comments-files-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s5-comments-files.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s5-comments-files`. The pull request says `Closes #17`.
