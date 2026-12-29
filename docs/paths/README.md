# Servidora roadmap

This page splits Servidora into items that several people and their agents can build at once. Each has a one-page brief here and an issue labelled `path`. The design behind it is [the roadmap design](../superpowers/specs/2026-12-28-servidora-roadmap-design.md).

**Only the "Needs" column decides the order.** An item can be claimed when everything it needs has merged. GitHub shows the same on each issue as "Blocked by".

## Free on day one

- [F1](f1-source-policy.md) Source policy and project rules (maintainer-only)
- [F2](f2-interviews.md) Talk to the people asking for it (maintainer-only)

Merging F1 frees [F3](f3-engine-study.md) (Table engine study).

The live status is always the issue list:

```bash
gh issue list -R occupysaas/servidora --label path --state open --limit 100
```

## Items

### Foundation

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [F1 Source policy and project rules](f1-source-policy.md) (maintainer-only) | Small | nothing | yes | {{issue:F1}} |
| [F2 Talk to the people asking for it](f2-interviews.md) (maintainer-only) | Small | nothing | yes | {{issue:F2}} |
| [F3 Table engine study](f3-engine-study.md) | Large | F1 | yes | {{issue:F3}} |
| [F4 Server and app skeleton](f4-skeleton.md) | Large | F3 | yes | {{issue:F4}} |

### Table engine

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [T1 Tables and fields](t1-tables-fields.md) | Large | F4 | yes | {{issue:T1}} |
| [T2 Tables that extend others](t2-extend-tables.md) | Large | T1 | yes | {{issue:T2}} |
| [T3 Records API, compatible with the Table API](t3-records-api.md) | Large | T1 | yes | {{issue:T3}} |
| [T4 Roles and access rules](t4-roles-rules.md) | Large | T3 | yes | {{issue:T4}} |
| [T5 Record history](t5-history.md) | Medium | T3 | yes | {{issue:T5}} |
| [T6 Forms and lists](t6-forms-lists.md) | Large | T3 | yes | {{issue:T6}} |
| [T7 Rules when a record is saved](t7-save-rules.md) | Medium | T3 | later | {{issue:T7}} |
| [T8 Pages to manage tables, forms and roles](t8-table-admin.md) | Large | T4, T6 | yes | {{issue:T8}} |

### Service desk

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [S1 Incidents](s1-incidents.md) | Medium | T2, T4, T6 | yes | {{issue:S1}} |
| [S2 Groups and assignment](s2-groups-assignment.md) | Medium | S1 | yes | {{issue:S2}} |
| [S3 Service level targets](s3-slas.md) | Large | S1 | yes | {{issue:S3}} |
| [S4 Email in and out](s4-email.md) | Large | S1, S5 | yes | {{issue:S4}} |
| [S5 Comments, work notes and files](s5-comments-files.md) | Medium | S1 | yes | {{issue:S5}} |
| [S6 Sophidora articles](s6-knowledge.md) | Medium | S1 | later | {{issue:S6}} |
| [S7 Work queue](s7-work-queue.md) | Medium | S2 | yes | {{issue:S7}} |

### Requests

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [Q1 Service catalog and request forms](q1-catalog.md) | Large | T8 | yes | {{issue:Q1}} |
| [Q2 Requests and their tasks](q2-requests.md) | Large | Q1, T2 | yes | {{issue:Q2}} |
| [Q3 Approvals](q3-approvals.md) | Large | Q2 | yes | {{issue:Q3}} |
| [Q4 Self-service portal](q4-portal.md) | Large | Q1, S5 | yes | {{issue:Q4}} |

### Reports

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [P1 Reports and a dashboard](p1-reports.md) | Medium | S3 | later | {{issue:P1}} |

### After 0.1.0

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [H1 Changes](h1-changes.md) | Large | Q3 | later | {{issue:H1}} |
| [H2 Problems](h2-problems.md) | Medium | S1 | later | {{issue:H2}} |
| [H3 Configuration items](h3-cmdb.md) | Large | T2 | later | {{issue:H3}} |
| [W1 Flow builder](w1-flows.md) | Large | Q3, T7 | later | {{issue:W1}} |
| [G1 Bugs in Gidora](g1-gidora-bugs.md) | Medium | S1 | later | {{issue:G1}} |

### Moving from ServiceNow

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [X1 More compatible APIs](x1-compatible-more.md) | Large | T3, S5, Q2 | later | {{issue:X1}} |
| [X2 Import from exported files](x2-import-files.md) | Large | T3 | later | {{issue:X2}} |
| [X3 Checks with unmodified programs](x3-client-checks.md) | Medium | T3 | later | {{issue:X3}} |

### Release

| Item | Size | Needs | 0.1.0 | Issue |
|---|---|---|---|---|
| [L1 Releases, upgrade and backup](l1-release-pipeline.md) | Medium | F4 | yes | {{issue:L1}} |
| [L2 Security review](l2-security-review.md) (maintainer-only) | Medium | S4, Q3, Q4, T8 | yes | {{issue:L2}} |
| [L3 Release 0.1.0](l3-first-release.md) (maintainer-only) | Small | F2, S3, S7, T5, L1, L2 | yes | {{issue:L3}} |

## Claiming

- **Claim:** comment `claiming` on the issue. The maintainer confirms by adding `claimed` and assigning you.
- **First comment wins** until the maintainer confirms or declines it.
- **Release:** comment `released` if you stop, and say where the work stands.
- **Finish:** the pull request says `Closes #<issue>`.

## Free items

An item is free when its issue is open, it has no `claimed` label and no waiting `claiming` comment, everything it needs has merged, and it isn't `maintainer-only` (unless you are the maintainer).

## Shared files

Two free items can still touch the same file. The ones to watch are the API contract, the database migrations, the language files and the route list.

- Change them in the smallest commit you can, and merge from `main` before opening the pull request.
- A migration takes its number when its branch merges: the next one after the latest on `main`. Never edit one that has merged.
