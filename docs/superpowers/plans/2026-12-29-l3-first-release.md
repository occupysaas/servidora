# Plan: L3, the first release

Spec: [2026-12-29-l3-first-release-design.md](../specs/2026-12-29-l3-first-release-design.md)
Issue: #35

- [x] `cmd/release check`: the version from the tag, the branch, the changelog and the
      tags of the image, with tests.
- [x] `release.yml`: branch `release`, dry run, two builds compared, SBOM, approval.
- [x] `RELEASING.md`, `CHANGELOG.md` with 0.1.0-rc.1, supported versions in
      `SECURITY.md`.
- [x] `docs/quickstart.md`, README, pictures in both themes in `docs/pics`.
- [x] Settings on GitHub: environment, rulesets, private vulnerability reporting
      (maintainer).
- [ ] Dry run, then tag and release 0.1.0-rc.1 (maintainer approves).
- [ ] Add 0.1.0-rc.1 to `scripts/upgrade-from.txt`.
- [ ] 0.1.0, after F2 (maintainer).
- [ ] Entry on the website.
