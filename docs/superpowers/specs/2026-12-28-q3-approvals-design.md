# Q3: Approvals

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [Q3](../../paths/q3-approvals.md), issue [#22](https://github.com/occupysaas/servidora/issues/22).

## What it is for

A laptop costs money, so someone has to agree before anyone orders it. They answer in the app, or from
their email without signing in.

## Who is asked

Whoever manages the catalog chooses one of these for an item, or nobody:

| Choice | Who is asked |
|---|---|
| Manager | The manager of the person whom the request is for. It is a new field of `sys_user`. |
| Person | That person |
| Group | Its members. Either the first answer counts, or all of them must approve. |

- **If the manager is unknown or inactive,** a group that was chosen with the item is asked. Without
  one, or if it has nobody who can answer, administrators are.
- **Nobody approves their own request.** Whoever sent it and whom it is for aren't asked. If that leaves
  nobody, others are asked as above. The only exception is a single administrator, because nobody else
  is left. If there are several and all of them are left out, the request is refused with a message.
- **Someone who is away** chooses a deputy and a last day on their account page. Until then the deputy
  can answer too, also what was asked before, and gets the emails of what is asked from then on. A
  deputy can't answer about their own request.
- Administrators can answer anything that isn't their own request.

## What an answer does

- The tasks of an item open once it is approved.
- One refusal is enough to refuse. It needs a reason, which the person sees. The item is then cancelled.
- When enough people answered, the others needn't, and theirs become "Cancelled".
- Opening a refused item again asks again. An approved one isn't asked about twice.
- Cancelling an item or its request ends its approvals.
- Nobody can work on an item before it is approved: tasks for it can't be opened by hand either.
- A group can have at most 100 members who approve.
- An item keeps the choice that it had when it was requested.

## Records

Each person who is asked has a record in `sysapproval_approver`, with the documented fields
`sysapproval`, `approver`, `state` and `comments`. `decided_by`, `decided_at` and `by_email` are our own.
Agents read all of them, others their own. Administrators can also answer by changing the state of a
record, with the same rules. Nothing else in these records can change, and they can't be made or deleted
by hand. `internal/approvals` works for every table that extends `task`.

## Email

- Emails wait in a table and are sent in the background, so a request never waits for the mail server.
  Several servers can share the work. If sending fails, it is tried again for about two days.
- The link is made when the email is sent. The database only has its hash, so a copy of the database
  can't be used to approve.
- **A link works for one answer, for 7 days,** and only while the account is active and may answer.
- **Opening it changes nothing.** Programs that check emails open links too. Only the buttons on the page
  answer.
- The secret is after the `#` of the address, which browsers don't send, so it is in no log of a server
  or proxy.
- Whoever has the link can answer. The email says so. The record shows that the answer came by email.
- Without email settings, everything else works.

## API

- `GET /approvals?answered=&offset=`, `GET /approvals/{id}`, `POST /approvals/{id}`
- `POST /approval-link` reads what a link is about, and `POST /approval-link/answer` answers. Both work
  without signing in.
- `GET` and `PUT /absence`, only for the web app.
- `PUT /catalog/{id}/approval`

## Sources

ServiceNow's public documentation (`ServiceNow/ServiceNowDocs`, commit
`cdde164fcb10e84de911fd1c1d9d598efd6a30f3`): the pages `c_GlideElementScopedAPI` and `c_GlideSystemAPI`
name the table, its fields and the states `requested` and
`cancelled`. Other pages call the results Approved and Rejected. That they are stored as `approved` and
`rejected` is our assumption, to check with X3. Nothing was copied.
