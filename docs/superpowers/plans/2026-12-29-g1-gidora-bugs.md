# G1: Bugs in Gidora — Implementation Plan

Spec: [2026-12-29-g1-gidora-bugs-design.md](../specs/2026-12-29-g1-gidora-bugs-design.md)

## Tasks

- [x] 1. Add PostgreSQL migration `internal/store/migrations/0019_gidora.sql` (`gidora_settings`, `gidora_issues`, `gidora_webhook_deliveries`).
- [x] 2. Build `internal/gidora/outbound.go` (base URL validation, safe browse URLs, dial-time SSRF guard, `SERVIDORA_GIDORA_NETWORKS` parser, redirect-disabled HTTP client).
- [x] 3. Build `internal/gidora/client.go` (Gidora REST API v3 client for `/myself`, `/project/search`, `/issue/createmeta/{project}/issuetypes`, `POST /issue`, `GET /issue/{key}`, ADF v1 description builder).
- [x] 4. Build `internal/gidora/gidora.go` (settings CRUD, connection test, project/type lookup, record issue listing/creation, manual sync, unlink, signed & idempotent webhook receiver).
- [x] 5. Wire `internal/gidora` into `internal/server/server.go`, `cmd/servidora/main.go`, `internal/history/history.go`, `internal/server/server_test.go`, and `api/openapi.json`.
- [x] 6. Build frontend UI (`web/src/gidora/api.ts`, `GidoraSettingsPage.vue`, `GidoraIssues.vue`, `gidora.test.ts`), integrate into `RecordDialog.vue`, `router.ts`, `undo.ts`, `LogPage.vue`, and add translations to all five locale files.
- [x] 7. Add Go unit tests (`internal/gidora/gidora_test.go`), PostgreSQL + `httptest` integration tests (`internal/server/gidora_test.go`), and Playwright E2E test (`web/e2e/gidora.spec.ts`).
- [x] 8. Update `docs/compat/decisions.md` and `docs/known-gaps.md`, run all Go and web checks, commit with DCO sign-off, push, and open PR closing #29.
