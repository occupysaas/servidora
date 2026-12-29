
## Run it with Docker

This starts Servidora and its PostgreSQL 18 database. The image is built for
`linux/amd64` and `linux/arm64`.

```sh
mkdir servidora && cd servidora
curl -fsSLO https://raw.githubusercontent.com/@REPOSITORY@/@TAG@/compose.yaml
echo SERVIDORA_VERSION=@VERSION@ > .env
docker compose up -d
docker compose run --rm servidora add-user -email you@example.com -name "Your name" -admin
```

Then open <http://127.0.0.1:8080>. Only your computer can reach it by default.
See the [README](https://github.com/@REPOSITORY@/blob/@TAG@/README.md#upgrade) for
upgrading and restoring backups.

## Run the binary directly

Each archive contains one self-contained `servidora` binary with the web app
embedded, plus `LICENSE`, `NOTICE`, and `THIRD-PARTY-LICENSES.txt`. It requires
PostgreSQL 18 or later; run `servidora help` to list all environment settings.
The macOS and Windows binaries are not notarized/Authenticode-signed, so those
operating systems may show a warning on first run.

## Verify your download

```sh
sha256sum --ignore-missing -c SHA256SUMS
gh attestation verify servidora_@VERSION@_linux_amd64.tar.gz --repo @REPOSITORY@
gh attestation verify oci://ghcr.io/@REPOSITORY@:@VERSION@ --repo @REPOSITORY@
```

Image: `ghcr.io/@REPOSITORY@:@VERSION@@@DIGEST@`
