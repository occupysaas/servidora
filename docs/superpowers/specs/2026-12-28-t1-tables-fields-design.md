# T1: Tables and fields

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

An administrator defines tables and fields while the server runs. Records come with T3,
extended tables with T2 and pages with T8.

## Design

The approach comes from the [engine study](2026-12-28-f3-engine-study-design.md): tables and
fields are rows in a catalog, and each has a real table or column named after its number.

- **`internal/store/migrations/0002_tables.sql`** has the catalog. The records' own tables
  are in the schema `records`, away from Servidora's own.
- **`internal/tables`** reads and changes it. Servers remember the catalog and ask only for
  its revision number, which each change raises.
- **Nothing is ever taken away.** So a request can go on with the catalog it started with.
- **Changes run one after another,** each in one transaction for the catalog and the table.
  A change that waits a second for busy tables gives up, and tries five times in all.
- **A change also builds the index it needs,** and the next change waits for that. This takes
  well under a second for a million records. With many millions, other changes to tables may
  be asked to try again. Saving records goes on.
- **Whoever waits for a change asks again every 50 ms,** and doesn't wait in the database.
  Building an index waits for all who wait there, so the first version could block itself.
  `TestChangesAtOnce` found that.
- **Indexes for references** are built after the change, while people go on saving. Without
  one, deleting a record would read every table that can point to it. What is
  left half built is finished by the next change, or within a minute.

| Type | Column | Settings |
|---|---|---|
| `text` | `varchar(n)` | `maxLength`, 255 if left out |
| `number` | `numeric(18, decimals)` | `decimals`, 0 if left out |
| `date` | `date` | |
| `date_time` | `timestamptz` | |
| `yes_no` | `boolean`, no if left out | |
| `choice` | `varchar(100)` | `choices`, in order |
| `reference` | `uuid`, checked by the database | `table` |
| `journal` | none | T3 keeps the entries in a table of their own |

Mandatory fields are checked when a record is saved, not by the database. So a field can
become mandatory while older records lack it.

## Limits

| What | Limit | Why |
|---|---|---|
| Tables | 1,000 | Each server keeps the whole catalog in memory. |
| Fields and choices of all tables | 20,000 and 100,000 | The same. |
| Fields of a table | 400 | PostgreSQL allows 1,600 columns, but a row's fixed part must fit in 8 KB: 400 long texts take 18 bytes each there. |
| Name | 80 characters | Long enough for imported names, short enough for a list. |
| Label, choice | 100 characters | They must fit in a form. |
| Choices of a field | 1,000 | More belong in a table of their own, with a reference. |
| Text | 100,000 characters | A request can have 1 MB. |
| Number | 18 digits, 9 after the point | Fits a program's 64-bit whole number. |

## Checks

- Each type gets the right column, and 25 kinds of wrong field are refused without a trace.
- A longer text doesn't rewrite the table.
- Two servers see each other's changes, and eight changes at once all arrive.
- A change waits for a long report without failing, and an unfinished index is repaired.
- Only administrators can use the operations.
