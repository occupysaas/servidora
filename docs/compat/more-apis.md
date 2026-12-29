# More compatible APIs: what works

Alongside the [Table API](table-api.md), Servidora implements four additional
ServiceNow-compatible REST API families in `internal/compat`. `api/openapi.json`
describes every operation and schema. [Decisions](decisions.md) 66 to 70 record
the choices made where public sources leave behavior open.

All `/api/now/*` paths also work with a version prefix (`/api/now/v1/...` and
`/api/now/v2/...`), and `/api/sn_sc/*` paths also work under `/api/sn_sc/v1/...`.

## Sources

Read on 2026-12-29, in our own words here:

- **Attachment API:** [Attachment API](https://www.servicenow.com/docs/r/api-reference/rest-apis/c_AttachmentAPI.html); [PySNC](https://github.com/ServiceNow/PySNC) (MIT, `1.2.1`) and [pysnow](https://github.com/rbw/pysnow) (MIT, `0.7.17`) for client request/response expectations.
- **Aggregate API:** [Aggregate API](https://www.servicenow.com/docs/r/api-reference/rest-apis/c_AggregateAPI.html), cross-checked with [API Evangelist's ServiceNow index](https://apis.io/providers/servicenow/).
- **Import Set API:** [Import Set API](https://www.servicenow.com/docs/r/api-reference/rest-apis/c_ImportSetAPI.html), cross-checked with [API Evangelist's ServiceNow index](https://apis.io/providers/servicenow/).
- **Service Catalog API:** [Service Catalog API](https://www.servicenow.com/docs/r/api-reference/rest-apis/c_ServiceCatalogAPI.html), cross-checked with [API Evangelist's ServiceNow index](https://apis.io/providers/servicenow/).

No code or documentation text was copied from ServiceNow.

## 1. Attachment API (`/api/now/attachment`)

| Method & Path | What it does |
|---|---|
| `GET /api/now/attachment` | List visible attachments (`sysparm_query`, `sysparm_limit` up to 10,000, `sysparm_offset`), with `X-Total-Count` and `Link` headers. |
| `POST /api/now/attachment/file` | Upload raw binary bytes (`table_name`, `table_sys_id`, `file_name` query parameters). Returns `201` and `Location`. |
| `POST /api/now/attachment/upload` | Upload via `multipart/form-data` (`table_name`, `table_sys_id`, optional `file_name`, file part `uploadFile` or `file`). Returns `201` and `Location`. |
| `GET /api/now/attachment/{sys_id}` | Metadata for one visible attachment. |
| `GET /api/now/attachment/{sys_id}/file` | Raw file bytes with sandboxed download headers (`Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`). |
| `DELETE /api/now/attachment/{sys_id}` | Delete an attachment (`204 No Content`). |

`sysparm_query` supports `sys_id`, `table_name`, `table_sys_id`, `file_name`,
`content_type`, `size_bytes`, `sys_created_by`, `sys_created_on`, and
`ORDERBY`/`ORDERBYDESC`. Files share storage and safety checks with S5 (up to
10 MiB, 100 files per record, blocking HTML/SVG/JavaScript and executable
binaries, and strict isolation of S5 internal files). `encryption_context` is
refused with `400`.

## 2. Aggregate API (`/api/now/stats/{table}`)

`GET /api/now/stats/{table}` computes `sysparm_count=true`, `sysparm_avg_fields`,
`sysparm_sum_fields`, `sysparm_min_fields`, and `sysparm_max_fields` over
records that match `sysparm_query` and that the caller may read.

- Supports `sysparm_group_by` (up to 10 fields, dot-walking up to 5 references,
  up to 10,000 groups), `sysparm_having` (`<agg>^<field>^<op>^<value>`), and
  `sysparm_display_value` (`false`, `true`, `all`).
- At least one aggregate parameter is required (`400` otherwise).
- Hidden fields are refused with `403` in filters, aggregates, grouping, and
  `HAVING`.

## 3. Import Set API (`/api/now/import/{table}`)

| Method & Path | What it does |
|---|---|
| `POST /api/now/import/{table}` | Synchronously insert or update one record in `{table}`. |
| `POST /api/now/import/{table}/insertMultiple` | Synchronously insert or update 1 to 1,000 records (`{"records": [...]}` or `[...]`). |
| `GET /api/now/import/{table}/{sys_id}` | Read the status and target link of a recorded import row (by row ID or target record ID). |

Rows run through Servidora's Table API validation, save rules, ACLs, and record
history without transform scripts. `sysparm_input_display_value` defaults to
`true`. Optional `sysparm_coalesce=<field1,field2>` or a payload `sys_id`
matches existing records and reports `inserted`, `updated`, `ignored`, or
`error` per row. A row with an error changes nothing and the others go on.

## 4. Service Catalog API (`/api/sn_sc/servicecatalog/...`)

| Method & Path | What it does |
|---|---|
| `GET /api/sn_sc/servicecatalog/catalogs` | List catalogs (Servidora's default catalog `00000000000000000000000000000001`). |
| `GET /api/sn_sc/servicecatalog/catalogs/{sys_id}` | Get one catalog. |
| `GET /api/sn_sc/servicecatalog/catalogs/{sys_id}/categories` | List active categories with visible items. |
| `GET /api/sn_sc/servicecatalog/categories/{sys_id}` | Get one active category. |
| `GET /api/sn_sc/servicecatalog/items` | List visible catalog items (`sysparm_text`, `sysparm_category`, `sysparm_catalog`, `sysparm_limit`, `sysparm_offset`, `X-Total-Count`). |
| `GET /api/sn_sc/servicecatalog/items/{sys_id}` | Get one visible item and its `variables`. |
| `POST /api/sn_sc/servicecatalog/items/{sys_id}/order_now` | Submit an immediate request (`sysparm_quantity`, `sysparm_requested_for`, `variables`). |
| `POST /api/sn_sc/servicecatalog/items/{sys_id}/add_to_cart` | Stage an item and validated answers in the caller's cart. `sysparm_requested_for` applies to the whole cart. |
| `GET /api/sn_sc/servicecatalog/cart` | View the caller's cart. |
| `POST /api/sn_sc/servicecatalog/cart/submit_order` | Submit all items in the caller's cart as one request and clear the cart. |
| `DELETE /api/sn_sc/servicecatalog/cart/{cart_id}/empty` | Empty the caller's cart. |
