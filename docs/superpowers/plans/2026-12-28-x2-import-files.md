# Plan: X2 — Import from exported files

Spec: [2026-12-28-x2-import-files-design.md](../specs/2026-12-28-x2-import-files-design.md)
Issue: #31

## Tasks

- [x] Add `internal/store/migrations/0007_imports.sql` defining `import_keys` for idempotent re-runs and cross-file reference matching.
- [x] Implement `internal/imports` (`POST /api/servidora/1/imports/preview` and `POST /api/servidora/1/imports/run`) supporting CSV and JSON files on any table.
- [x] Wire `imports.Service` in `internal/server/server.go`.
- [x] Add comprehensive integration and access-control tests in `internal/server/imports_test.go`.
- [x] Add `web/src/imports/api.ts`, `web/src/imports/ImportPage.vue`, route `/imports`, and translations in all locale JSON files (`en`, `de`, `fr`, `he`, `pt-BR`).
- [x] Verify `gofmt`, `go vet`, `go test -c`, `check-locales.mjs`, DCO sign-off, push `x2-import-files`, and verify CI.
