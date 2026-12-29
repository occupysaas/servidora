# S6: Sophidora articles — Plan

Spec: [2026-12-29-s6-knowledge-design.md](../specs/2026-12-29-s6-knowledge-design.md)
Issue: [#18](https://github.com/occupysaas/servidora/issues/18)
Branch: `s6-knowledge`

## Tasks

- [x] 1. Add migration `internal/store/migrations/0018_sophidora.sql` for `incident_articles`.
- [x] 2. Build `internal/sophidora` config validation, SSRF-guarded HTTP client (against Sophidora's `/api/sophidora/1/search` + `/wiki/api/v2/*` REST API), and article draft builder with full `httptest` unit tests.
- [x] 3. Build `internal/sophidora` HTTP handlers with incident read/write access checks, field-level read checks for drafts, and graceful unconfigured fallback.
- [x] 4. Wire `SERVIDORA_SOPHIDORA_*` settings in `cmd/servidora/main.go`, `compose.yaml`, `internal/server/server.go`, `internal/server/server_test.go`, and `api/openapi.json`.
- [x] 5. Add full server + PostgreSQL integration tests in `internal/server/sophidora_test.go` and config tests in `cmd/servidora/main_test.go`.
- [x] 6. Build frontend `web/src/sophidora/api.ts`, `web/src/sophidora/IncidentArticles.vue`, wire the Articles tab into `web/src/records/RecordDialog.vue`, add translations to all 5 locale files, and add Vitest + Playwright tests.
- [x] 7. Update `docs/compat/decisions.md` and `docs/known-gaps.md`, run all Go, web, locale, license, and formatting checks.
