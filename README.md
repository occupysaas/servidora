# Servidora

Servidora is an open-source IT service desk on a general table engine. Programs
written for ServiceNow's Table API work with it. You host it yourself: it needs one
server and PostgreSQL.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pics/dashboard-dark.png">
  <img src="docs/pics/dashboard-light.png" alt="A Servidora dashboard: the number of open tasks, the share of service level targets met, and bar charts of open work by priority and by age">
</picture>

<details>
<summary>More screenshots</summary>

The list of incidents:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pics/incidents-dark.png">
  <img src="docs/pics/incidents-light.png" alt="A table of incidents with their number, short description, state, priority and assignment group, and controls to find and filter them">
</picture>

An incident:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pics/incident-dark.png">
  <img src="docs/pics/incident-light.png" alt="An open incident about Wi-Fi in meeting rooms, with its details and tabs for service levels, articles, related records and history">
</picture>

The portal, as everyone else in the company sees it:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/pics/portal-dark.png">
  <img src="docs/pics/portal-light.png" alt="The self-service portal, with buttons to report a problem or request something, and a list of the person's own tickets">
</picture>

</details>

Servidora is an early `0.x` preview. Read [what doesn't work yet](docs/known-gaps.md)
before you rely on it.

## What you get

- **A service desk:** incidents, requests with a catalog and approvals, problems,
  changes, service levels, a work queue, email, reports and a portal for everyone
  else, in five languages and a light and a dark theme.
- **Your own setup:** tables, fields, forms, roles, access rules and flows, changed in
  the browser.
- **Compatible APIs:** Table, Attachment, Aggregate, Import Set and Service Catalog.
  [What is supported](docs/compat/table-api.md) is written down, and PySNC and pysnow
  are tested unchanged.
- **A way in:** import CSV and JSON files, with a check before anything is saved.

## Try it

With Docker or Podman and Compose:

```bash
git clone https://github.com/occupysaas/servidora.git
cd servidora
docker compose up -d --build
docker compose run --rm servidora add-user -email you@example.com -name "Your name" -admin
```

Then open <http://127.0.0.1:8080>. The [quickstart](docs/quickstart.md) goes on from
there. `docker compose run --rm servidora help` lists the settings, including single
sign-on and email.

## Learn more

- [Quickstart](docs/quickstart.md): the first incident, agent and API token.
- [Known gaps](docs/known-gaps.md): what doesn't work yet.
- [Table API](docs/compat/table-api.md) and [the other APIs](docs/compat/more-apis.md).
- [Changelog](CHANGELOG.md): what's new.
- [Roadmap](docs/paths/README.md): what is being built.
- [Vote for what comes after 0.1.0](docs/voting.md) with a 👍.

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

To report a security problem, follow the [security policy](SECURITY.md).

## Licence

[Apache 2.0](LICENSE). Servidora is an independent [clean-room project](CLEAN_ROOM.md).
It isn't affiliated with or endorsed by ServiceNow. See [NOTICE](NOTICE) for what comes from other projects.
