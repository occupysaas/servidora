# S2: Groups and assignment

Status: built, for review (2026-12-29).

## Goal

A task that nobody has gets to the right group by itself.

## What was there already

Groups, their members and their managers are records (T2, T4). Every task has an
assignment group and an assigned person. Save rules (T7) can fill in a field.

## Decisions

### Do SalesCompel's assignment rules fit?

The idea does, the code doesn't. There, too, the first entry that fits decides.
But its code is for Salesforce's leads and queues, at commit
`649ab6d376908ef25fe4197d4739cddf0e2c98f0`. Nothing was copied.

### Why not save rules?

With save rules, the last one that fits wins, each needs its opposite conditions,
and none can say "a group and a person, if nobody has it".

### The rules

- A rule has a name, a condition like those of access rules, a group, a person or
  both, and can be switched off. The documentation of assignment rules describes
  the same parts, and that lower ones run first. Here, the order of the list counts.
- Every table of tasks can have rules. Its own come first, then those of the table
  that it extends. The first that fits counts.
- They count for an active task with neither a group nor a person, when someone
  makes or changes it, after the lookups and save rules. So the priority that
  comes from impact and urgency can decide. Save rules then see the group.
- If someone empties the group or the person, the task stays without, until
  something else in it changes.
- A group or person that isn't active, or was deleted, is left out. If nothing is
  left of a rule, the next one that fits counts. The page shows what was deleted.
- The group of a change is part of its plan. Rules only fill it in while the
  change is new.
- Tasks that Servidora makes by itself, such as those of a request, keep the group
  of their step.

Rules are kept with the tables, so that saving a task reads nothing more if there
are none. That is why the code is in `internal/tables/assignment.go` and
`internal/records/assign.go`, and not in a package of its own.

`GET` and `PUT /api/servidora/1/tables/{table}/assignment-rules` read and replace
them, for administrators only. Changes are in the administration log and can be
undone there. The page is a tab of each table of tasks.

## Checks

- `internal/server/assignment_test.go`: access, what is refused, the order, tables
  above, who was chosen by hand, emptying, closed tasks, inactive and deleted groups.
- `web/e2e/assignment.spec.ts`: adding, ordering, changing and deleting rules.
