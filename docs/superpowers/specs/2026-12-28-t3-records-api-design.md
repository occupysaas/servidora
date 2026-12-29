# T3: Records API, compatible with the Table API

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

Programs written for ServiceNow's Table API create, read, change, delete and list records
of any table. [What works](../../compat/table-api.md) has the operators and the sources.

## Design

- **`internal/records`** has the operations. `query.go` reads an encoded query,
  `columns.go` finds what a name leads to, `filter.go` writes SQL, `read.go` and `write.go`
  use it, and `values.go` checks values.
- **What people type never becomes SQL.** Names are looked up in the catalog and replaced by
  numbers. Values are parameters.
- **Lists are sent while they are read,** so 10,000 long records don't fill the server's
  memory. If reading fails halfway, the connection breaks, and the program can't take the
  part for the whole.
- **A list first finds the page's records and then reads them.** Before that, a page after
  290,000 records took 3 seconds. Now it takes about 50 ms.
- **The count and the page come from one moment,** and a query ends after 60 seconds.
- **A change locks its record.** Changes at the same moment run one after another.
- **Journal entries** are in `journal_entries` and go away with their record.
- **`X-HTTP-Method-Override` works for `POST` only.** The protection against requests from
  other sites lets `GET` through, so a `GET` must never change anything.

## Access

Until T4, only administrators can use records. A program sends an email address with an API
token as the password.

## Speed

On a developer's computer that was busy with other work, with 300,000 tasks, 20,000 people
and 100 records in a page:

| Request | Time |
|---|---|
| First page, stored and shown values | 22 ms |
| Sorted by number, without an index | 52 ms |
| Page after 290,000 records | 51 ms |
| Sorted by what the caller is called | 360 ms |
| 10,000 records, stored and shown values | 580 ms |

## Checks

- About 60 queries find the right records, and what isn't supported is refused.
- Each type is written and read back, in all three forms.
- Ten changes at once all arrive, and 10,000 records arrive whole.
- Nobody but an administrator gets in, and a `GET` can't be turned into a change.
