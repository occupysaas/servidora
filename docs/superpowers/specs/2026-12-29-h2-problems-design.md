# H2: Problems

Status: built (2026-12-29).

Item: [H2](../../paths/h2-problems.md), issue [#26](https://github.com/occupysaas/servidora/issues/26).

## Goal

Define `problem` on Servidora's table engine — extending `task` with `PRB`
auto-numbering, problem lifecycle states, root cause, workaround, known-error
tracking, linked incidents and changes, and deterministic propagation to linked
incidents when a problem is solved or a workaround is shared.

## Decisions

### Table and links

Everything stays an ordinary record on the table engine so the Table API,
access rules, history, save rules, saved lists, forms, and imports work without
special cases:

- `problem` extends `task` with prefix `PRB` (`records.problem`):
  - `problem_state` (`choice`, hidden — mirrors `state` for Table API compatibility)
  - `category` (`choice`, default `inquiry`)
  - `impact` (`choice`, `1`–`3`, default `3`)
  - `urgency` (`choice`, `1`–`3`, default `3`)
  - `known_error` (`yes_no`, default `false`)
  - `cause_notes` (`text`, max 32,000 — Root cause)
  - `workaround` (`text`, max 32,000 — Workaround)
  - `fix_notes` (`text`, max 32,000 — Fix notes)
  - `resolution_code` (`choice`: `fix_applied`, `risk_accepted`, `duplicate`, `canceled`)
  - `rfc` (`reference` → `change_request` — primary fix change)
  - `resolved_at` (`date_time`) and `resolved_by` (`reference` → `sys_user`)
- `incident` gains `problem_id` (`reference` → `problem`), linking any number of
  incidents to a problem.
- `change_request` gains `problem_id` (`reference` → `problem`), linking any
  number of changes to a problem in addition to `problem.rfc`.
- Deleting a problem empties `incident.problem_id` and
  `change_request.problem_id` with history, following decision 10.

### States and priority

`problem` defines its own choices for inherited `task.state` (`own_choices`),
kept in sync with hidden `problem_state` and `active` through `field_lookups`,
plus `save_rules` for `resolved_at`, `resolved_by`, `closed_at`, and `closed_by`:

| Value | Label | Active |
|---|---|---|
| `101` | New | `true` |
| `102` | Assess | `true` |
| `103` | Root cause analysis | `true` |
| `104` | Fix in progress | `true` |
| `106` | Resolved | `true` |
| `107` | Closed | `false` |

`state` takes precedence over `problem_state`, which takes precedence over
`active`. Setting `active=false` moves an open problem to `107` (Closed);
setting `active=true` on a closed problem reopens it to `102` (Assess).
The same 3×3 `(impact, urgency) → priority` `field_lookups` matrix as `incident`
derives `task.priority` unless an explicit priority is supplied.

### What reaches incidents when a problem is solved

This settles the open decision in `docs/paths/h2-problems.md`:

1. **Entering Resolved (`106`) or Closed (`107`) from an earlier state (`101`–`104`):**
   - If `resolution_code` is NOT `duplicate` or `canceled`:
     - Linked incidents (`incident.problem_id = problem.id`) that are **On hold
       (`3`) with `hold_reason = awaiting_problem`** are automatically moved to
       **Resolved (`6`)** (`state=6`, `incident_state=6`, `active=true`,
       `hold_reason` emptied, `resolved_at`/`resolved_by` filled if empty,
       `close_code` set to `solved_workaround` when `resolution_code=risk_accepted`
       or only a workaround exists, else `solved_permanently`, and `close_notes`
       filled from `fix_notes` or `workaround` if empty). They receive a
       caller-visible `comments` entry naming the problem and fix/workaround,
       plus an internal `work_notes` audit entry.
     - Other open linked incidents (`state` in `1`, `2`, `3` with a different or
       empty hold reason) keep their state so ongoing investigation is not cut
       short, and receive an internal `work_notes` entry naming the problem and
       fix/workaround.
   - If `resolution_code` IS `duplicate` or `canceled`:
     - No awaiting incident is auto-resolved; every open linked incident receives
       an internal `work_notes` entry noting the problem was closed as
       duplicate/cancelled.
   - Incidents already Resolved (`6`), Closed (`7`), or Cancelled (`8`) are
     untouched.
   - `records.problem.stage` records the last handled state so editing an
     already-solved problem or moving `106 → 107` does not duplicate entries.
     Reopening (`106`/`107 → 101`–`104`) resets `stage` so a subsequent
     resolution propagates again.

2. **Sharing a workaround before resolution (`POST /api/servidora/1/problems/{id}/workaround`):**
   - Anyone who may write the problem can push its non-empty `workaround` to all
     open linked incidents they may write, as caller-visible `comments`
     or internal `work_notes`, requiring write access to that field. `internal` must
     be in the request, so that nothing reaches callers by mistake. Incidents that
     the person can't read are left out.

### Known-error list and UI

- Seeded saved lists on `problem`: `Open problems`, `Known errors`
  (`known_error=true^active=true`, showing number, short description, priority,
  state, workaround, and assigned to), `All known errors`, `Problems without a
  workaround`, and `My open problems`.
- `GET /api/servidora/1/problems/{id}` returns workflow state, next steps,
  known-error/workaround flags, linked incidents (up to 50, filtered by read
  access, with open/awaiting counts), and linked changes (combining
  `change_request.problem_id` and `problem.rfc`, up to 50, filtered by read
  access).
- Inside the record dialog for a `problem`, `ProblemDetails.vue` shows state and
  next-step actions (including a resolve dialog previewing linked incident
  impact), a known-error toggle, a share-workaround dialog, and clickable linked
  incidents and changes with quick-create buttons.

### Access

- `agent` role may `read`, `create`, and `write` problems.
- Only administrators may `delete` problems.
- Non-agents have no default access to `problem`, because root-cause notes can
  describe internal infrastructure or flaws. Their linked incidents hide
  `problem_id` per decision 25 while still delivering caller-visible `comments`
  from workarounds and resolutions. Administrators can open `known_error=true`
  through access rules if desired.

## Sources

ServiceNow's public documentation (`ServiceNow/ServiceNowDocs`):

- Problem table, fields (`problem_state`, `known_error`, `workaround`,
  `cause_notes`, `fix_notes`, `resolution_code`, `rfc`), and `incident.problem_id`:
  Problem Management and Table API public documentation.
- State values `101`–`107`: Problem Management state model public documentation.

Nothing was copied. Labels, texts, UI, access rules, and incident-propagation
behavior are our own and recorded in `docs/compat/decisions.md`.

## Checks

- `internal/problems/problems_test.go`: workflow transitions and message helpers.
- `internal/server/problem_test.go`: table inheritance, `PRB` numbering, states
  and `problem_state`/`active` sync, 3×3 priority matrix, linking multiple
  incidents and changes, resolution propagation (awaiting vs other open vs
  closed vs duplicate/canceled, idempotency, reopen), workaround sharing,
  known-error lists, and access control (admin, agent, non-agent caller).
- `web/src/problems/problem.test.ts`: UI workflow step helpers.
- `web/e2e/problems.spec.ts`: end-to-end problem lifecycle, linking incidents
  and changes, known-error list, sharing workaround, and solving a problem.
