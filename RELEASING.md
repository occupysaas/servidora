# Releasing Servidora

Only the maintainer releases. Pushing a tagged commit to the branch `release` starts
the workflow [`release`](.github/workflows/release.yml). It tests and builds that
commit, then **waits for the maintainer's approval**. Nothing is public before that.
Pushing a tag alone starts nothing.

## Short method

1. On `main`, move the text below `## [Unreleased]` in `CHANGELOG.md` to a new
   heading such as `## [0.1.0]`, through a pull request. Keep the empty
   `## [Unreleased]` above it.
2. Tag the merged commit, then move `release` to it:

   ```bash
   git switch main && git pull --ff-only
   V=0.1.0
   git tag -a "v$V" -m "Servidora $V"
   git push origin "refs/tags/v$V"
   git push origin "v$V^{commit}:refs/heads/release"
   ```

3. When the run stops at **approve**, choose **Review deployments**, `production`,
   and approve or reject.
4. Add the version to `scripts/upgrade-from.txt` in a pull request, so that CI tests
   upgrading from it.

## Long method

1. **Write the changelog.** The text below the heading becomes the release notes.
   [`.github/release-docker.md`](.github/release-docker.md) is added below it. To see
   both:

   ```bash
   go run ./cmd/release notes -version 0.1.0
   ```

2. **Choose the version.** `0.2.0` has new features, `0.2.1` only fixes. A preview
   ends in `-rc.1`, `-rc.2` and so on.
3. **Push the tag, then the branch,** as above. The workflow refuses a commit that
   isn't on `main`, has several version tags, or has no text in the changelog.
4. **Look at the run.** The summary of the job `version` shows the notes. All tests
   and security checks run on this commit. The archives are built twice on two
   computers and must be the same. The image is built for both architectures. The
   artifact `release-first` has the archives for 7 days.
5. **Approve.** The workflow then publishes the image with a list of its contents
   (SBOM), signs statements about where the image and the archives come from, and
   makes the GitHub release.

   | Version | Tags of the image | On GitHub |
   |---|---|---|
   | Preview, `0.1.0-rc.1` | `0.1.0-rc.1` | Pre-release |
   | Stable, `0.1.0` | `0.1.0`, `0.1`, `latest` | Latest |
   | Patch of an older version | `0.1.1`, `0.1` | Release |

6. **Check what was published:**

   ```bash
   docker run --rm "ghcr.io/occupysaas/servidora:$V" version
   gh attestation verify "oci://ghcr.io/occupysaas/servidora:$V" --repo occupysaas/servidora
   gh release download "v$V" --dir "servidora-$V" && cd "servidora-$V"
   sha256sum --check SHA256SUMS
   gh attestation verify "servidora_${V}_linux_amd64.tar.gz" --repo occupysaas/servidora
   ```

### From a preview to a stable version

Make a new commit on `main` with the heading of the stable version, and tag that one.
A commit can have only one version tag.

### Patches of an older version

When `main` has moved on, make the branch `release-0.1` from the tag `v0.1.0`, add
the fix and its text in the changelog, tag it `v0.1.1`, and push the tag, then the
branch. The branch may leave `main`, and `latest` stays where it is. Bring the fix to
`main` too.

### Dry run

Push a commit of `main` without a version tag:

```bash
git push origin main:refs/heads/release
```

Everything is tested and built, and nothing is published or approved. The next
release needs a later commit, because a push without anything new starts no run.

## When something goes wrong

- **Before you approve:** reject the deployment and fix the problem on `main`. Use the
  next version or preview number. A tag that others may have fetched stays as it is.
- **A job failed for a passing reason,** such as the network: run the failed jobs again.
- **After you approve:** look at the image and the release on GitHub before you run
  anything again, because one of them may be there already.
- **A published version is broken:** never replace or delete it. Say so in its notes,
  and release the next patch.

## One-time setup

All of this is on GitHub, in the settings of the repository.

- **Environment** `production`: `thomasmeadows` as required reviewer, and only the
  branches `release` and `release-*`. Without a reviewer the workflow refuses to
  release.
- **Ruleset** "Protect Release" for `release` and `release-*`: only the maintainer can
  create, change or delete them.
- **Ruleset** "Protect Version Tags" for the tags `v*`: only the maintainer can create,
  move or delete them. Never move or delete the tag of a published version.
- **Private vulnerability reporting:** on, because `SECURITY.md` points to it.
- **After the first release:** make the package `servidora` public, and link it to
  the repository, so that everyone can pull the image.

## Building locally

With Go, Node.js and Docker. This changes nothing on GitHub:

```bash
go run ./cmd/release archives -version 0.0.0-dev -out /tmp/servidora-release
./scripts/smoke-compose.sh
go run ./cmd/release smoke-upgrade -from self
```

## Upgrade and rollback

[The README](README.md#upgrade) says how to back up, upgrade and restore. Changes to
the database only go forward. To go back to an earlier version, restore the backup
from before the upgrade with that version. What was saved since then is lost.
