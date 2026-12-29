# T8: Pages to manage tables, forms and roles

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [T8](../../paths/t8-table-admin.md), issue [#12](https://github.com/occupysaas/servidora/issues/12).

## What it is for

An administrator sets up a table for their team without code: its fields, how its form looks and who
may do what. A mistake must be easy to put right.

## Pages

- **Tables** lists all tables. One opens in a large dialog with the tabs Fields, Form and Access.
  Everything that adds or changes something is a smaller dialog on top.
- **A new table** gets a name for programs from its label, and a first field "Name", so that lists
  have something to show. With a number prefix it gets a field for the number too. A table that
  extends another has these from there.
- **People, groups and roles** are records, and have had pages since T6.

## How to undo a mistake

- **Nothing is deleted.** Tables and fields can be hidden and shown again. The pages leave hidden
  ones out. Records, values and the API stay as they are, so no program breaks.
- **The administration log has "Undo"** for changes to tables, fields, forms and rules. It puts back
  what was there before that change, and is itself in the log. A new table or field is hidden. Text
  that got longer stays longer, and choices added since become inactive, because records may use them.
- A field that needs a value can't be hidden, or nobody could save a record.

## Forms

- A form has sections with an optional heading. Fields move with buttons, which work the same with a
  keyboard, a screen reader and on a phone.
- Fields that nobody placed come at the end, so a new field is never missing without anyone noticing.
- Hidden fields keep their place on the form for when they are shown again.
- A form can leave fields out. Ones that need a value are always there. Lists and filters still have
  the ones that are left out.
- A table without its own form uses that of the nearest table that it extends.
- Leaving a field off a form doesn't protect it. That is what access rules are for.

## Access

- One line for each rule: who can do what, with what, and only if. The condition is made with the
  filter dialog of the lists, which has "is me" and "is one of my groups".
- If someone else changed the rules in the meantime, saving is refused and shows theirs first.
- The log keeps the IDs of roles, so undoing never means another role that has the name now.
- A condition that this dialog can't show, for example one with "or", is shown as it is stored.

## Server

- `PATCH /tables/{table}` and `PATCH …/fields/{field}` take `hidden`.
- `PUT /tables/{table}/form` arranges the form. Without sections it goes back to the original.
- The form in `/records/{table}` has `sections`.

## Left out

- Moving changes between servers, as the brief says.
- Changing a rule in place: remove it and add another.
- Different forms for different people.

## Tests

`internal/tables/form_test.go`: sections, new, hidden and mandatory fields, tables that extend others.
`web/src/admin/admin.test.ts`: what "Undo" sends. `web/e2e/admin.spec.ts`: a table from nothing to a
saved record, and undoing.
