# T7: Rules when a record is saved

Status: ready for review (2026-12-28).

## Goal

Let administrators attach deterministic, condition-based save rules to any table
in the engine:

- **`default`**: populate a field when a condition matches and the field is
  currently empty (supports literals plus `now` and `me`).
- **`set`**: set a field to a value whenever a condition matches on create,
  update, or both (supports literals plus `now` and `me`).
- **`require`**: reject the save with `400 Bad Request` and a field-level error
  whenever a condition matches and the target field is empty after `default` and
  `set` rules have run.

No scripting and no multi-step flows (W1).

## Decisions

### Does SalesCompel's formula engine fit?

**No — Servidora's own encoded-query condition engine fits better.**

Servidora already has a strict, parameterized condition validator and SQL
compiler (`records.CheckCondition` and `internal/records/filter.go`, shipped in
T3 and T4) that understands every Servidora field type, references, choices,
dot-walking, and `javascript:gs.getUserID()`. Reusing it gives administrators
one consistent condition language across Table API queries, access rules (T4),
and save rules (T7), with zero new dependencies and zero arbitrary code
execution.

### Evaluation order and safety

- Rules are stored in `save_rules` (`0013_save_rules.sql`) and evaluated in
  `(position ASC, id ASC)` order along `t.Chain()` (parent table rules first,
  then child table rules) inside the same PostgreSQL transaction as the insert
  or update.
- `default` and `set` rules execute before `require` checks so a defaulted or
  computed field satisfies a downstream `require` rule cleanly.
- Protected identity tables (`sys_user`, `sys_user_group`, `sys_user_role`,
  `sys_user_has_role`, `sys_group_has_role`, `sys_user_grmember`) refuse save
  rules.
- Only administrators may read or replace save rules via
  `GET/PUT /api/servidora/1/tables/{table}/save-rules`. Every rule's condition,
  target field, action, and typed value are strictly validated before replacing
  the table's rules; invalid input leaves existing rules untouched.

### Where the rules are

The rules are part of the table catalog (`internal/tables/save_rules.go`), so
saving a record reads nothing more when a table has none. `internal/records/derive.go`
carries them out. What they change goes into the record's history and to the code
that follows changes, such as that of requests and changes. Conditions are
checked with Servidora's rights, not the person's. Changes to the rules are in
the administration log and can be undone there. Approvals refuse save rules.

Rules count when a person or a program saves a record and something in it is
different. They don't count for steps that Servidora takes by itself, such as the
tasks that a request makes, because those belong to a process with its own checks.
The history shows what came out in the end, not what was there in between.

## Checks

- `internal/server/save_rules_test.go` verifies admin/non-admin/anonymous access
  checks, protected table refusal, strict validation of bad conditions/fields/values,
  `default` (`me`, `now`, literal, explicit override), `set` (`create`, `update`,
  `both`), `require` (400 field error when empty, 200/201 when satisfied or
  condition false), and table inheritance.
