# Q1: Service catalog and request forms

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [Q1](../../paths/q1-catalog.md), issue [#20](https://github.com/occupysaas/servidora/issues/20).

## What it is for

Someone who needs a laptop or access to a folder finds it in the catalog and answers a few questions.
Whoever runs the service desk sets that up without code. Sending the request is
[Q2](../../paths/q2-requests.md).

## Items and categories

- Both are records, in the tables `sc_category` and `sc_cat_item`. So they have forms, lists, access
  rules, a history and the Table API already.
- An item is for everyone who is signed in, or only for people with one role, also through a group.
  Items that someone can't ask for don't exist for them. The Table API only shows them those for everyone.
- A role that items name can't be deleted, because they would be for everyone then.
- Inactive items, and all items of an inactive category, are hidden from the catalog.
- The new role `catalog_admin` manages all of this. Those people also see inactive items, and can read roles to choose one.

## Questions

- **Kinds:** text with one or several lines, number, date, date and time, yes or no, a choice, and
  another record. They are the kinds of fields, so the inputs and checks are the same.
- Each has a label, an optional help text and whether it needs an answer.
- An item has its questions in one list in `catalog_questions`. They are saved together, in order.
- Each question has a name that stays when its label changes, so that Q2 can store answers under it.
- A question that points to records only offers those that the person can read.
- Each change counts up a revision. Saving is refused if someone else changed them since, and so is
  undoing a change that isn't the last one.
- Changes are in the administration log and can be undone there.

## API

- `GET /catalog?text=&category=&offset=`: categories with how many items the person sees, and up to
  60 items by name.
- `GET /catalog/{id}`: an item with its questions.
- `PUT /catalog/{id}/questions`: replaces them, for whoever may change all items.

## Speed

With 20,000 items in 300 categories, a search takes about 40 ms in the database on a developer's
computer. So it reads all items and needs no index for text.

## Left out

- Prices and stock, as the brief says.
- Questions that depend on others, and files.
- The compatible catalog API, which is X1.

## Clean room

The table names `sc_category` and `sc_cat_item` and the role `catalog_admin` are in ServiceNow's public
documentation. We read them on 2026-12-28 in
[ServiceNowDocs](https://github.com/ServiceNow/ServiceNowDocs) at commit
`cdde164fcb10e84de911fd1c1d9d598efd6a30f3`, on the pages `CatItem`, `CatCategory` and the list of access
rules that a new instance starts with. Nothing is copied. Questions, texts and pages are our own.

## Tests

`internal/server/catalog_test.go`: who sees what, search, questions and wrong ones, the role.
`web/src/catalog/answers.test.ts` and `web/e2e/catalog.spec.ts`: setting up an item, three languages.
