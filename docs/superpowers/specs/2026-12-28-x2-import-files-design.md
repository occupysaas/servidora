# X2: Import from exported files

Status: ready for review (2026-12-28).

## Goal

Let administrators import a customer's own exported CSV or JSON files into any
table in Servidora: match columns to fields, preview the result before writing,
run the import with per-row reporting, and re-run safely without creating
duplicates.

## Decisions

### How references between files are matched

Exported files from different tables (for example, groups/people in one file and
tasks in another) reference each other by their source IDs or display names.
Servidora resolves cross-file references deterministically using a three-step
lookup backed by `import_keys` (`0007_imports.sql`):

1. **`import_keys` lookup (source key → local `record_id`):** Every imported
   record with a non-empty `match_column` value (defaulting to `sys_id`, then
   `number`) records `(root_table_id, source_key, record_id)` in `import_keys`.
   When a later file imports a reference field pointing to that table family,
   Servidora first looks up the raw value in `import_keys` — so exported foreign
   `sys_id`s resolve seamlessly across files even though Servidora generates its
   own UUIDv7 primary keys.
2. **Direct UUID lookup:** If the reference value is already a local `sys_id`
   in the target table, it matches directly.
3. **Display-field lookup:** Otherwise, Servidora matches case-insensitively on
   the target table's natural identifier (`email` or `name` for `sys_user`,
   `number` if present, or its first text field such as `name`).

### Idempotent re-runs without duplicates

Before inserting a row, Servidora checks `import_keys` for `(root_table_id,
source_key)` (and, when `match_column` maps to a unique natural field like
`number` or `email`, checks that column too). Matching rows are updated in
place; unmatched rows are inserted and registered in `import_keys`. Re-running
the same export therefore produces `created: 0` and updates existing records
without duplicates.

### Security and clean-room rules

- Only administrators may call `POST /api/servidora/1/imports/preview` and
  `POST /api/servidora/1/imports/run`.
- Customer export files are processed in memory per request and are never
  written to the repository or logs.
- No live connection to any external ServiceNow instance (out of scope).

## Checks

- `internal/server/imports_test.go` verifies admin/non-admin/anonymous access
  checks, CSV & JSON preview auto-mapping, cross-file reference matching via
  exported `sys_id`, and idempotent re-run without duplicates.
- `web/src/imports/ImportPage.vue` is keyboard-accessible, translated across
  all locale files (`check:locales`), and type-checked (`tsc`).
