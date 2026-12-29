# X1: More compatible APIs

Status: built (2026-12-29).

## Goal

Add the four ServiceNow-compatible REST API families that customer integrations,
sync bridges, reporting scripts, and unmodified open-source clients call most
often alongside the Table API (T3), reusing Servidora's existing storage,
validation, catalog, request, approval, and access-control engines:

1. **Files — Attachment API** (`/api/now/attachment`)
2. **Totals — Aggregate API** (`/api/now/stats/{table}`)
3. **Import tables — Import Set API** (`/api/now/import/{table}`)
4. **The service catalog — Service Catalog API** (`/api/sn_sc/servicecatalog/...`)

All `/api/now/*` endpoints also work under `/api/now/v1/` and `/api/now/v2/`,
and `/api/sn_sc/*` endpoints also work under `/api/sn_sc/v1/`. All error
responses follow Decision 19 (`{"error": {"message", "detail"}, "status": "failure"}`).

Scripts and plugins (such as server-side Transform Map scripts or Scripted REST
APIs) remain out of scope.

## Decisions

### Order of APIs

Ranked by what external integrations and unmodified ServiceNow clients call
alongside the Table API:

1. **Attachment API first:** directly exercises S5 (`record_attachments` /
   `record_attachment_data`) and is built into unmodified clients (`PySNC`
   `GlideRecord.add_attachment` / `get_attachments`, `pysnow` `Attachment`).
2. **Aggregate API second:** dashboards, monitoring probes, and reconciliation
   jobs compute `count`, `avg`, `sum`, `min`, and `max` (optionally grouped and
   filtered with `HAVING`) without streaming thousands of records.
3. **Import Set API third:** CMDB discovery, HR/asset feeds, and monitoring
   bridges push single or batched JSON rows synchronously into tables with
   coalesce matching and per-row status reporting.
4. **Service Catalog API fourth:** portals, chatbots, and automation browse
   catalogs, categories, and items (with their questions as `variables`) and
   place orders via `order_now` or the cart (`add_to_cart` / `submit_order`).

### Attachment API (`/api/now/attachment`)

- Reuses S5's PostgreSQL tables (`record_attachments` and
  `record_attachment_data`), filename/path-traversal validation, content
  sniffing (blocking HTML, SVG, JavaScript, and ELF/PE/Mach-O binaries), 10 MiB
  file size cap, 100-file-per-record cap, and sandboxed download headers
  (`Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`,
  `Content-Security-Policy: default-src 'none'; sandbox`).
- **Internal file isolation:** S5 internal files (`internal = true`) are
  visible, downloadable, and deletable only to staff who can read/write
  internal notes on that record. Requesters never see internal files in
  `GET /api/now/attachment` and receive `404` on direct access by `sys_id`.
  Uploads through `/api/now/attachment/file` and `/api/now/attachment/upload`
  always create non-internal attachments (`internal = false`).
- **Row-level ACLs across tables:** `GET /api/now/attachment` computes per-table
  read and internal-read predicates in one read-only `REPEATABLE READ`
  transaction so `X-Total-Count`, `Link` pagination headers, and results never
  reveal attachments on unreadable records.
- **Fail-closed on unsupported security options:** sending `encryption_context`
  returns `400` rather than silently ignoring it.

### Aggregate API (`/api/now/stats/{table}`)

- Reuses `internal/records`'s encoded query parser, reference dot-walker, SQL
  filter builder, and row/field-level ACL checks in a `REPEATABLE READ`
  read-only transaction with a 60-second statement timeout.
- Requires at least one aggregate parameter (`sysparm_count=true` or one of
  `sysparm_avg_fields`, `sysparm_sum_fields`, `sysparm_min_fields`,
  `sysparm_max_fields`); otherwise returns `400`.
- Enforces field-level `read` ACLs on every aggregated, grouped, filtered, and
  `HAVING` field: hidden fields return `403` so values cannot be inferred via
  aggregates or grouping.
- Refuses non-numeric fields for `avg`/`sum`, journal fields for any aggregate
  or grouping, more than 10 group-by fields, and grouped results exceeding
  10,000 groups (refused with `400` rather than silently truncated).

### Import Set API (`/api/now/import/{table}`)

- Runs synchronously directly into `{table}` through `records.Service.Save` and
  `records.Service.Import`, honoring all field checks, save rules, record
  history, and table/field ACLs (no server-side transform scripts).
- `POST /api/now/import/{table}` accepts one JSON object;
  `POST /api/now/import/{table}/insertMultiple` accepts either
  `{"records": [...]}` or a JSON array `[...]` of 1 to 1,000 rows (up to 10 MiB)
  and processes each row in its own transaction so one invalid row reports
  `status: "error"` without aborting valid rows.
- Supports `sysparm_input_display_value` (defaulting to `true` for Import Set
  callers) and optional `sysparm_coalesce=<field1,field2>` or payload `sys_id`
  matching to produce `inserted`, `updated`, `ignored` (when no field changed),
  or `error`.
- Records each import run in `compat_import_rows` with a sequential
  `import_set` number (`ISET0000001`, …) via migration `0025_compat_apis.sql`,
  backing `GET /api/now/import/{table}/{sys_id}` (enforcing `records.Readable`
  on the target record).

### Service Catalog API (`/api/sn_sc/servicecatalog/...`)

- Exposes Servidora's single default catalog under the deterministic `sys_id`
  `00000000000000000000000000000001`, active categories from `sc_category`, and
  visible items from `sc_cat_item` (applying Q1's active-category and item-role
  visibility rules; never exposing internal fulfillment steps or approval rules).
- Maps `catalog_questions` to ServiceNow-shaped `variables` (omitting inactive
  choices).
- `POST /api/sn_sc/servicecatalog/items/{sys_id}/order_now` and the cart flow
  (`POST .../add_to_cart`, `GET .../cart`, `POST .../cart/submit_order`,
  `DELETE .../cart/{cart_id}/empty`, backed by `compat_catalog_cart` in
  `0025_compat_apis.sql`) call the exact same `requests.Service.Place` transaction
  as `POST /api/servidora/1/requests`, so Q2 tasks and Q3 approvals trigger
  identically.

## Code areas

- `internal/store/migrations/0025_compat_apis.sql`: `compat_import_set_seq`,
  `compat_import_rows`, `compat_catalog_cart`.
- `internal/journal`: export S5 attachment validation and access helpers.
- `internal/records`: share `/api/now/` sub-mux, export `Refuse`, `PermitSQL`,
  `Summary`, and `Aggregate`.
- `internal/requests`: extract `Place` and `ValidateItemAnswers`.
- `internal/compat`: HTTP handlers, query/having parsers, response builders, and
  routing for Attachment, Aggregate, Import Set, and Service Catalog APIs.
- `api/openapi.json` & `internal/server/server_test.go`: full OpenAPI 3.1
  contract parity.

## Checks

- `internal/compat/compat_test.go`: unit tests for attachment encoded queries,
  `sysparm_having` parsing, and catalog variable/quantity coercion.
- `internal/server/compat_test.go`: end-to-end tests against PostgreSQL 18 for
  all four APIs, including negative ACL tests (unauthorized reads/writes,
  hidden-field aggregate probes, S5 internal file isolation, role-restricted
  catalog items, cross-user cart isolation) and versioned URL aliases.
- `compat/clients/test_pysnc.py` & `compat/clients/test_pysnow.py`: unmodified
  `pysnc` and `pysnow` compatibility tests for attachments, stats, and imports.
