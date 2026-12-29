# Plan: T7 — Rules when a record is saved

Spec: [2026-12-28-t7-save-rules-design.md](../specs/2026-12-28-t7-save-rules-design.md)
Issue: #11

## Tasks

- [x] Add `internal/store/migrations/0007_save_rules.sql` defining `save_rules`.
- [x] Implement `internal/rules` (`Service`, validation, admin-only `GET/PUT /api/servidora/1/tables/{table}/save-rules`, and `LoadForChain`).
- [x] Hook transactional `applySaveRules` into `internal/records/write.go` (`insert` and `update`) using the existing strict query/condition SQL builder.
- [x] Wire `rules.Service` in `internal/server/server.go`.
- [x] Add comprehensive integration and access-control tests in `internal/server/save_rules_test.go`.
- [x] Format, vet, compile-check, DCO-check, push `t7-save-rules`, and verify CI.
