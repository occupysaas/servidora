# L2: Security review

Status: the maintainer asked for it on 2026-12-29.

## Goal

Before the first release, every way to read data is checked against the access rules,
and so are incoming email, the portal and approval links.

## How

- One reviewer reads the code of the server and the web app, package by package, with
  the specs beside it. The question for each path: which records and which fields may
  this person see or change, and does the path ask?
- A second, independent reviewer gets the same code in four parts.
- A finding counts once the code confirms it. A fix comes with a test that fails
  without it.

## What must be fixed before 0.1.0

- Everything that shows or changes data against a rule, or lets someone stay signed in
  who shouldn't.
- What is left has to be named in the report, with the reason.

## Result

[The report](../../reviews/2026-12-29-security-review.md).
