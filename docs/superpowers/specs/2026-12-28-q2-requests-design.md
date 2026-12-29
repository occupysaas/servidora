# Q2: Requests and their tasks

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [Q2](../../paths/q2-requests.md), issue [#21](https://github.com/occupysaas/servidora/issues/21).

## What it is for

Someone asks for a laptop and a chair at once. The people who order, prepare and hand them over each
get their task when it is their turn, and the person sees how far it is.

## Records

All three tables extend `task`, so requests are in the lists of tasks, with numbers, comments and a
history.

| Table | What | Number | Own fields |
|---|---|---|---|
| `sc_request` | A request | `REQ` | who it is for |
| `sc_req_item` | An item of it | `RITM` | the request, the item of the catalog |
| `sc_task` | A task for an item | `SCTASK` | the item of the request, its step |

What someone answered is kept with the questions as they were, and so are the tasks that are still to
come. Later changes of the catalog don't change a request.

## Tasks in order

- Whoever manages the catalog lists the tasks of an item, each with what to do and the group that gets
  it.
- The first task opens with the request. The next one opens when the one before it is closed, whether
  it was done or cancelled.
- An item without tasks stays open until someone closes it.

## When a request is done

- **An item is done when its last task is closed.** If all of them were cancelled, it is cancelled.
- **A request is done when its last item is closed.** If all of them were cancelled, it is cancelled.
- Closing an item or a request by hand cancels what is still open below it.
- Opening a task again opens its item and its request again.
- If a closed task turns out to be cancelled or done after all, its item and request follow.
- Tasks and items can't move to another request, because both would have to change. New ones can be made
  by hand, also below something closed, which opens it again.
- For these tables the state decides whether a record is active, and when and by whom it was closed.
  Whoever only changes "Active" gets the state that fits.
- All of this is part of the same change, so nobody sees half of it. It works the same through the
  pages, the Table API and the table `task`.

## Who sees what

- People see the requests that they sent or that are for them, with the items. They see what each task
  is called and its state, but can't open it.
- People with the role `agent` see and change all of them, like other tasks.
- Anyone can ask for an item that they see in the catalog, also for someone else.

## API

- `POST /requests`: sends up to 50 items with their answers. Either all of it is saved or nothing.
- `GET /requests?offset=`: the person's own, newest first, 60 at once.
- `GET /requests/{id}`: one with everything. The ID can be that of an item or a task of it.
- `PUT /catalog/{id}/steps`: the tasks of an item.

## Pages

- An item in the catalog can be requested at once, or put in a basket with others. The basket is only in
  that browser tab, and is emptied by signing out. Answers can still be changed there. A request with more
  than five items shows their names first.
- "My requests" lists them. The page of a record of the three tables shows the whole request below its
  fields.

## Speed

With 100,000 requests, 200,000 items and as many tasks, the list of someone's own requests takes about
4 ms in the database on a developer's computer, and finding the items of a request less than 1 ms.

## Left out

- Purchasing, as the brief says.
- Tasks at the same time, or only under a condition. That is for flows (W1).
- Cancelling or commenting by the person who asked. S5 brings comments.

## Clean room

The names of the three tables are in ServiceNow's public documentation. We read them on 2026-12-28 in
[ServiceNowDocs](https://github.com/ServiceNow/ServiceNowDocs) at commit
`cdde164fcb10e84de911fd1c1d9d598efd6a30f3`, on the pages `archive-table-names` and `c_UIMacros`. When a
request counts as done is our own decision. Nothing is copied.

## Tests

`internal/server/requests_test.go`: the whole way of a request, closing, cancelling and opening again,
who sees what, wrong answers. `web/e2e/requests.spec.ts`: asking, working on it, the basket, three
languages.
