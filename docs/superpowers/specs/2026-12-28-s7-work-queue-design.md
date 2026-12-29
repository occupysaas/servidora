# S7: Work queue

Status: built, for review (2026-12-29).

## Goal

Someone who works on tasks sees on one page what to do next, and takes it.

## Decisions

### Views

The page `/queue` has three tabs, each with the number of its tasks. All of them
only have active tasks, of every table that extends `task`.

- **Mine:** assigned to me.
- **My groups:** assigned to one of my groups, whoever has it.
- **Overdue:** mine or of my groups, with a due time that has passed.

### The default order

First the priority, then what is due first, then what was opened first. Tasks
without a due time come after those with one. A click on a column sorts by it, and
the address keeps that.

### Quick actions

- **Take it** assigns the task to me. The group stays.
- **Give to…** opens a small dialog for the group and the person.

Before either, the page looks who has the task now. If someone else got it
meanwhile, it says who, and changes nothing. The same if the task was closed or
deleted. Closing a task isn't a quick action,
because tables ask for different things then. A click on the number opens the
whole record.

### How it works

It is a page only. It uses the Table API with filters that exist already, so
access rules count as everywhere. The lists and the numbers are read again after
each action, with a button, and when someone comes back to the browser's tab.

## Checks

- `web/src/queue/queue.test.ts`: the filters.
- `web/e2e/queue.spec.ts`: the views, taking a task, being too late, passing it
  on, and the page in German and Hebrew.
