# Table API: what works

Servidora has these operations on `/api/now/table/{table}` and `/api/now/table/{table}/{sys_id}`: `GET`, `POST`, `PUT`, `PATCH` and `DELETE`. `api/openapi.json` describes them. [Decisions](decisions.md) 11 to 28 say what we chose where the sources leave it open.

## Sources

Read on 2026-12-28, in our own words here:

- [Table API](https://www.servicenow.com/docs/r/api-reference/rest-apis/c_TableAPI.html), [REST APIs](https://www.servicenow.com/docs/r/api-reference/rest-api-explorer/c_RESTAPI.html), [Encoded query strings](https://www.servicenow.com/docs/r/platform-user-interface/c_EncodedQueryStrings.html) and [Operators for filters](https://www.servicenow.com/docs/r/platform-user-interface/r_OpAvailableFiltersQueries.html). We read the copy that ServiceNow publishes for programs, [ServiceNowDocs](https://github.com/ServiceNow/ServiceNowDocs) at commit `cdde164fcb10e84de911fd1c1d9d598efd6a30f3`. Its licence reserves all rights, so nothing is copied from it.
- For access: [Access Control Lists](https://www.servicenow.com/docs/r/platform-security/access-control/exploring-access-control-list.html), [ACL types](https://www.servicenow.com/docs/r/platform-security/access-control/acl-rule-types.html) and the page on tables for identities, in the same copy.
- [PySNC](https://github.com/ServiceNow/PySNC) (MIT) at commit `84704df9efdad9f11e3b5b97a89d61e3d088ebc8`, for what a client sends and expects. No code is copied.

## Queries

| Part | Meaning |
|---|---|
| `^`, `^OR`, `^NQ` | and, or, and a new group of conditions of which one must be true |
| `=`, `!=`, `<`, `<=`, `>`, `>=` | For all types. Choices that are whole numbers are compared as numbers. |
| `IN`, `NOT IN` | One of several values, with commas between them |
| `BETWEEN` | Two values with `@` between them |
| `LIKE` or `*`, `NOT LIKE` or `!*`, `STARTSWITH`, `ENDSWITH` or `%` | Part of a text. For references, of what the record is called. |
| `ISEMPTY`, `ISNOTEMPTY`, `EMPTYSTRING`, `ANYTHING` | With or without a value |
| `ON`, `NOTON` | A day, as `ON<name>@<start>@<end>` |
| `SAMEAS`, `NSAMEAS`, `GT_FIELD`, `LT_FIELD`, `GT_OR_EQUALS_FIELD`, `LT_OR_EQUALS_FIELD` | Compares two fields |
| `ORDERBY`, `ORDERBYDESC` | Several are possible. The oldest record comes first otherwise. |
| `javascript:gs.getUserID()`, `gs.getUser().getMyGroups()` | As a value for references: the person who asks, and with `IN` their groups |
| `javascript:gs.daysAgoStart(n)`, `gs.daysAgoEnd(n)`, `gs.beginningOfToday()`, `gs.endOfToday()` | As a value for dates and times, in UTC. Servidora runs no scripts: it knows these six. |

A query has up to 500 conditions and sorts by up to 20 fields. A name can follow up to five references, as in `caller.department.name`.
