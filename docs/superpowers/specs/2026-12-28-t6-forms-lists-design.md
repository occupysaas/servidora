# T6: Forms and lists

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

People work with the records of any table in the web app, without anyone building a page
for that table first.

## What people see

- **Home** lists the tables with records that they can read.
- **A table's page** shows its records, 50 to a page. People choose a saved list, filter,
  sort by a column, choose columns, and find a record by a part of its name.
- **A record** opens in a large dialog with its fields. A second tab shows the records that
  point to it. Creating and editing happen in a smaller dialog.
- **Saved lists** keep a filter, an order and columns. They are for one person, or for
  everyone if an administrator makes them. Tasks come with three.

## Decisions

- **Related records:** one tab, where people choose which field of which table points here.
  One list at a time keeps a record fast when many tables point to it.
- **The address has everything that was chosen,** also the open record. So people can send
  it to someone, and the back button works.
- **The web app uses the same API as programs** to read and change records. A few of our own
  operations say what the person can see and do. The server checks each request all the
  same.
- **A form sends only what changed,** so two people can change different fields of a record.
- **A filter in the dialog must fit all its lines.** A saved list can have a filter that the
  dialog can't show, such as one with "or". It works, and the dialog says that a new filter
  would replace it.
- **Nothing typed gets lost quietly.** The X, Escape and the back button ask first, and while a
  form is being saved nobody can type in it or close it.
- **Times** are shown and entered where the person is, and stored in UTC.

## Design

- `internal/records/app.go`: tables, form, actions, search by name and saved lists.
- `web/src/records`: `query.ts` reads and writes filters, `RecordsPage` has the choices,
  `RecordList` one page of records, `RecordDialog` a record and `RecordEditor` its form.
- Tabs, autocomplete, selects and form rows are adapted from Gidora, as `NOTICE` says.

## Checks

- The server tells each person only about tables, fields and records that they can read, and
  nobody sees or changes someone else's lists.
- In a browser, on a desktop and a phone: add, change and delete a task; filter, sort, choose
  columns, and save and delete a list; follow references and go back; pages.
- Each page and dialog in English, German and Hebrew: accessibility, alignment and width.
