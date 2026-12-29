# T4: Roles, groups and rules

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

Administrators say who may read, create, change and delete which records, and who may read
and change which fields. The same check holds for everything that reads records.

## Rules

- A rule belongs to a table and an action. It can name a role and a condition, such as
  `opened_by=javascript:gs.getUserID()`.
- **Without a rule that fits, there is no access.** Rules only allow.
- A table without rules for an action uses those of the table that it extends.
- A rule about a field limits it: only who has such a rule can read or change the field.
- Administrators may do everything.
- **People, groups, members and roles can only be changed by administrators.** Rules can't
  allow it, and the check ignores such a rule even if it is in the database.
- Someone's role comes from themselves or from a group that is active.

## Design

- **`internal/access`** knows a person's roles, and answers which records and fields they
  may use. Lists, search, reports and email will ask it too.
- **The database leaves out what someone can't read,** so counts, pages and sorting are
  right and nothing has to be removed later. A rule's condition becomes part of the query.
- **Names that follow references** find nothing where the person can't read the record on
  the way. The name of a record is only shown to who can read it.
- **A condition is strict.** A query leaves out a condition on a field that doesn't exist.
  In a rule that would allow more than was meant, so saving the rule is refused. So is a
  value that a field of the type can't have. If a rule
  can't be read later, it allows nothing and the request fails.
- **A new record is checked after it was written and before it is saved,** so that
  conditions also see the values that Servidora filled in.
- **An answer doesn't tell whether a hidden field was different.** Who can neither read nor
  change a field can't send it. If someone can change it but not read it, every value that
  they send counts as a change.
- **References can only point to records that the person can read.** For others the answer is
  the same as for records that don't exist.
- **A role that rules name can't be deleted.** A field without its rule would be free for
  everyone.

## Checks

- Each way to read, by someone who isn't allowed: lists, counts, single records, chosen
  fields, names that follow references, shown values, filters, sorting and what a change
  answers.
- Each way to write, for records and fields.
- Six tables that give rights can't be changed by others, even with a rule in the database.
- 17 kinds of wrong rule are refused, and the old rules stay.

## Speed

With 400,000 tasks in two tables and 5,000 people, a page of 100 took 4 to 100 ms for most
lists. A list of all tasks with shown values took up to 370 ms. The slowest took 0.8 s: a list
with two rules in which nothing was found. All conditions of a table's rules are tested
together, because one test for each took 2.9 s there.
