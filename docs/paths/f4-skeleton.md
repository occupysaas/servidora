# F4: Server and app skeleton

Issue: [#4](https://github.com/occupysaas/servidora/issues/4)

- **Area:** Foundation
- **Size:** Large
- **Needs:** [F3](f3-engine-study.md)
- **For 0.1.0:** yes
- **Unblocks:** [T1](t1-tables-fields.md), [L1](l1-release-pipeline.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Server, store, accounts, single sign-on, email, app shell and CI from the sibling project that F3 picks, at one recorded commit.
- Start, sign in and see an empty app.

## Out of scope

- Product features.

## Code areas

- `cmd/servidora`
- `internal/`
- `web/`
- `.github/workflows/`

## Decisions needed

- Which app shell: Gidora's or SalesCompel's.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-f4-skeleton-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-f4-skeleton.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `f4-skeleton`. The pull request says `Closes #4`.
