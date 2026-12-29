# Changelog

All notable changes to Servidora are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Before 1.0.0, a new minor version can
change how things work. What that means for you is then under "Upgrading".

## [Unreleased]

## [0.1.0-rc.1]

The first preview of Servidora, a service desk that you host yourself. Try it, but
don't rely on it yet: read [what doesn't work](docs/known-gaps.md) first, and take
backups. The [quickstart](docs/quickstart.md) takes a few minutes.

### Added

- **Incidents**, with priorities from impact and urgency, comments, work notes and
  files, assignment to groups and people by rules, and a work queue.
- **Service levels:** targets for response and resolution, with working hours,
  holidays, pauses and warnings.
- **Requests:** a catalog with your own questions, a basket, tasks that follow one
  another, and approvals on a page or by a link in an email.
- **Problems and changes:** known errors and workarounds, change types with their
  own steps, authorization, a calendar, and a warning when plans overlap.
- **A portal** where people report problems, ask for things and follow both.
- **Email:** incidents and comments from incoming messages, and notifications with
  your own templates.
- **Reports and dashboards** with charts and CSV export.
- **Configuration items** and a map of how they depend on each other.
- **Flows** that act when a record changes: conditions, waits, approvals, tasks and
  updates.
- **Your own setup:** tables, fields, forms, roles, and rules for records and fields,
  changed in the browser. Rules for saving are set through the API. Records keep a
  history of their changes.
- **APIs that work with programs written for ServiceNow:** Table, Attachment,
  Aggregate, Import Set and Service Catalog.
  [The Table API](docs/compat/table-api.md) and [the others](docs/compat/more-apis.md)
  list what is supported. PySNC and pysnow are tested unchanged.
- **Imports** of CSV and JSON files, with a check before anything is saved.
- **Connections** to [Gidora](https://github.com/occupysaas/gidora) for bugs and to
  [Sophidora](https://github.com/occupysaas/sophidora) for articles.
- Sign-in with a password or an OpenID Connect provider, and API tokens.
- English, German, French, Hebrew and Brazilian Portuguese, in a light and a dark
  theme.
- A container image for `linux/amd64` and `linux/arm64`, and archives for Linux,
  macOS and Windows, with signed build provenance.
