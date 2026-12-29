# Q4: Self-service portal

Issue: [#23](https://github.com/occupysaas/servidora/issues/23)

- **Area:** Requests
- **Size:** Large
- **Needs:** [Q1](q1-catalog.md), [S5](s5-comments-files.md)
- **For 0.1.0:** yes
- **Unblocks:** [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Report a problem, request something, follow progress and find articles, on a phone too.

## Out of scope

- Own branding beyond name, logo and colour.

## Code areas

- `web/src/portal`

## Decisions needed

- What works without an account.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-q4-portal-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-q4-portal.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `q4-portal`. The pull request says `Closes #23`.
