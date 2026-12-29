# S1: Incidents

Status: ready for review (2026-12-28).

## Goal

Define `incident` as a first-class IT help desk table on Servidora's table engine
— extending `task` with `INC` auto-numbering, states, impact, urgency, priority
lookup, access rules, and saved lists — with **no code path in Go that knows
what an incident is**.

## Decisions

### States

`incident` has its own choices for the field `state` that it inherits from
`task`, as changes do. Programs also know the state as `incident_state`, which
the documentation of the Table API shows. The two follow each other, and people
see only `state`. If a program sends both and they differ, `state` counts. The values 1, 6 and 7 are documented; the others are assumed.

`active` is false for closed and cancelled incidents. Closing an incident by
`active` alone sets the state to Closed, and opening it again to In progress.
When and by whom an incident was resolved and closed is filled in, and emptied
when it is opened again. All of this is data: lookups and save rules (T7).

| Value | Label |
|---|---|
| `1` | New |
| `2` | In progress |
| `3` | On hold |
| `6` | Resolved |
| `7` | Closed |
| `8` | Cancelled |

### Priority table (Impact × Urgency → Priority)

Mapped directly onto `task.priority` (`1=Critical, 2=High, 3=Medium, 4=Low`) via
generic, data-driven `field_lookups` rows (zero incident-specific Go code):

| Impact \ Urgency | `1` (High) | `2` (Medium) | `3` (Low) |
|---|---|---|---|
| **`1` (High)** | `1` (Critical) | `2` (High) | `3` (Medium) |
| **`2` (Medium)** | `2` (High) | `3` (Medium) | `4` (Low) |
| **`3` (Low)** | `3` (Medium) | `4` (Low) | `4` (Low) |

Defaults: `impact=3`, `urgency=3` → `priority=4` (Low) unless set higher.
If a request explicitly sets `priority`, the explicit value is respected; if
`impact` or `urgency` changes on update without an explicit `priority`, the
lookup recalculates `priority` automatically inside the same transaction.

A priority that someone chooses is kept, if it is another one than before. It is
worked out again when the impact or the urgency changes.

### Generic `field_lookups` engine primitive

Instead of adding any incident-only code path, `0014_incident.sql` introduces a
small generic `field_lookups` table (`table_id`, `match_values jsonb`,
`target_field`, `target_value`, `position`) loaded by `tables.Catalog` and
evaluated generically on any table's save in `internal/records/derive.go`, in turns with the save rules, so that the history and the code that follows changes see what they set. Any
future table (such as `change_request`, `problem`, or user-defined tables) can
use the same mechanism without touching Go code.

### Access rules

- Any signed-in person (`role_id IS NULL`) may `create` an incident and `read`
  incidents where `caller_id=javascript:gs.getUserID()` or
  `opened_by=javascript:gs.getUserID()`.
- Users with the `agent` role may `read`, `create`, and `write` all incidents
  (and read/write `work_notes`, inherited from `task`).
- Only administrators may `delete` incidents.

### Saved lists

Seeded on `incident` so the T6 forms & lists UI exposes a ready-to-use service
desk immediately: `Open incidents`, `Critical and high incidents`,
`Unassigned incidents`, `My open incidents`, and `Incidents opened by me`.

## Checks

- `internal/server/incident_test.go` verifies `INC` numbering, inheritance into
  `task`, all 9 cells of the Impact × Urgency → Priority matrix (on create,
  update recalculation, and explicit override), caller/agent/admin access checks
  (including hidden `work_notes` and cross-user isolation), and saved lists.
