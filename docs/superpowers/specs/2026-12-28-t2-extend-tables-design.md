# T2: Tables that extend another

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

A table can add fields to another, as incidents add fields to tasks. Its records are in
both lists. Servidora brings a task table along, and people and groups to assign tasks to.

## Design

- **Each table keeps its own fields in its own database table,** as the
  [engine study](2026-12-28-f3-engine-study-design.md) decided. The topmost one also has
  the id, the class and who changed the record when. The others share its id.
- **The list of all tasks reads one database table.** It doesn't look at those that extend
  it. The list of incidents joins the two.
- **A change is one change,** whichever table it goes through. It locks the topmost record
  first, so changes through different tables wait for each other.
- **A field name means one field in every record.** A new field is refused if a table above
  or below has one with its name. Tables beside each other may use the same name.
- **People are the accounts.** `sys_user` reads and writes the table `users`, with name,
  email and whether the account is active. Nothing else of it is a field.
- **Numbers** come from a sequence of the database.

| What | Limit | Why |
|---|---|---|
| Tables above another | 5 | Each adds a join. |
| Fields with those above | 800 | An answer has up to two columns for each, and PostgreSQL allows 1,664. |

## Speed

On a developer's computer that was busy with other work, with 600,000 tasks, of which
200,000 were in each of three tables that extend `task`:

| Request, 100 records | Time |
|---|---|
| All tasks, stored and shown values | 22 ms |
| All of one kind, stored and shown values | 49 ms |
| Active tasks, newest first | 9 ms |
| Active ones of one kind with a priority, newest first | 30 ms |
| By the name of the person | 4 ms |
| By number | 1 ms |
| Page after 190,000 records of one kind | 146 ms |

## Checks

- Records are created, changed, found and deleted through their own table and those above.
- Deleting a record empties fields that point to it in every table of the family.
- A change through another table that changes nothing isn't a change.
- Nobody becomes an administrator through a record, and a deactivated person is signed out.
