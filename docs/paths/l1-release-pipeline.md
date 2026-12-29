# L1: Releases, upgrade and backup

Issue: [#33](https://github.com/occupysaas/servidora/issues/33)

- **Area:** Release
- **Size:** Medium
- **Needs:** [F4](f4-skeleton.md)
- **For 0.1.0:** yes
- **Unblocks:** [L3](l3-first-release.md)

## Scope

If this seems to need more, raise it on the issue rather than widening the item.

- Signed images and binaries. CI upgrades from each earlier release and restores a backup.
- Upgrade a server that has its own tables and fields.

## Out of scope

- Hosting.

## Code areas

- `.github/workflows`

## Decisions needed

- Version numbers for previews.

## How to start

1. Claim the issue (see [Claiming](README.md#claiming)).
2. Spec: run `superpowers:brainstorming` and settle the decisions above in `docs/superpowers/specs/YYYY-MM-DD-l1-release-pipeline-design.md`.
3. Plan: run `superpowers:writing-plans` on the approved spec and save `docs/superpowers/plans/YYYY-MM-DD-l1-release-pipeline.md`.
4. Build it as [Working with agents](../agents.md) describes.
5. Branch: `l1-release-pipeline`. The pull request says `Closes #33`.
