# Q4: Self-service portal

Status: built (2026-12-29).

## Goal

Give people who do not work tickets a clean, phone-friendly self-service portal
at `/portal` where they can report a problem, browse and submit service catalog
requests, search and follow their own open and closed tickets, reply with
comments and files, and answer approvals assigned to them — without ever seeing
staff-only navigation, internal `work_notes`, or internal attachments.

## Decisions

### What works without an account

Nothing that reveals organization data works without signing in:

1. **Authentication required for `/portal` and all ticket/catalog/approval APIs.**
   Catalog items, incident categories, user names, and personal tickets belong
   to an organization's internal help desk and must not be exposed to anonymous
   visitors. Opening `/portal` while signed out redirects to `/sign-in?to=/portal`.
2. **Only two things work without signing in:**
   - **Portal branding (`GET /api/servidora/1/portal/branding`):** returns only
     the administrator-configured site display name, optional same-origin logo
     path, optional hex brand colour, and optional external articles URL (all
     empty by default). No records, users, or catalog items are returned.
   - **One-time email approval links (`/approve#<token>` from Q3):** continue to
     work without signing in, expiring after 7 days or a single answer.

### Portal vs. staff workspace routing

- `GET /api/servidora/1/session` includes a server-computed `staff` boolean on
  `user`, which is `true` for administrators and for accounts holding any staff
  role (`agent`, `catalog_admin`, or `change_manager`, directly or through an
  active group). Custom roles used only to scope catalog items do not mark an
  account as staff.
- Non-staff accounts (`staff: false`) land on `/portal` after signing in and are
  redirected from `/` to `/portal`. They never see the staff sidebar (`Work
  queue`, `Changes`, `Tables`, `Imports`, `Administration log`).
- Staff accounts (`staff: true`) keep `/` as their workspace home and also have
  a `Portal` link in the navigation so they can open `/portal` at any time. Inside
  `/portal`, staff see the same requester-only chrome and a single button back to
  the staff workspace (`/`).
- Every backend endpoint enforces its own access rules independently; `staff`
  only controls navigation layout.

### Reporting a problem, following tickets, catalog, approvals, and articles

- **Report a problem (`POST /api/servidora/1/portal/incidents`):** opens a
  focused modal with `shortDescription` (required), `category`, `urgency`, and
  `description`. The server creates the `incident` record through
  `records.Create` using the caller's real `access.Person` (never `Unlimited`),
  forcing `caller_id` and `opened_by` to the signed-in user and `contact_type`
  to `self_service`. S1 field lookups (priority derivation), S1 save rules, S2
  assignment rules, and T4 `create` access rules all run unchanged.
- **Unified ticket list (`GET /api/servidora/1/portal/tickets`):** lists the
  caller's own incidents (`caller_id` or `opened_by`) and requests
  (`requested_for` or `opened_by`) in one paginated stream (60 per page) with
  filters for kind (`incident` / `request`), status (`open` / `closed`), and
  search text (matching number or short description). Even when staff visit
  `/portal`, the list is scoped strictly to their own tickets.
- **Requester-safe ticket details:**
  - Incidents load via `GET /api/servidora/1/portal/incidents/{id}`, which
    verifies `records.Readable` on `incident` (returning `404` otherwise) and
    returns only requester-facing fields — never `work_notes` or staff-only
    internal fields.
  - Requests reuse `RequestDetails.vue` in `portal` mode (no clickable links to
    `/records/sc_task`).
  - Both embed `JournalSection.vue` and `FilesSection.vue` in `publicOnly` mode,
    displaying only customer-visible comments and public attachments with zero
    `work_notes` toggle or `Staff only` chrome, backed by S5's server-side
    requester isolation.
- **Service catalog and approvals inside `/portal`:**
  - The **Catalog** tab reuses `GET /api/servidora/1/catalog`, `ItemDialog.vue`
    (with staff management buttons hidden in `portal` mode), and
    `BasketDialog.vue`. Submitting a request opens it immediately inside the
    portal ticket dialog.
  - The **Approvals** tab reuses `GET /api/servidora/1/approvals` and
    `ApprovalDialog.vue`, showing a waiting count badge so non-staff managers can
    review and decide pending approvals without leaving the portal.
- **Find articles:** Servidora does not build its own knowledge base (see S6:
  Sophidora articles). Until S6 adds native Sophidora search inside Servidora,
  administrators may optionally configure `SERVIDORA_KNOWLEDGE_URL` (validated
  `http://` or `https://` URL) to display a "Find articles" link on the portal
  home; portal search searches catalog services and the user's own tickets.
- **Optional minimal branding:** Optional environment variables
  `SERVIDORA_PORTAL_NAME` (up to 80 characters), `SERVIDORA_PORTAL_LOGO`
  (validated same-origin relative path), and `SERVIDORA_PORTAL_COLOR` (validated
  `#rrggbb` hex colour) allow basic branding within the scope boundary without
  weakening the Content Security Policy or allowing arbitrary HTML/CSS.

### Database migration

Migration `0019_portal.sql` adds two partial B-tree indexes so per-user portal
queries stay fast as the `task` and `sc_request` tables grow:

- `task_opened_by ON records.task (opened_by, id) WHERE opened_by IS NOT NULL`
- `sc_request_requested_for ON records.sc_request (requested_for, id) WHERE requested_for IS NOT NULL`

## Checks

- `internal/portal/portal_test.go`: unit tests for branding configuration
  validation (name length, logo path traversal / scheme rejection, hex colour
  validation, knowledge URL scheme validation).
- `internal/server/portal_test.go`: integration tests covering unauthenticated
  rejection (`401`), branding public endpoint, `staff` session flag for admin /
  agent / ordinary requester, reporting an incident (including S1 priority
  derivation, validation errors, and T4 `create` rule denial), unified ticket
  listing/filtering/search/pagination, strict cross-user isolation (`404` on
  another user's incident), verification that `work_notes` and internal files
  never leak to requesters, and waiting approval counts.
- `web/src/portal/portal.test.ts`: unit tests for ticket key parsing/formatting,
  incident draft validation, and safe brand colour handling.
- `web/e2e/portal.spec.ts`: Playwright browser tests on desktop and phone
  verifying non-staff landing on `/portal` with zero staff navigation, reporting
  a problem, submitting a catalog request, searching/filtering tickets,
  commenting and uploading files with strict `work_notes`/internal-file
  isolation, answering an approval inside the portal, light/dark themes,
  `en`/`de`/`he` RTL, and `axe-core` + `target-size` + `misaligned` checks.
