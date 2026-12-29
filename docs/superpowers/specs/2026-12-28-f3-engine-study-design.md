# F3: Table engine study

Status: done (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both, with the results.

## Questions

1. Does Servidora start from SalesCompel's engine or write its own?
2. How is a table that extends another stored?
3. What of Salesforce's model must stay behind?
4. Which sibling project gives F4 its skeleton?

## What was done

- [x] Read SalesCompel's `metadata`, `records` and `policy` packages at commit `649ab6d376908ef25fe4197d4739cddf0e2c98f0`.
- [x] Measured three ways to store an extended table, with a million rows in each.
- [x] Built a small engine, where tables are data, on the chosen way, and tested it.
- [x] Compared SalesCompel and Gidora (commit `8fbdf5e2f5da44d9308af10e8fd3e19bff8441af`) as the skeleton.

The code, how to run it and the figures are in [`spikes/engine`](../../../spikes/engine/README.md).
The decisions are in [`docs/compat/decisions.md`](../../compat/decisions.md).

## 1. Write our own engine, and copy the parts that fit

SalesCompel's engine works, but it is Salesforce's model all the way through:

- `records` imports 16 of SalesCompel's packages directly, and 22 in all.
  These include SOQL, formulas, workflow, approvals and duplicate rules.
- About 780 lines outside tests in the three packages name leads, opportunities,
  campaigns, quotes, territories or people.
- Every table has a tenant in its key and row security, and every record id starts
  with a prefix for its object. Custom names end in `__c`.
- Nothing in it lets one object extend another. That would change its catalog, its
  record writer and its query compiler, which is most of what we would be copying it for.

These parts fit and are worth copying in T1 and T3, with the commit recorded:

- `fieldtype`: exact decimals, dates and automatic numbers. It imports nothing else.
- The way `metadata` builds a column from a field's definition, and its limits.
- One transaction for the change to the table and to the catalog, with a revision
  number, a lock that puts changes in a queue, and a short wait for busy tables.
- Physical names that come from the catalog, never from what a person typed.
- The named stages of a save, for T7.

## 2. Joined tables

A record has a row in its own table and one in each table above it, under the same id.
The top table says which table the record belongs to.

| | Joined | One wide table | Separate tables |
|---|---|---|---|
| A list of all tasks | Reads one table | Reads one table | Unites every table |
| A list of incidents | One join | No join | No join |
| Add a shared field | One table | One table | Every table and the view |
| "Any task" as a reference | The database checks it | The database checks it | The database can't check it |
| One id across the family | The database checks it | The database checks it | The database can't check it |
| Limit | 1,600 columns for each table | 1,600 for the whole family, and dropped ones count | 1,600 for each table |
| An index on a shared and an own field together | Not possible | Possible | Possible |

Separate tables are out: comments, files, approvals and history all point at "any task".

One wide table is out because of the column limit: H3 needs a large family of
configuration item types, and people add and drop fields for years. Joined tables have
that limit too, but each table has its own. Only fields of the top table, which all share,
use up the top table's. So those need care: T1 should warn well before the limit.

Joined tables were slower than one wide table, by about 2 ms at most for a page of a list:
2.2 ms against 0.4 ms for the newest 50 open incidents of a category. Counting incidents
by a shared and an own field together took 44 ms against 15 ms. Both are fast enough for
a page. The newest 50 of a table with a tenth of the family's records took 0.8 ms. That
grows as a table's share shrinks, because the database looks through the others' records
first. T3 can add a condition on the class, which has an index. **Look again if** T6 or P1 finds a common list that isn't. The way out
is to keep a copy of the shared field in the table below, for the index.

Rules that follow for T1 and T2:

- **A field name is used once from the top table down to any table.** A table can't add a
  name that a table above or below it has. Tables beside each other can use the same name,
  for different fields.
- **Adding a field takes 5 to 15 ms** at a million rows, empty or with a fixed default.
- **Never add a field with a default that differs for each row,** such as a new id, in one
  step. That rewrote the table and took 4 to 9 s. Add it empty, then fill it in batches. A
  default with one value for all rows, such as the current time, is fast.
- **Build indexes concurrently,** outside the transaction that adds the field (0.2 to 0.4 s).
- **Give up on a busy table after a second and try again.** While a report held the table
  for 3 s, saves waited 1 s at most, and the field arrived at the third try.
- **A table's parent can't change later,** as T2 already says.

## 3. What stays behind

Tenants, record ids with a prefix and 15 or 18 characters, `__c` and `__r` names, SOQL and
SOSL, profiles and sharing, record types, roll-up fields, and the standard sales objects.

Record ids are 16 bytes, written as 32 hexadecimal digits. New ones are UUIDs of version 7,
which are in order of time. Imported records keep theirs. T3 confirms this against the
Table API's documentation, and decides what to do with an imported id of another form.

## 4. Gidora gives F4 its skeleton

- It serves one company, as Servidora does. SalesCompel's tenants reach 1,008 of its files.
- Its packages for storage, sign-in, mail and access use almost nothing of the issue tracker.
- Both use Go, PostgreSQL and Vue, so SalesCompel's record pages can still be copied in T6.

## Not shown

- Speed with access rules (T4), which add conditions to every query.
- More than one join under load, or more than 20 fields for each table.
- Changing a field's type, and dropping fields.
