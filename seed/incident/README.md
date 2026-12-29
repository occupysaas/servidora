# Incident Seed (`S1`)

Incidents in Servidora are defined purely as data on the table engine — no Go
code path is specific to incidents.

## What `0014_incident.sql` defines

1. **Table:** `incident` extending `task`, stored in `records.incident`, with
   auto-number prefix `INC` (`INC0000001`, ...).
2. **Fields:** `caller_id` (reference to `sys_user`, default `me`), `category`,
   `subcategory`, `impact` (`1`–`3`, default `3`), `urgency` (`1`–`3`, default
   `3`), `contact_type`, `hold_reason`,
   `close_code`, `close_notes`, `resolved_at`, `resolved_by`.
3. **States:** own choices for `state` (`1` New, `2` In progress, `3` On hold,
   `6` Resolved, `7` Closed, `8` Cancelled). `incident_state`, which programs know,
   and `active` follow through rows in `field_lookups`. Rows in `save_rules` fill in
   who resolved and closed the incident, and when.
4. **Priority matrix:** Nine rows in `field_lookups` mapping `(impact, urgency)`
   to `task.priority` (`1` Critical through `4` Low).
5. **Access rules:** Signed-in callers can create incidents and read their own
   (`caller_id` or `opened_by`); `agent` role can read, create, and write all
   incidents; only administrators can delete.
6. **Saved lists:** `Open incidents`, `Critical and high incidents`,
   `Unassigned incidents`, `My open incidents`, and `Incidents opened by me`.
