# Problem Seed (`H2`)

Problems in Servidora are built on the table engine (`problem` extending `task`),
with a small workflow package (`internal/problems`) that propagates resolutions
and shared workarounds to linked incidents.

## What `0018_problem.sql` defines

1. **Table:** `problem` extending `task`, stored in `records.problem`, with
   auto-number prefix `PRB` (`PRB0000001`, ...).
2. **Fields:** `problem_state` (hidden mirror of `state`), `category`,
   `impact` (`1`–`3`, default `3`), `urgency` (`1`–`3`, default `3`),
   `known_error` (default `false`), `cause_notes`, `workaround`, `fix_notes`,
   `resolution_code`, `rfc` (reference to `change_request`), `resolved_at`,
   `resolved_by`.
3. **Links from other task tables:** `incident.problem_id` and
   `change_request.problem_id` (both references to `problem`, `ON DELETE SET NULL`),
   allowing multiple incidents and multiple changes to link to one problem.
4. **States:** own choices for `state` (`101` New, `102` Assess, `103` Root
   cause analysis, `104` Fix in progress, `106` Resolved, `107` Closed).
   `problem_state` and `active` stay synchronized via `field_lookups`;
   `save_rules` manage `resolved_at`, `resolved_by`, `closed_at`, and
   `closed_by`.
5. **Priority matrix:** Nine rows in `field_lookups` mapping `(impact, urgency)`
   to `task.priority` (`1` Critical through `4` Low).
6. **Access rules:** `agent` role can read, create, and write all problems;
   only administrators can delete.
7. **Saved lists:** `Open problems`, `Known errors`, `All known errors`,
   `Problems without a workaround`, and `My open problems`.
