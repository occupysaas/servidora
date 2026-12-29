# Plan: L1 — Releases, upgrade and backup

Spec: [2026-12-28-l1-release-pipeline-design.md](../specs/2026-12-28-l1-release-pipeline-design.md)
Issue: #33

## Tasks

- [x] Add `CHANGELOG.md`, `RELEASING.md`, and `.github/release-docker.md` documenting preview versions (`vX.Y.Z-rc.N`), release approval, upgrade, and backup verification.
- [x] Add `cmd/release` (`check-tag`, `notes`, `archives`, `smoke-upgrade`) plus unit tests (`cmd/release/main_test.go`) for reproducible 6-platform archives, `CHANGELOG.md` release notes, and custom-table upgrade/backup verification.
- [x] Add `scripts/upgrade-from.txt` to list released versions verified by CI on every pull request.
- [x] Add `workflow_call` to `.github/workflows/ci.yml` and `.github/workflows/security.yml`, wire the `upgrade` job into `ci.yml` and `gate`, and add `.github/workflows/release.yml` with `production` approval and `actions/attest-build-provenance`.
- [x] Document Upgrade and Restore procedures in `README.md`.
- [x] Validate shell scripts (`bash -n`), YAML structure, and DCO sign-off (`scripts/check-dco.sh`), then push branch `l1-release-pipeline` and verify CI.
