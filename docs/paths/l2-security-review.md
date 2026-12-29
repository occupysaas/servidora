# L2: Security review

Issue: [#34](https://github.com/occupysaas/servidora/issues/34)

- **Area:** Release
- **Size:** Medium
- **Needs:** [S4](s4-email.md), [Q3](q3-approvals.md), [Q4](q4-portal.md), [T8](t8-table-admin.md)
- **For 0.1.0:** yes
- **Notes:** maintainer-only
- **Unblocks:** [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Review access on every read path, inbound email, the portal and approval links.

## Out of scope

- Paid audits.

## Code areas

- `docs/reviews`

## Decisions needed

- What must be fixed before 0.1.0.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l2-security-review-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l2-security-review.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l2-security-review`. The pull request says `Closes #34`.
