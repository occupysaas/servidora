# Plan: S1 — Incidents

Spec: [2026-12-28-s1-incidents-design.md](../specs/2026-12-28-s1-incidents-design.md)
Issue: #13

## Tasks

- [x] Add `internal/store/migrations/0007_incident.sql` creating generic `field_lookups`, `records.incident` extending `task` (`prefix='INC'`), incident fields/choices/defaults, 9 priority lookup rows, default access rules, and saved lists.
- [x] Document the declarative seed in `seed/incident/README.md`.
- [x] Load `field_lookups` generically in `internal/tables/catalog.go` (`Lookup`, `Table.Lookups`, `Table.AllLookups`) and evaluate them generically in `internal/records/write.go` (`applyLookups`) with zero incident-specific code paths.
- [x] Update built-in table assertions in `internal/tables/tables_test.go` and `internal/server/app_test.go`.
- [x] Add comprehensive integration & access-control tests in `internal/server/incident_test.go`.
- [x] Format, vet, build, DCO-check, push `s1-incidents`, and verify CI.
