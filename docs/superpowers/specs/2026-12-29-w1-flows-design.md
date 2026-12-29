# W1: Flow builder

Status: built (2026-12-29).

Item: [W1](../../paths/w1-flows.md), issue [#28](https://github.com/occupysaas/servidora/issues/28).

## Goal

Let administrators build and operate declarative, multi-step workflows in the
app without scripting:

- **Triggers**: run on record `create`, `update`, or `both` for any
  non-protected table (and tables extending it), optionally filtered by an
  encoded-query condition.
- **Steps**:
  - `update_record`: update a field on the trigger record (literals, `now`,
    `me`, or clearing an optional field), recorded in record history.
  - `create_task`: create a task in `task` or any table extending `task`, with
    safe `{{field}}` value substitution from the trigger record, optional
    assignment group, assignee, priority, and optional `waitForClose` pause.
  - `approval`: ask people via Q3 `approvals.Service` (manager, person, or
    group; first answer or everyone; deputies and email links work
    automatically), pausing the run until approved or refused.
  - `condition`: branch (`thenSteps` / `elseSteps`) on either an encoded-query
    condition on the trigger record or the outcome of the previous approval
    step (`approved` or `rejected`).
  - `wait`: pause either until the trigger record satisfies an encoded-query
    condition (`condition`) or for a fixed duration in minutes (`duration`).
- **Audit and operations**: durable run state (`flow_runs`) and per-step
  execution logs (`flow_run_steps`), plus administrator cancellation of waiting
  runs and administration log entries.

No scripting (explicitly out of scope).

## Decisions

### Does SalesCompel's flow engine fit?

**No — a Servidora-native declarative engine (`internal/flows`) fits better.**

SalesCompel's flow engine is built around Salesforce's SObject and SOQL model
and does not understand Servidora's multi-table inheritance (`t.Chain()`),
encoded-query conditions (`records.CheckCondition` / `records.Fits`), Q3
approvals (`sysapproval_approver`, `approval_rounds`, deputies, email links),
or `task` table family. Writing `internal/flows` directly on Servidora's
existing primitives keeps zero scripting, zero new dependencies, one condition
language across Table API, access rules (T4), save rules (T7), and flows (W1),
and transactional consistency with records and approvals.

### Durable execution, waits and resumptions

- Each run snapshots the flow's step tree (`steps_snapshot`) when it starts, so
  later edits to the flow never corrupt in-flight runs.
- Execution position is stored as a JSON stack of frames (`cursor`), where each
  frame identifies a branch path into `steps_snapshot` and the next index.
  Pausing inside any nested `thenSteps` or `elseSteps` branch resumes cleanly
  in place and unwinds back to enclosing steps.
- Waiting runs resume on four paths:
  1. `wait` (`condition`): checked immediately; if not yet met, resumed inside
     `AfterChange` whenever the trigger record changes and satisfies the
     condition.
  2. `wait` (`duration`): stores `resume_at`; resumed by the background worker
     `flows.Deliver` using `FOR UPDATE SKIP LOCKED` (safe across multiple
     servers) and exposed via `ResumeDue` for deterministic tests without
     wall-clock sleeps.
  3. `approval`: starts a Q3 approval round on the trigger task and stores
     `waiting_round_id`; resumed inside `approvals.Service.Settled` in the same
     transaction. Rounds of flows are marked (`approval_rounds.by_flow`), so they
     never count as the approval that a request or a change needs, and the other
     way round. Cancelling a run ends only its own round.
  4. `create_task` (`waitForClose`): stores `waiting_task_id`; resumed inside
     `AfterChange` when that task closes (`active = false` or state `3`/`4`). If
     someone deletes the task, the background worker goes on with the run.

Flows run after the change that started them is complete, still in its
transaction (`records.Follow`), so that they don't see half of an order. Changes
that Servidora makes itself start flows too. What a flow does to a record has the
same consequences as if a person had done it, such as the next task of a request.
A change that lets a run finish doesn't start the same flow again. When the record
of a run is deleted, the run is cancelled.

### Cycle, depth and safety guards

- Protected identity tables (`sys_user`, `sys_user_group`, `sys_user_role`,
  `sys_user_has_role`, `sys_group_has_role`, `sys_user_grmember`) and
  `sysapproval_approver` refuse flows.
- `approval` steps are only allowed on tables extending `task`, matching Q3's
  `approval_rounds.task_id -> records.task` schema.
- Static limits validated before save: at most 50 steps per flow, at most 5
  levels of nested `condition` blocks, duration waits between 1 and 525,600
  minutes (1 year), and strict validation of all conditions, fields, values,
  and approval rules.
- Runtime guards:
  - A partial unique index on `flow_runs (flow_id, record_id)` where
    `status IN ('running', 'waiting')` prevents duplicate concurrent runs of
    the same flow on the same record.
  - Cross-flow recursion depth is bounded to `maxFlowDepth = 5` via context; if
    exceeded, a matching flow records a `failed` run explaining the cycle guard
    without rolling back the triggering record write.
  - All flows together may take 1,000 steps because of one change.
  - Per-run step execution budget is capped at 200 executed steps.
  - Each step executes inside a PostgreSQL savepoint (`tx.Begin`) so a runtime
    error marks the flow run `failed` with the exact error message in
    `flow_run_steps` instead of silently swallowing errors or breaking
    unrelated record saves.

### Access and API

Only administrators may read, create, update, delete, inspect runs of, or
cancel runs of flows:

- `GET /api/servidora/1/flows`
- `POST /api/servidora/1/flows`
- `GET /api/servidora/1/flows/{id}`
- `PUT /api/servidora/1/flows/{id}`
- `DELETE /api/servidora/1/flows/{id}`
- `GET /api/servidora/1/flows/{id}/runs`
- `GET /api/servidora/1/flow-runs/{id}`
- `POST /api/servidora/1/flow-runs/{id}/cancel`

Flow changes are recorded in `admin_log` (`flow_created`, `flow_changed`,
`flow_deleted`) and respect optimistic concurrency via `revision`.

## Clean room

Servidora's flow definition format, API, execution model, and UI are original
clean-room work built on Servidora's own tables, encoded-query conditions, and
Q3 approvals. Nothing was copied from ServiceNow or SalesCompel.

## Checks

- `internal/flows/flows_test.go`: unit tests for validation, frame cursor
  navigation, template interpolation, and depth/step-count guards.
- `internal/server/flows_test.go`: end-to-end integration tests for admin
  access control, validation, optimistic concurrency, `update_record`,
  `create_task` (immediate and `waitForClose`), `condition` branching (record
  and `last_approval`), `approval` (approved, rejected stop/continue, email
  subject), `wait` (`condition` and `duration`), recursion cycle guard,
  cancellation, and table inheritance.
- `web/src/flows/steps.test.ts`: Vitest unit tests for step tree editing and
  limits.
- `web/e2e/flows.spec.ts`: Playwright E2E tests for building a flow, adding
  steps, triggering a run, inspecting run audit logs, and checking
  accessibility and layouts across locales and themes.
