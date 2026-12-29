# X2: Import from exported files

Status: ready for review (2026-12-28).

## Goal

Administrators bring a customer's own exported CSV or JSON files into any table:
match columns with fields, check, import with a report for each row, and import
the same file again without duplicates.

## Decisions

### Every row is saved like a request to the Table API

`internal/imports` gives each row to `records.Service`, in a transaction of its
own. So the checks of values, choices and references, access rules, save rules,
numbers, the history, and what follows from a change (requests, changes) all
count. A row that fails is reported and doesn't stop the others.

### Which record a row is

People mark the columns that say it, the best one first. For each of them, in
their order, Servidora looks for:

1. the record with this ID, if the column is `sys_id`,
2. the record that an earlier file called this (`import_keys`, `0015_imports.sql`),
   if the column doesn't go into a field, or
3. the only record with this value in the column's field.

If nothing is found, the row becomes a new record. It keeps its `sys_id`, so that
addresses and other programs that have it still find it. Empty values don't empty
a field of a record that is there already.

### How references between files are matched

A value in a reference field is, in this order: the ID of a record, what an
imported file called a record, its email address or number, or its name. Import
what is pointed to first. Otherwise, the row is reported, and importing the file
again after that completes it.

### Large files

A file has up to 10 MiB and 50,000 rows. One request goes on for about 8 seconds
and says where to go on, and the page sends the next one and shows how far it is.
The check tries the first 50 rows in a transaction that is then rolled back.

### Safety

- Only administrators import. Files can't give roles or approvals.
- Files are read in memory and never stored or logged. The administration log
  says who imported how many records into which table.
- There is no connection to a ServiceNow site (out of scope).

## Checks

- `internal/server/imports_test.go`: access, suggestions, a check that saves
  nothing, kept IDs, all ways to find references, a second import, the history,
  and files that can't be read.
- `web/e2e/imports.spec.ts`: the page on a computer and a phone.
