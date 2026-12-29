# Servidora

An open-source IT service desk on a general table engine, made to work with
programs written for ServiceNow's Table API. It is an independent clean-room
project: see [CLEAN_ROOM.md](CLEAN_ROOM.md).

**Status:** early. You can start it and sign in. There are no tables or tickets
yet. The [roadmap](docs/paths/README.md) says what comes next.

## Try it

With Docker or Podman and Compose:

```bash
docker compose up -d --build
docker compose run --rm servidora add-user -email you@example.com -name "Your name" -admin
```

Then open <http://127.0.0.1:8080>. `docker compose run --rm servidora help` lists
the settings, including single sign-on and email.

## Upgrade

Take a backup before upgrading — database migrations are forward-only:

```bash
docker compose exec -T db pg_dump -U servidora -Fc servidora > servidora.dump
docker compose stop servidora
```

Update `SERVIDORA_VERSION` in `.env` (or `git pull` in a checkout), then start
Servidora again:

```bash
docker compose up -d
```

## Restore a copy

Use the same version that created the backup, or a newer one. In a fresh folder
with `compose.yaml` and `.env`, restore into the empty database before starting
Servidora:

```bash
docker compose up -d --wait db
docker compose exec -T db pg_restore -U servidora -d servidora --exit-on-error < servidora.dump
docker compose up -d
```

## Develop

You need Go, Node.js 26 and PostgreSQL 18 or later.

```bash
export SERVIDORA_DATABASE_URL=postgres://postgres:secret@127.0.0.1:5432/servidora
(cd web && npm ci && npm run build)
go run ./cmd/servidora        # the server, with the built web app
(cd web && npm run dev)       # the web app alone, updated while you edit
```

The Go tests need `SERVIDORA_TEST_DATABASE_URL`, a server where they may create
databases. The full suite runs in GitHub Actions. [Contributing](CONTRIBUTING.md)
says how to take part.

## Licence

[Apache 2.0](LICENSE). See [NOTICE](NOTICE) for what comes from other projects.
