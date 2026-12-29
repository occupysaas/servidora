# L1: Releases, upgrade and backup

Status: ready for review (2026-12-28).

## Goal

Give Servidora a repeatable, signed release pipeline and an automated upgrade and
backup verification suite in CI — including upgrading a server that has its own
custom tables, extended tables, fields, access rules and records.

## Provenance

Adapted cleanly from [occupysaas/gidora](https://github.com/occupysaas/gidora)
commit `013e2104d0b01e05f825035991cab9170701d41a` (Apache-2.0, listed as a
permitted source in `CLEAN_ROOM.md`).

## Decisions

### Version numbers for previews

Use Semantic Versioning pre-release tags with `-rc.N` suffixes:

- Stable release: `v0.1.0`, `v0.2.0`, `v0.2.1`
- Preview / release candidate: `v0.1.0-rc.1`, `v0.2.0-rc.1`

Any tag containing a hyphen (`-`) is automatically marked as a GitHub
pre-release (`--prerelease`). Container images are pushed only under exact
version tags (`ghcr.io/occupysaas/servidora:<version>`) — never `latest` — so
previews cannot silently replace a stable installation.

### Signing and provenance

Use GitHub's Sigstore-backed build provenance attestations
(`actions/attest-build-provenance`) for both:

1. All six cross-compiled release archives (`servidora_<version>_<os>_<arch>.tar.gz`)
2. The multi-architecture OCI image manifest (`linux/amd64`, `linux/arm64`)
   pushed to `ghcr.io/occupysaas/servidora`

Every release also publishes `SHA256SUMS` verified before upload.

### Release approval gate

Pushing a `v*.*.*` tag verifies that the commit is an ancestor of `origin/main`
and has a matching `## <version>` section in `CHANGELOG.md`, runs the full `ci`
and `security` workflows, builds the deterministic release archives, and pauses
at the `production` GitHub environment for maintainer approval before anything
is pushed to GHCR or GitHub Releases.

### Upgrade and backup verification

`cmd/release` (`go run ./cmd/release smoke-upgrade -from all`) tests the full
lifecycle with Docker Compose:

1. Starts a base version — either a previously released version (e.g. `0.1.0`
   listed in `scripts/upgrade-from.txt`) or `self` (current commit, ensuring
   backup/restore and custom-schema continuity run on every PR even before
   `v0.1.0` ships).
2. Populates accounts (admin and standard user), an API token, a custom
   standalone table (`x_asset`), a custom table extending `task` (`x_request`
   with `numberPrefix: "REQ"`), custom fields (`text`, `number`, `choice`,
   `reference`), access rules, and records across those tables.
3. Captures a JSON snapshot (`before`) across `/api/servidora/1/tables`,
   `/api/servidora/1/tables/x_request`, `/api/now/table/x_asset`,
   `/api/now/table/x_request`, and `/api/now/table/task`.
4. Takes a PostgreSQL custom-format backup (`pg_dump -U servidora -Fc servidora`).
5. Stops the base container, builds and starts the candidate image against the
   existing database volume, and verifies:
   - Every snapshot endpoint returns identical data after the upgrade.
   - Sessions and API tokens created before the upgrade still authenticate.
   - New records can be created in both custom and extended tables with
     unbroken auto-numbering.
   - `pg_restore -U servidora --exit-on-error` restores the pre-upgrade dump
     into a fresh database (`copy`) with matching row counts on both built-in
     and custom tables.

## Checks

- `ci.yml` runs `upgrade` in parallel with `image`, and `gate` requires it.
- `cmd/release/main_test.go` unit-tests SemVer/preview tag validation,
  `CHANGELOG.md` release-note rendering and link rewriting, deterministic
  tar.gz archive generation, and `scripts/upgrade-from.txt` parsing.
- `.github/workflows/release.yml` pins every action by commit SHA, declares
  minimal per-job permissions, and avoids shell injection so `zizmor` in
  `security.yml` passes cleanly.
