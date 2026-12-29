# Security review before 0.1.0

Item [L2](../paths/l2-security-review.md), done on 2026-12-29 at commit `07e5063`, with
the fixes of pull request #76.

## Who and how

- Claude read the server, the web app, the image and the workflows, package by package,
  with the specs beside them. The question for each path: which records and which fields
  may this person see or change, and does the path ask?
- Grok read the same code on its own in four parts: records, portal, email, and sign-in
  with the web app. Each of its findings was checked against the code before it counted.
  It found nothing in the portal, sign-in and the web app.
- Codex was asked too and declined all four parts.
- No person has reviewed this, and nobody attacked a running server. It is a reading of
  the code by programs, not an audit.

## Fixed

Every fix has a test.

| Found by | What was wrong |
|---|---|
| Claude | A change's page showed the state, the next steps, and the names and states of its tasks and of clashing changes to people who may not read those fields. |
| Claude | The list of requests didn't apply the rules for records, and the list and page of requests didn't apply those for fields. |
| Claude | A new password left API tokens and known browsers in place. Now it ends them all. |
| Claude | The compatible catalog API named categories in which the person sees nothing. |
| Claude | Files in an email that opens an incident were stored even if the sender may not attach files. |
| Grok | An email whose sender nobody had confirmed could use up a `Message-ID`, if it looked automatic or had no usable sender. The real message with that ID was then dropped. |
| Grok | The answer to an import gave the name of a record that the person may not read afterwards. |
| Grok | An import with a `sys_id` said that a record is in another table, also to people who can't read it. |
| Grok | Someone could leave a field empty in a new record that they may not write, so that its default was missing. |
| Grok | The tasks of a change, the incidents and changes of a problem, and the service level targets of a task were sorted by fields that the person may not read. A change's tasks also said whether they are open. |
| Grok | A reference with the person's own ID was accepted for every table, not just for people. |

## Left as it is

| What | Why |
|---|---|
| Importing a `sys_id` that is taken is refused, also if the person can't read that record. | Whoever chooses an ID has to learn that it is taken. IDs are too long to guess. |
| A record that has 100 files refuses more, also if the person can't see the internal ones. | It tells that there are internal files, but nothing about them. A separate limit would let someone fill the storage. |
| An incident in the portal names its caller and who opened it, without the rules for people. | Whoever may read the incident has to know whose it is. |
| The compatible API reads an uploaded file, at most 11 MB, before it checks whether the person may attach it. | It needs the fields in front of the file. Only people who are signed in get that far. |
| Gidora's API token and webhook secret are readable in the database, and Gidora may have an `http://` address. | Servidora has to send the token. Whoever reads the database reads the records too. See the [known gaps](../known-gaps.md). |

## Not a defect

- Grok: a mail server could call itself `localhost` to get the access token without
  encryption. Go's SMTP client compares the name from the settings, not the one that the
  server gives.

## Read without a finding

Links in approval emails, the token for incoming email and the check of its sender, limits
when reading email, signatures of webhooks, addresses that the Gidora and Sophidora
clients may reach, downloads and refused file types, history, search, filters and totals,
tables that only administrators change, configuration items, file imports, formulas in
CSV exports, flows, single sign-on, sessions, the headers that protect the pages, the
image, and the permissions of the workflows.
