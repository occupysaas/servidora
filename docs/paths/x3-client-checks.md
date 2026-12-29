# X3: Checks with unmodified programs

Issue: [#32](https://github.com/occupysaas/servidora/issues/32)

- **Area:** Moving from ServiceNow
- **Size:** Medium
- **Needs:** [T3](t3-records-api.md)
- **For 0.1.0:** no

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Run open-source clients, unmodified, in CI.

## Out of scope

- Paid connectors.

## Code areas

- `compat/clients`

## Decisions needed

- Which clients, after checking their licences.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-x3-client-checks-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-x3-client-checks.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `x3-client-checks`. The pull request says `Closes #32`.
