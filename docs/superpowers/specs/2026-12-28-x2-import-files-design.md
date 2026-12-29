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
a field of a record that is there already, and an entry of a journal isn't added
twice. The page puts `sys_id` first, and the others in the order of the file.

Group members and the like are found by all their references together, so all of
them have to be marked. If the IDs in a row belong to another record than the one
that was found, the row is refused. Imports into the same table wait
for each other row by row, so that two at once don't make a record twice.

### How references between files are matched

A value in a reference field is, in this order: the ID of a record, what an
imported file called a record, its email address or number, or its name. Import
what is pointed to first. Otherwise, the row is reported, and importing the file
again after that completes it.

### Large files

A file has up to 10 MiB and 50,000 rows. One request goes on for about 8 seconds
and says where to go on, and the page sends the next one and shows how far it is.
The check tries the first rows, up to 50, in a transaction that is then rolled
back. It uses up numbers, as any record that isn't saved in the end does.

### Safety

- The administration log says who imported how many records into which table. If
  that can't be written after the rows are saved, the server's own log has it. An
  error would make people import the same rows again.
- Only administrators import. Files can't contain roles or approvals. They can
  put people into groups, which gives them the roles of the group.
- Files are read in memory and never stored or logged.
- There is no connection to a ServiceNow site (out of scope).

## Checks

- `internal/server/imports_test.go`: access, suggestions, a check that saves
  nothing, kept IDs, all ways to find references, a second import, the history,
  and files that can't be read.
- `web/e2e/imports.spec.ts`: the page on a computer and a phone.
