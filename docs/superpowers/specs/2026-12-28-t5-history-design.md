# T5: Record history

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [T5](../../paths/t5-history.md), issue [#9](https://github.com/occupysaas/servidora/issues/9).

## What it is for

People who work on a record want to see who changed what, and when. Administrators have to be able to
find out later who changed a table, an access rule or someone's roles, and who deleted a record.

## Two places

| | Record history | Administration log |
|---|---|---|
| Has | Each changed field with its value before and after | New and changed tables, fields and rules; new, changed and deleted people, groups, members and roles; every deleted record |
| Seen by | Whoever can read the record, without fields they can't read | Administrators |
| Kept | As long as the record | Always |
| Where | `record_history`, tab "History" | `admin_log`, page "Administration log" |

Both are written in the transaction of the change, so there is never one without the other. This also
holds for changes through the Table API, because both ways use the same code.

## How long it is kept

- **History goes with its record.** Someone who deletes a record because of what is in it expects
  that it is gone. The log keeps who deleted it, its ID and what it was called.
- **The log is never shortened by Servidora.** It only grows with administration and deletions.

## Details

- A new record has no history: its fields say who created it and when. The first change keeps the
  old values.
- Fields that a change leaves as they are don't show up. A change of nothing isn't one.
- Entries of journals aren't repeated in the history. The journal has them.
- Deleting a record empties the fields that point to it. Their records' histories show that.
- References are kept as IDs, and shown with the name that the record has now. If it is gone or the
  person can't read it, the page says so instead.
- The page shows the first 1,000 characters of a value. All of it is stored.
- The log has the names of the people, groups and roles that a change was about, because an ID says
  nothing once they are gone.
- Members and roles that go away with a group, a person or a role each get their own line.
- Records of a table that extends groups are groups too. They are logged and protected like them.
- The log cuts values off after 1,000 characters.
- Both have pages of 50. `before` asks for older ones, so new entries don't move the pages.

## Left out

- Bringing back an earlier value or a deleted record.
- A history of changes made before this version.
- Finding something in the log by person, table or time.

## Tests

`internal/server/history_test.go`: values of all kinds, hidden fields and names, tables that extend
others, deleted references, pages, what goes into the log. `web/e2e/records.spec.ts`: both pages.
