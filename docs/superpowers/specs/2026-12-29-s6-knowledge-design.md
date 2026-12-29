# S6: Sophidora articles

Status: built (2026-12-29).

## Goal

Suggest and link Sophidora wiki pages on an incident, and start a new Sophidora
article directly from a resolved or closed incident. Servidora does not build
its own knowledge base — articles live in Sophidora.

## Decisions

### Configuration and outbound HTTP safety

Sophidora is configured through environment variables, all optional:

- `SERVIDORA_SOPHIDORA_URL`: base address of the Sophidora instance without a
  path or trailing slash, e.g. `https://wiki.example.com`. HTTPS is required
  everywhere except loopback (`localhost`, `127.0.0.1`, `::1`).
- `SERVIDORA_SOPHIDORA_TOKEN`: API token for Sophidora (required whenever
  `SERVIDORA_SOPHIDORA_URL` is set).
- `SERVIDORA_SOPHIDORA_EMAIL`: optional account email; when set, Servidora uses
  HTTP Basic authentication (`email:token`), otherwise `Authorization: Bearer <token>`.
- `SERVIDORA_SOPHIDORA_SPACE`: optional default space key or space ID for
  creating new articles and prioritizing suggestions.

Incomplete settings (for example a token without a URL, or a URL without a
token) stop startup with an error naming the missing variable and never printing
the token.

The outbound client (`internal/sophidora`) disables automatic redirects so API
tokens can never be forwarded to another origin or pivoted via redirect. When
the configured Sophidora host is not a loopback literal, the dialer refuses
resolved loopback, link-local (including cloud metadata `169.254.169.254`),
unspecified, and multicast IP addresses. All responses have strict timeouts and
a 2 MiB size limit.

### Sophidora API compatibility

Servidora talks to Sophidora's documented REST API:

- Suggestions call `GET /api/sophidora/1/search?query=...&limit=...` (with
  optional `spaceId`). If the connected Sophidora server does not implement
  search yet (`404 Not Found`), the client falls back to listing current pages
  via `GET /wiki/api/v2/pages?status=current&limit=50&sort=-modified-date` and
  ranking them by title keyword overlap.
- Page lookup calls `GET /wiki/api/v2/pages/{id}` and resolves relative
  `_links.webui` paths strictly against the configured `SERVIDORA_SOPHIDORA_URL`.
- Space lookup calls `GET /wiki/api/v2/spaces?status=current&limit=100`.
- Article creation calls `POST /wiki/api/v2/pages` with `status: "current"` and
  Confluence storage-format XHTML (`representation: "storage"`), XML-escaping
  every incident field. Both `200 OK` and `201 Created` are accepted.

### What works when Sophidora isn't installed

When `SERVIDORA_SOPHIDORA_URL` is unset, Servidora starts and works normally:

- Reading existing linked articles on an incident (`GET /api/servidora/1/incidents/{id}/articles`)
  succeeds and returns `configured: false` along with any stored links (such as
  links created before Sophidora was disconnected, or manual URL links).
- Unlinking an article (`DELETE /api/servidora/1/incidents/{id}/articles/{linkId}`)
  and linking an external article by title and `http://`/`https://` URL
  (`POST /api/servidora/1/incidents/{id}/articles` with no `pageId`) continue to
  work.
- Suggestions (`GET /api/servidora/1/incidents/{id}/articles/suggestions`)
  degrade cleanly to `200 OK` with `configured: false` and an empty list.
- Previewing a draft outline from a resolved or closed incident
  (`GET /api/servidora/1/incidents/{id}/articles/draft`) works offline so an
  agent can copy a structured article outline even without Sophidora.
- Operations that require live Sophidora (`GET /api/servidora/1/sophidora/spaces`,
  linking by `pageId`, and `POST /api/servidora/1/incidents/{id}/articles/create`)
  return `503 Service Unavailable`.

### Storage and access rules

Links are stored in `incident_articles` (migration `0018_sophidora.sql`) with a
foreign key to `records.incident ON DELETE CASCADE` and cached display metadata
(`page_id`, `title`, `url`, `space_id`, `space_name`, `created_from_incident`,
`linked_by`, `linked_at`). Duplicate `(incident_id, page_id)` or manual
`(incident_id, url)` links on the same incident return `409 Conflict`.

Access follows the incident's own access rules:

- Anyone who cannot read the incident gets `404` on all incident article
  endpoints (never revealing whether the incident exists).
- Anyone who can read the incident can see its linked articles.
- Only someone who can edit (`write`) the incident can get suggestions, link, unlink, preview a
  draft, or create a Sophidora article from it (`403` otherwise).
- The search sees all that Servidora's account may read in Sophidora. That's why
  the person who reported an incident can't use it.
- An incident can have up to 100 articles.
- If Sophidora made an article and linking it fails, the answer says where it is.
- Draft generation reads only incident fields that the caller is permitted to
  read (never leaking restricted fields such as `work_notes`).
- Starting an article requires the incident to be Resolved (`state = '6'`) or
  Closed (`state = '7'`); unresolved incidents return `409 Conflict`.

### User interface

The incident record dialog (`RecordDialog.vue`) gains an **Articles** tab
(`web/src/sophidora/IncidentArticles.vue`):

- Shows linked articles with safe external links (`target="_blank" rel="noopener noreferrer"`),
  space name, origin badge, and unlink action for editors.
- When Sophidora is configured, searches Sophidora automatically using the
  incident's short description, lets users refine the query, and links any
  suggested page in one click.
- When an incident is resolved or closed, offers **Start an article** (creating
  and linking a Sophidora page via a small modal with space selector and
  pre-filled title/summary/resolution) when Sophidora is connected, or **Draft
  article text** (copyable outline) when Sophidora isn't connected.
- Also offers **Link by URL** so teams can link external documentation pages
  even without Sophidora.

## Checks

- `internal/sophidora/client_test.go`: config validation, SSRF guards, mock
  `httptest` Sophidora client (search, fallback to `/wiki/api/v2/pages`, get
  page, list spaces, create page, draft XML escaping, URL validation).
- `internal/server/sophidora_test.go`: full HTTP + PostgreSQL integration tests
  for access control (`401`/`403`/`404`), suggestions, linking, duplicate
  detection (`409`), unlinking, resolved-only draft/create (`409` -> `201`),
  cascade delete, and unconfigured Sophidora mode (`configured: false` / `503`).
- `web/src/sophidora/articles.test.ts`: URL safety, draft formatting, suggestion
  deduplication, and API helpers.
- `web/e2e/articles.spec.ts`: Playwright desktop & phone E2E with axe-core and
  alignment checks.
