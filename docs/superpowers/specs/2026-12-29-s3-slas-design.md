# S3: Service level targets

Status: built (2026-12-29).

## Goal

Track response and resolution service level targets on any table in the `task`
family (such as `incident`, `change_request`, `sc_task`, and `task`), with
business hours, holidays, pause/resume, warning thresholds, and exact behavior
across IANA time zones and daylight saving time transitions — verified
deterministically with an injected clock.

Contracts are out of scope.

## Decisions

### What happens to a running target when its definition changes

**Running targets keep a snapshot of their definition and schedule from the
moment they attached.**

When a target attaches to a task, Servidora stores an immutable JSON snapshot of
the target's name, type, duration, warning threshold, pause/stop/cancel
conditions, and schedule (time zone, weekly business windows, and holidays) on
the attached `task_sla` record.

Why:
- A service level target is a commitment made when the task entered its start
  condition. Changing a definition or schedule later must not retroactively
  breach or silently move deadlines on already-running targets, nor corrupt
  historical compliance reports (P1).
- Deleting or deactivating a definition stops new attachments while existing
  targets finish cleanly under their snapshotted rules.
- Deleting a schedule is refused (`409 Conflict`) while any definition still
  references it, so a schedule cannot be removed out from under active
  definitions.

### Attached targets are ordinary `task_sla` records

`records.task_sla` is registered in the table catalog (`link = true`) with
standard documented field names (`task`, `stage`, `active`, `has_breached`,
`start_time`, `planned_end_time`, `pause_time`, `end_time`,
`business_percentage`, `business_duration`, `business_pause_duration`,
`duration`, `pause_duration`) plus Servidora fields for target metadata and
warning state (`target_name`, `target_type`, `warning_reached`, `warning_time`,
`breached_at`, `timezone`).

Because `task_sla` is a table on the engine:
- Programs and P1 reports can query `/api/now/table/task_sla` with all standard
  filters, display values, and pagination.
- Task records show attached targets both in a dedicated **Service levels** tab
  (with live countdown/progress) and in **Related records**.
- Deleting a task cascades cleanly to its `task_sla` rows via `link = true`.
- Direct Table API creates, updates, and deletes on `task_sla` are refused with
  `409 Conflict` (like `sysapproval_approver`), and save rules are refused on
  `task_sla`, so compliance measurements cannot be forged.

### Schedules, time zones, holidays, and clock changes

Schedules live in `sla_schedules`, `sla_schedule_windows`, and
`sla_schedule_holidays`. A definition without a schedule runs 24×7 in UTC.

Calendar arithmetic in `internal/sla/schedule.go` uses Go's standard `time`
package with embedded `time/tzdata` and `time.Time.ZoneBounds()` to map each
local calendar day's business windows onto exact UTC intervals:
- **Spring-forward (missing hour):** non-existent wall times produce zero real
  seconds; windows spanning the transition lose the skipped hour; windows after
  the transition retain their full local duration.
- **Fall-back (repeated hour):** wall times that occur twice count both
  occurrences; windows after the transition shift by the new UTC offset.
- **Holidays:** evaluated in the schedule's local calendar date (supporting both
  single-date and annually recurring holidays) and contribute zero business
  seconds.
- **Inverse invariant:** for every `start` and positive duration `d`, letting
  `end = Add(start, d)`, `Elapsed(start, end) == d` holds across all weekends,
  holidays, time zones, and DST transitions.

### Target lifecycle and boundaries

Conditions (`start_condition`, `pause_condition`, `stop_condition`,
`cancel_condition`) reuse Servidora's strict encoded-query condition engine
(`records.CheckCondition` and `records.MatchesCondition`).

- **Attachment:** an active definition attaches to a task in its table family
  when `start_condition` matches, neither `stop_condition` nor
  `cancel_condition` already matches, and no active `task_sla` for that
  definition already exists on the task.
- **Condition precedence on update:** `cancel` → `stop` → `pause` → running.
- **Warning:** when `warning_percent` (1–99, default 75) is set, `warning_time`
  is `Add(segment_start, warning_duration - accumulated_business)` and
  `warning_reached` flips to `true` at `now >= warning_time`.
- **Breach:** `planned_end_time` is `Add(segment_start, target_duration -
  accumulated_business)`. Stopping at or before `planned_end_time` yields
  `stage = achieved`; passing `planned_end_time` (`now > planned_end_time`)
  while running marks `has_breached = true`, `breached_at = planned_end_time`,
  and `stage = breached`.
- **Pause/resume:** while paused, `planned_end_time` and `warning_time` are
  cleared, business elapsed stops, and pause durations accrue; on resume,
  deadlines are recomputed from the remaining business duration.
- **Background refresh & live read:** a periodic background tick refreshes
  active targets that have crossed warning or breach, and
  `GET /api/servidora/1/sla/tasks/{id}` projects live values at `Now()`.

Tasks that Servidora makes or changes itself, such as those of a request or a
cancelled change, are evaluated the same way: `tables.Service.After` runs after
every change of a record.

A target that wouldn't end within 20 years, because its schedule is hardly ever
open, is refused when the target or the schedule is saved.

### Access

- Only administrators manage schedules (`/api/servidora/1/sla/schedules`) and
  definitions (`/api/servidora/1/sla/definitions`).
- Agents can read all `task_sla` records; other signed-in users can read
  `task_sla` records for tasks they opened (`task.opened_by=javascript:gs.getUserID()`).
- `GET /api/servidora/1/sla/tasks/{id}` returns `404` if the caller cannot read
  the task (never revealing whether a task exists). It follows the read rules of
  the fields of `task_sla`: names and time zones are left out one by one, and how
  far a target is comes only if all its fields may be read, because each follows
  from the others.

## Checks

- `internal/sla/schedule_test.go`: 24×7, weekly windows, multi-window merging,
  holidays (single, annual, leap day, timezone-boundary), half-hour/45-min time
  zones, DST spring-forward, DST fall-back, midnight DST, and `Add`/`Elapsed`
  inverse invariants.
- `internal/sla/calc_test.go`: deterministic set-clock state machine tests for
  response & resolution targets, warning boundaries, breach boundaries, multiple
  pause/resume cycles, start-paused, cancel/stop precedence, and snapshot
  immutability.
- `internal/server/sla_test.go`: full HTTP + PostgreSQL integration tests with a
  set clock covering admin/non-admin/anonymous access checks, schedule &
  definition CRUD, incident response/resolution lifecycle across DST and
  holidays, definition-change snapshot isolation, Table API tamper refusal, and
  task cascade deletion.
- `web/src/sla/format.test.ts` and `web/e2e/slas.spec.ts`: unit and browser
  tests for formatting, admin management, and the task Service levels tab.
