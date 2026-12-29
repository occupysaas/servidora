# Q3: Approvals

Issue: [#22](https://github.com/occupysaas/servidora/issues/22)

- **Area:** Requests
- **Size:** Large
- **Needs:** [Q2](q2-requests.md)
- **For 0.1.0:** yes
- **Unblocks:** [H1](h1-changes.md), [W1](w1-flows.md), [L2](l2-security-review.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Approve or refuse as a person or group, in the app or from email.
- Links in email expire and work once.

## Out of scope

- Voting rules beyond any or all.

## Code areas

- `internal/approvals`

## Decisions needed

- Who approves when the manager is unknown or away.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-q3-approvals-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-q3-approvals.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `q3-approvals`. The pull request says `Closes #22`.
