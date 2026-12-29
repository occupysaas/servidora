# L3: The first release

Status: the maintainer asked for a preview, 0.1.0-rc.1, and for a release process like
that of the other projects (2026-12-29).

## Goal

Everything for a first preview is in place, so that the maintainer only has to push a
tag and a branch, and approve. The stable 0.1.0 comes later. It still needs the
interviews (F2), and the decision which of those people tries it first.

## Where it comes from

SalesCompel (commit `122bceb2f9e7044296eb687ac7f4356a0e3017af`), signxline
(`5b63d44037f0028136704b47b69eba761758e6c1`) and zeroauthy
(`f1891caa9ebb1789fbf0c317047ed289887e07cd`), all Apache-2.0. The maintainer named them
as the models. The archives, the notes and the test of upgrades stay as L1 made them,
after Gidora.

## Decisions

- **The branch `release` starts a release, not the tag.** A tagged commit is released, one
  without a tag is a dry run. So the whole process can be tried without publishing.
- **Patches of older versions come from `release-0.1`.** With `release/0.1`, Git
  couldn't have a branch called `release` too.
- **Archives are built twice,** on two computers, and must be the same.
- **The image is built before anyone approves,** without the right to publish. It is
  built again to be published, with a list of its contents (SBOM).
- **Previews never move `latest`.** Stable versions also get a tag without the patch.
- **The changelog follows Keep a Changelog,** with headings such as `## [0.1.0]`.
- **Nothing is released unless someone has to approve it.** GitHub makes a missing
  environment by itself, without a reviewer, so the workflow looks first.

## What people read

The README says what Servidora is, with a picture that follows the reader's theme. Its
data is invented. A quickstart leads to the first incident, agent and API token. The
known gaps are linked from the README and the notes.

## Not part of it

- The settings on GitHub. RELEASING.md lists them, and the maintainer makes them.
- The entry on the website, which is in another repository.
