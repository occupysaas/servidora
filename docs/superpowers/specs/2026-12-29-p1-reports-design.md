# P1: Reports and a dashboard

Status: built (2026-12-29).

## Goal

Provide declarative reports and dashboards across any table on Servidora's table
engine — covering open work, age, volume over time, and service level targets
met (built on S3's `task_sla` records) — with strict row- and field-level access
enforcement, safe parameterized aggregation queries, CSV export, and accessible
responsive visualizations.

Scheduled reports are out of scope.

## Decisions

### Whether SalesCompel's reports fit

**Build Servidora's own declarative report and dashboard engine on top of
Servidora's table engine (`internal/tables`, `internal/records`, `internal/access`).**

Why:
- Like F3 found for the table engine, SalesCompel's reporting layer assumes
  Salesforce's multi-tenant object model, SOQL query language, and sharing rules
  without table inheritance (`task` → `incident`, `change_request`, `sc_task`),
  Servidora's encoded-query conditions, or `task_sla` records.
- Building `internal/reports` directly on `internal/records`'s SQL builder lets
  every report reuse the exact same table join chains, choice-label inheritance,
  reference display resolution, encoded-query parser, and `access.Person`
  row/field checks — with zero duplicated access logic.

### Declarative report model

A report specifies:
- `table`: any table in the catalog that the caller can read.
- `query`: optional Servidora encoded-query filter (strict mode; `ORDERBY` and
  unreadable fields are refused).
- `chartType`: `number`, `bar`, `line`, `donut`, or `table`.
- `aggregate`:
  - `count`: number of matching records.
  - `sum`, `avg`, `min`, `max`: aggregated over a readable `number` field
    (`metricField`).
  - `percent`: percentage of matching records that also satisfy `targetQuery`
    (e.g., `table = "task_sla"`, `query = "stage!=cancelled"`,
    `targetQuery = "has_breached=false"` for targets met).
- `groupBy`: optional readable field (including dot-walked references such as
  `task.assignment_group`, excluding `journal`).
- `bucket`:
  - `value`: group by field value (default).
  - `day`, `week`, `month`: chronological UTC date/time buckets on `date` or
    `date_time` fields (volume over time).
  - `age`: deterministic age bands relative to the server's clock (`lt_24h`,
    `1_3d`, `3_7d`, `7_30d`, `gt_30d`, plus `future`/`empty` when present) on
    `date` or `date_time` fields.
- `sort`: `value_desc`, `value_asc`, `label_asc`, or `label_desc`.
- `limit`: `1..100` groups (default `25`).

Each returned group includes a `drillQuery` so clicking a bar, slice, point, or
row opens the matching records directly in `/records/{table}?query=...`.

### Access control, safety, and determinism

- **Strict row-level and field-level enforcement:** Every aggregation query
  filters by `permit(table, "a", Read)`, rejects unreadable tables (`403`),
  rejects unreadable fields in `query`, `targetQuery`, `groupBy`, or
  `metricField` (`403`), and masks unreadable reference targets to empty so
  neither their IDs nor their titles ever leak.
- **Zero SQL injection:** Physical table and column names come exclusively from
  the catalog (`t.SQL()`, `f.Column()`); all filter values, timestamps, and
  limits are bound as PostgreSQL parameters.
- **Guards:** Every execution runs in a read-only transaction with
  a limit of 10 seconds and a hard group cap (`limit <= 100`).
  Dashboard execution runs all widgets inside one `REPEATABLE READ` snapshot
  transaction so KPI cards and breakdowns on the same dashboard always agree. The
  10 seconds are for all of them together.
- **Mixed-access shared dashboards:** If a shared dashboard contains a widget on
  a table or field the viewer cannot read, that single widget returns
  `forbidden: true` without the report or its data, and the rest still works. The
  same viewer doesn't find that report in lists either, because a filter alone can
  tell what a field contains.
- **Sharing boundaries:** Personal reports and dashboards belong to one user
  (invisible — `404` — to everyone else). Shared (`user_id IS NULL`) reports and
  dashboards can only be created, changed, or deleted by administrators, and
  shared dashboards can only reference shared reports. Changes to shared reports
  and dashboards are recorded in `admin_log`. If a shared report becomes personal,
  other people's dashboards keep an empty place for it.
- **Defaults:** Each person can have one default dashboard, and everyone shares one.
  A person's own opens first.
- **CSV export safety:** CSV exports (`GET /reports/{id}/export` and
  `POST /reports/export`) enforce the same access rules and neutralize formula
  injection on text cells beginning with `=`, `+`, `-`, `@`, tab, or CR.
- **Deterministic clock:** Age buckets and relative date scripts
  (`javascript:gs.daysAgoStart(...)`) use Servidora's injectable `Config.Now`
  clock so tests never rely on wall-clock timing.

### UI and seeded operations dashboard

- Built with zero third-party chart dependencies (hand-crafted responsive SVG
  and semantic CSS using Servidora's `--bg`/`--ink`/`--accent`/`--selected-rule`
  palette) so dark/light themes, RTL (`he`), forced colors, phone viewports, and
  `check:licenses` all pass cleanly.
- Migration `0027_reports.sql` seeds a shared default **Operations dashboard**
  with reports covering open work, open work by priority, open work age, daily
  work volume, service level targets met, targets met by type, targets by stage,
  and open incidents by state.

## Checks

- `internal/reports/csv_test.go`: CSV serialization and formula-injection
  neutralization unit tests.
- `internal/server/reports_test.go`: full HTTP + PostgreSQL integration tests
  with a deterministic set clock covering anonymous/non-admin/agent/admin access
  control, row-level and field-level isolation, unreadable reference masking,
  open work / age / volume / targets-met (`task_sla`) aggregations, custom
  tables, `sum`/`avg`/`min`/`max`/`percent`, ad-hoc preview, saved report &
  dashboard CRUD, mixed-access shared dashboards, CSV export, `admin_log`
  entries, and validation/limits.
- `web/src/reports/format.test.ts` and `web/e2e/reports.spec.ts`: unit and
  Playwright browser tests (desktop + phone, dark + light, `en` + `he` RTL)
  verifying `axe-core`, `target-size`, and alignment with 0 violations.
