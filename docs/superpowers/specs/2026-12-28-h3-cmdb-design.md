# H3: Configuration items (CMDB)

Status: ready for review (2026-12-28).

## Goal

Model configuration items (CIs), CMDB classes, and dependency relationships on
Servidora's table inheritance engine, provide a cycle-safe dependency map API,
and support idempotent CSV/JSON CMDB import that reconciles against existing CIs.

## Decisions

### First CMDB classes

Built directly on Servidora's table inheritance engine (zero separate store):

| Table | Label | Extends | Own Fields |
|---|---|---|---|
| `cmdb_ci` | Configuration item | *(base, prefix `CI`)* | `number`, `name` (mandatory), `asset_tag`, `serial_number`, `environment`, `operational_status`, `ip_address`, `owner`, `support_group`, `description` |
| `cmdb_ci_server` | Server | `cmdb_ci` | `os`, `cpu_count`, `ram_gb` |
| `cmdb_ci_service` | Business service | `cmdb_ci` | `service_tier`, `url` |
| `cmdb_ci_appl` | Application | `cmdb_ci` | `version`, `repository` |
| `cmdb_ci_computer` | Computer | `cmdb_ci` | `model`, `assigned_to` |

### Relationships and dependency map

- `cmdb_rel_ci` stores directed relationships (`parent_id`, `child_id`,
  `rel_type`) between any two `cmdb_ci` records (with `CHECK (parent_id <> child_id)`
  and `UNIQUE (parent_id, child_id, rel_type)`).
- `GET /api/servidora/1/cmdb/graph/{id}?depth=3` traverses upstream and
  downstream edges with a cycle-safe bounded breadth-first walk (depth 1–5) and
  respects `cmdb_ci` read access.
- `POST /api/servidora/1/cmdb/relationships` and
  `DELETE /api/servidora/1/cmdb/relationships/{id}` require administrator or
  `agent` role.

### Idempotent file import (matching existing items)

- `POST /api/servidora/1/cmdb/import` (administrator or `agent` role) accepts a
  JSON payload with `format` (`csv` or `json`), optional `class` (default
  `cmdb_ci`), and `content` (raw CSV or JSON array).
- Each row is matched deterministically against existing `cmdb_ci` records in
  priority order:
  1. `serial_number` (exact match, non-empty)
  2. `asset_tag` (exact match, non-empty)
  3. `name` (case-insensitive match)
- Matched items are updated in place (no duplicates on re-import); unmatched
  items are inserted into the target CMDB class with auto-numbered `CI` IDs.

## Checks

- `internal/server/cmdb_test.go` verifies CMDB class inheritance, `CI` numbering,
  relationship CRUD, cycle-safe dependency graph traversal, idempotent CSV/JSON
  import & reconciliation, and non-agent/anonymous access checks (401/403).
