# Releasing Servidora

Only the maintainer releases. Pushing a tag starts the `release` workflow,
which tests and builds that commit and then **waits for the maintainer's
approval**. Nothing is public before that. Afterwards, the multi-arch container
image and GitHub Release are published together with signed provenance
attestations.

## Version numbers

- **Stable releases:** `v0.1.0`, `v0.2.0` (new features), `v0.2.1` (fixes only).
- **Previews:** `v0.1.0-rc.1`, `v0.2.0-rc.1`. Any version containing `-` is
  automatically published as a GitHub pre-release.
- Container images are tagged only with the exact version (never `latest`), so
  a preview cannot replace a stable server by surprise.

## Steps

1. **Update `CHANGELOG.md`** through a pull request with a heading matching the
   version (for example `## 0.1.0` or `## 0.1.0-rc.1`). Preview the generated
   release notes locally:

   ```bash
   go run ./cmd/release notes -version 0.1.0 -repo occupysaas/servidora
   ```

2. **Tag the merged commit** on `main` and push the tag:

   ```bash
   git switch main && git pull
   git tag -a v0.1.0 -m "Servidora 0.1.0"
   git push origin v0.1.0
   ```

   The `release` workflow checks the tag and changelog, runs `ci` and
   `security`, builds all six archives, and stops at **approve**.

3. **Inspect the build** if you like. The workflow run holds the `release`
   artifact for 7 days.

4. **Approve.** Open the workflow run, click **Review deployments**, select
   `production`, and choose **Approve and deploy**. The workflow pushes
   `ghcr.io/occupysaas/servidora:0.1.0` (`linux/amd64`, `linux/arm64`), signs
   build provenance attestations for the image and all archives, and publishes
   the GitHub Release. Choose **Reject** to abort without publishing anything.

5. **Add the release to upgrade testing.** In a follow-up pull request, append
   the released version (for example `0.1.0`) to `scripts/upgrade-from.txt` so
   CI tests upgrading from it on every future pull request.

6. **Verify the published image:**

   ```bash
   docker run --rm ghcr.io/occupysaas/servidora:0.1.0 version
   gh attestation verify oci://ghcr.io/occupysaas/servidora:0.1.0 --repo occupysaas/servidora
   ```

## If something goes wrong

- **Before approving:** reject the deployment, delete the tag locally and
  remotely, fix the issue on `main`, and re-tag:

  ```bash
  git push origin --delete v0.1.0
  git tag -d v0.1.0
  ```

- **After approving:** never overwrite or delete a published version. Note the
  issue in its release text and cut the next patch version.

## Required GitHub environment

Under **Settings > Environments**, create an environment named `production`
with **Required reviewers** set to the maintainer and deployment branches
restricted to tags matching `v*`.

## Testing the release build locally

Needs Go and Node (makes no changes on GitHub):

```bash
go run ./cmd/release archives -version 0.1.0-test -out /tmp/servidora-release
./scripts/smoke-compose.sh
go run ./cmd/release smoke-upgrade -from self
```
