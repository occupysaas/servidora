# S4: Email in and out

Issue: [#16](https://github.com/occupysaas/servidora/issues/16)

- **Area:** Service desk
- **Size:** Large
- **Needs:** [S1](s1-incidents.md), [S5](s5-comments-files.md)
- **For 0.1.0:** yes
- **Unblocks:** [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- New email makes an incident, and replies add comments.
- Never answer automatic email, so that no loop starts.
- Notifications with templates.

## Out of scope

- Chat.

## Code areas

- `internal/mail`
- `internal/inbound`

## Decisions needed

- How a sender is matched to a person, and what an unknown sender may do.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-s4-email-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-s4-email.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `s4-email`. The pull request says `Closes #16`.
