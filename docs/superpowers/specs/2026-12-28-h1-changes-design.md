# H1: Changes

Status: built (2026-12-28). The maintainer asked for the work to go ahead without separate
approvals of the spec and the plan, so this page is both.

Item: [H1](../../paths/h1-changes.md), issue [#25](https://github.com/occupysaas/servidora/issues/25).

## What it is for

Someone wants to replace a router on Saturday. Others should know, agree to the plan, and see afterwards
how it went.

## Types and states

| Type | States | Who approves |
|---|---|---|
| Normal | New, Assess, Authorize, Scheduled, Implement, Review, Closed | First someone of the assignment group, then whoever authorizes changes |
| Emergency | The same without Assess | Whoever authorizes changes |
| Standard | The same without Assess and Authorize | Nobody. Its plan comes from a template. |

- **To leave New,** a change needs a short description, an assignment group and planned times. A normal
  one also needs its risk, what is done and how to undo it. This is checked again before the work starts,
  because the group can be deleted in the meantime.
- **Approvals** work as in [Q3](2026-12-28-q3-approvals-design.md), with deputies and answers by email.
  When enough people have approved, the change goes on by itself. A refusal sets it back to New, and the
  reason stays visible.
- **Administrators choose who authorizes changes:** a person, a group or a manager. Until they do, it is
  the administrators.
- **After New, the plan stays as it is,** also for programs. To edit it, set the change back to New. It
  then needs its approvals again.
- A change can be cancelled until it is closed. That also cancels its approvals and open tasks.
- **Tasks** can be added until the review. They have to be closed before it starts.
- Closing a change needs a result and notes. They can be corrected later, but not emptied.
- The actual start and end are filled in when the work starts and ends, unless someone entered them.

People with the new role `change_manager` keep the templates. Agents can use them.

## How clashes are found

Two changes clash if their planned times overlap and neither is in review or over. Changes of the same
group or person come first and are marked. At most 50 are shown, only those that the person may read. Clashes are shown with the change and don't stop it. When
[H3](../../paths/h3-cmdb.md) brings configuration items, changes of the same item can be marked too.

## The pages

- `/changes` is a calendar of a month. A phone shows the days that have changes as a list. Times are in
  the person's time zone, and weeks start as is usual for their language. It shows at most 1,000 changes
  of a month and says so if there are more.
- The dialog of a change shows its state, a button for each state that can come next, its approvals, its
  tasks and what is planned for the same time.
- Everything else uses the lists and forms that all tables have.

## A table's own choices

The state of a change is the inherited field `state` of `task`, but with other choices. So a table can now
have its own choices and its own default for a field that it inherits. Tables that extend it use them too.
A list of all tasks shows each record with the label from its own table.

## API

- Changes, their tasks and templates are records, so the Table API reads and changes them with the same
  rules.
- `GET /changes/{id}` has what goes with a change: the next states, approvals, tasks and clashes.
- `GET` and `PUT /change-settings`, only for administrators.

## Speed

With 100,000 changes and as many tasks, finding the clashes of one takes about 10 ms, and a full month of the
calendar at most 13 ms. This was measured once in the database alone.

## Sources

ServiceNow's public documentation (`ServiceNow/ServiceNowDocs`, commit
`cdde164fcb10e84de911fd1c1d9d598efd6a30f3`):

- The states of each type and their values: `normal-standard-emergency-states`,
  `state-model-activate-tasks`, `default-state-field-policies`
- Making a change and its tasks: `t_CreateAChange`, `create-a-change-task`
- Names of fields: `devops-api`, `dev-ops-config-change-details`, `c_GlideFormAPI`
- That overlapping changes are worth showing: `c_ConflictDetection`

Nothing was copied. Labels, texts and what the documentation leaves open are our own. The values that we
assumed are in [decision 40](../../compat/decisions.md).
