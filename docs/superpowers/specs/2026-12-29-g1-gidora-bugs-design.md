# G1: Bugs in Gidora

Status: built (2026-12-29).

Issue: [#29](https://github.com/occupysaas/servidora/issues/29)

## Goal

Let agents escalate an incident or problem to a bug (or other issue) in Gidora,
and show that Gidora issue's live status directly on the Servidora record.

## Permitted sources

- `occupysaas/gidora` (Apache-2.0), commit `5da5a7d42c2f0ffd2249a2d5d2c9553ac00f51dd`:
  - `GET /rest/api/3/myself` (connection check)
  - `GET /rest/api/3/project/search` (project list)
  - `GET /rest/api/3/issue/createmeta/{projectIdOrKey}/issuetypes` (project issue types)
  - `POST /rest/api/3/issue` (issue creation with ADF v1 description)
  - `GET /rest/api/3/issue/{issueIdOrKey}` (reading status, resolution, priority, summary)
  - Gidora webhooks (`docs/webhooks.md`): `X-Hub-Signature` (`sha256=<hex>`), `X-Atlassian-Webhook-Identifier`, events `gidora:test`, `jira:issue_created`, `jira:issue_updated`, `jira:issue_deleted`.
  - Outbound SSRF network guard (`internal/outbound/outbound.go`).

## Decisions

### 1. Who the issue is made by

Gidora issues are created using a **configured Gidora service account**
(Gidora base URL, service account email, and API token configured by a Servidora
administrator).

- Agents do not need individual Gidora accounts or tokens in Servidora.
- The Gidora issue description includes the Servidora record number, table label,
  summary, description, who in Servidora created it (name and email), and a link
  back to the Servidora record when `SERVIDORA_URL` is configured.
- Servidora records who escalated the record (`created_by` and `created_by_name`)
  on the local link in `gidora_issues`.
- The API token and webhook secret are stored server-side and are never returned
  by any API response or written to logs.

### 2. Eligible records and access control

- Only records in `incident` or `problem` (or any table extending them) can have
  Gidora issues created or listed. When H2 adds the `problem` table, it works
  without code changes.
- Reading linked Gidora issues and refreshing their status requires `read` access
  to the underlying record. Without `read` access, endpoints return `404` (never
  revealing whether the record or link exists).
- Creating or unlinking a Gidora issue requires `write` access to the underlying
  record (`404` if not readable, `403` if readable but not writable).
- Only fields the signed-in user is permitted to read (`p.Field(f, tables.Read)`)
  are read when pre-filling or building the Gidora issue description.
- Listing Gidora projects and issue types requires either administrator rights or
  `write` access on `incident` or `problem`.
- Configuring, testing, or disconnecting Gidora settings requires administrator
  rights. Saving and disconnecting write an entry (without secrets) to
  `admin_log`. A test changes nothing, so it isn't there.
- The token is only for the server and the account that it was entered for.
  Saving or testing another address or account needs it again.
- A link remembers the address of its Gidora. After another one is connected,
  its status stays as it was, and webhooks of the new one don't change it.
- A record can have up to 100 issues.
- If Gidora made an issue and linking it fails, the answer has its key and address.

### 3. Outbound SSRF and URL safety

- `baseUrl` must be `http://` or `https://` with a host and no userinfo, query,
  or fragment.
- All outbound calls to Gidora use a custom `net.Dialer.Control` that inspects
  the resolved IP address at connect time and blocks loopback, private,
  link-local, CGNAT, multicast, unspecified, and cloud metadata addresses unless
  explicitly opened by `SERVIDORA_GIDORA_NETWORKS` (cloud metadata ranges are
  never implicitly opened by a broader CIDR).
- HTTP redirects are refused so an upstream `30x` cannot pivot to an internal IP.
- Responses are bounded in size and time-limited; outbound network calls never
  run inside an open database transaction.

### 4. Status updates: manual sync and signed webhooks

- **On create:** Servidora creates the issue in Gidora, fetches its current
  fields, and stores the link and cached status in `gidora_issues`.
- **On demand:** `POST /api/servidora/1/gidora/issues/{id}/sync` refreshes status,
  summary, issue type, priority, resolution, and key (handling moved issues), and
  marks `deletedInGidora` if Gidora answers `404`.
- **Real-time webhooks:** `POST /api/servidora/1/gidora/webhook` fails closed
  (`401`) unless a webhook secret (16–255 chars) is configured and
  `X-Hub-Signature` matches `sha256=` + hex HMAC-SHA256 of the exact raw body in
  constant time.
- **Idempotency and ordering:** `X-Atlassian-Webhook-Identifier` is recorded in
  `gidora_webhook_deliveries` so duplicate deliveries return `200` without
  reprocessing. Event `timestamp` is compared against `last_event_at` so stale
  out-of-order deliveries cannot overwrite newer state.

### 5. Out of scope

- Two-way comment synchronization (explicitly out of scope in the brief).
- Deleting Gidora issues from Servidora (unlinking removes only Servidora's link).

## Checks

- `internal/gidora/gidora_test.go`: URL validation, SSRF IP blocking, ADF
  encoding, HTTP client behavior, HMAC verification.
- `internal/server/gidora_test.go`: full integration tests with PostgreSQL and
  `httptest` Gidora mock server (admin settings, secret redaction, connection
  test, project/type listing, create issue from incident and custom problem table,
  access checks for anonymous/other-caller/read-only-caller/agent/admin, manual
  sync including move and 404 deletion, signed webhook updates/deletions,
  signature rejection, idempotency, stale timestamp handling, SSRF refusal,
  unlink, cascade delete).
- `web/src/gidora/gidora.test.ts`: safe URL check and status badge helpers.
- `web/e2e/gidora.spec.ts`: admin settings page and creating/viewing Gidora
  issues from an incident dialog.
