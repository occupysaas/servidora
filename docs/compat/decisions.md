# Decisions

What we chose where the sources leave it open, or where the choice shapes the product. Newest last.

| # | Date | Item | Decision | Why |
|---|---|---|---|---|
| 1 | 2026-12-28 | F3 | Servidora has its own table engine. Parts of SalesCompel's are copied where they fit. | SalesCompel's follows Salesforce's model throughout and can't extend tables. [Study](../superpowers/specs/2026-12-28-f3-engine-study-design.md#1-write-our-own-engine-and-copy-the-parts-that-fit) |
| 2 | 2026-12-28 | F3 | A table that extends another has its own table in the database, joined by id. | Any record of a family can be referred to, and each table has its own limit of columns, not one for the whole family. [Measurements](../../spikes/engine/README.md) |
| 3 | 2026-12-28 | F3 | A field name is used once from the top table of a family down to any table. Tables beside each other may use the same name. | A name then means one field in every record. |
| 4 | 2026-12-28 | F3 | Record ids are 16 bytes, written as 32 hexadecimal digits. T3 confirms the form. | Imported records keep their ids. |
| 5 | 2026-12-28 | F3 | F4 copies its skeleton from Gidora. | It serves one company and its foundation is separate from its issues. |
| 6 | 2026-12-28 | F4 | The app shell is Gidora's. | Its dialogs and colours already follow the UI guidelines. [Design](../superpowers/specs/2026-12-28-f4-skeleton-design.md) |
| 7 | 2026-12-28 | F4 | Servidora's own API is under `/api/servidora/1`. | `/api/now` is kept for what follows ServiceNow's public documentation. |
| 8 | 2026-12-28 | T1 | Names of tables and fields have up to 80 small letters, digits and `_`. Names that start with `sys_` are kept for Servidora. | T3 gives every record standard fields with such names. |
| 9 | 2026-12-28 | T1 | A field's name and type never change, text can only get longer, and a choice can become inactive but not go away. | Records and programs rely on them, and no change has to read or rewrite the records. |
| 10 | 2026-12-28 | T1 | Deleting a record empties the fields that point to it. | Otherwise one old reference would stop a deletion, or point to nothing. |
| 11 | 2026-12-28 | T3 | Record ids are 32 hexadecimal digits, which confirms decision 4. The server chooses them, and leaves out a `sys_id` that a program sends. | Ids that grow with time keep records in the order they were made. X2 keeps ids of imported records. |
| 12 | 2026-12-28 | T3 | A condition on a field that doesn't exist is left out. What the documentation has and Servidora doesn't is refused with 400. | The first is documented. Leaving out the second quietly would find more records than the program asked for. |
| 13 | 2026-12-28 | T3 | `!=`, `NOT IN` and `NOT LIKE` don't find records where the field is empty. | The documentation's examples say "populated by any value except". To check with X3. |
| 14 | 2026-12-28 | T3 | Text in queries is case-sensitive, also with `LIKE`. | The Table API's page says that values are. To check with X3. |
| 15 | 2026-12-28 | T3 | A limit above 10,000 is refused, not lowered. | A program that counts on its limit would skip records without knowing. |
| 16 | 2026-12-28 | T3 | Values that don't fit a field are refused with 400 and the field's name. Names that aren't fields are left out. | Shortened text would be lost without anyone knowing. Programs send fields that a table here doesn't have. |
| 17 | 2026-12-28 | T3 | A record is called by its field `name`, else `number`, else its first text. | The documentation has a setting for it, which T1 doesn't. |
| 18 | 2026-12-28 | T3 | A change that changes nothing leaves `sys_mod_count` and `sys_updated_on` as they are. | Programs that copy changes would otherwise see records change all the time. |
| 19 | 2026-12-28 | T3 | Errors are `{"error": {"message", "detail"}, "status": "failure"}`. | The documentation leaves the form open. ServiceNow's own client PySNC (MIT) names these three parts. |
| 20 | 2026-12-28 | T2 | Servidora brings the tables `task`, `sys_user` and `sys_user_group` along. The names and those of their fields come from the examples in the Table API's documentation. Labels and choices are our own. | Programs look for these names. |
| 21 | 2026-12-28 | T2 | The records of `sys_user` are the accounts. Passwords and who is an administrator can't be seen or changed there. | One list of people, and no way to become an administrator through records. |
| 22 | 2026-12-28 | T2 | Numbers have a prefix and at least 7 digits. A number is lost if saving the record fails. | Counting without gaps would make everyone who creates a task wait for the others. |
| 23 | 2026-12-28 | T4 | Without a rule that fits, there is no access. | The safe default. In ServiceNow's documentation, access is granted if no rule matches at all, and default rules keep that from happening. |
| 24 | 2026-12-28 | T4 | A table uses its own rules for an action, or else those of the nearest table that it extends. They also count in the lists of the tables above. | As documented for tables that extend another. |
| 25 | 2026-12-28 | T4 | A record that someone can't read is one that doesn't exist for them: 404, and an empty value where another record points to it. | An answer must not tell that it exists, or what it is called. |
| 26 | 2026-12-28 | T4 | Finding or sorting records by a field that someone can't read is refused. | Trying values one after another would tell what is in it. |
| 27 | 2026-12-28 | T4 | Tables for people, groups, members and roles have the documented names. Only administrators change them, whatever the rules say. | Otherwise someone could give themselves more rights. |
| 28 | 2026-12-28 | T4 | Agents read, create and change tasks. Others read the tasks that they opened. `agent` is our own name. | Something has to work after installing. Administrators can change these rules. |
| 29 | 2026-12-28 | T5 | The history of a record is deleted with it. The administration log keeps who deleted it, its ID and its name, and is never shortened. | Someone who deletes a record because of what is in it expects that it is gone. [Design](../superpowers/specs/2026-12-28-t5-history-design.md) |
| 30 | 2026-12-28 | T5 | Servidora has its own API for the history. The documented tables for it can't be read through the Table API. | T5 is about the pages. X3 shows whether programs need them. |
| 31 | 2026-12-28 | T8 | Tables and fields can be hidden from the pages, never deleted. The Table API still has them. | A mistake can be undone, and no program breaks. [Design](../superpowers/specs/2026-12-28-t8-table-admin-design.md) |
| 32 | 2026-12-28 | T8 | Changes to tables, fields, forms and rules are undone from the administration log. | It has what was there before, so no second store of versions is needed. |
| 33 | 2026-12-28 | Q1 | Catalog categories and items are records, in tables with the documented names `sc_category` and `sc_cat_item`. Their questions aren't. | Items get forms, access rules and a history without new code. Questions only make sense together and in order. [Design](../superpowers/specs/2026-12-28-q1-catalog-design.md) |
| 34 | 2026-12-28 | Q1 | Questions have the kinds of fields, without journals. | Answers can be checked, shown and put in fields the same way. |
| 35 | 2026-12-28 | Q2 | An item of a request is done when its last task is closed, and a request when its last item is. If everything below was cancelled, it is cancelled. | Nobody has to close anything twice. [Design](../superpowers/specs/2026-12-28-q2-requests-design.md) |
| 36 | 2026-12-28 | Q2 | In `sc_request`, `sc_req_item` and `sc_task`, the state decides about `active`, `closed_at` and `closed_by`. | Programs send one or the other. Contradictions would stop a request halfway. |
| 37 | 2026-12-28 | Q3 | If a manager is unknown or inactive, a group chosen with the item is asked, else administrators. Someone who is away chooses a deputy. | A request never waits for nobody. [Design](../superpowers/specs/2026-12-28-q3-approvals-design.md) |
| 38 | 2026-12-28 | Q3 | Nobody approves their own request, unless they are the only administrator. | That is what an approval is for. |
| 39 | 2026-12-28 | Q3 | Approvals are records in `sysapproval_approver`, with the documented fields. The states `requested` and `cancelled` are documented, `approved` and `rejected` are assumed. One refusal refuses. | Programs look for these names. To check with X3. |
| 40 | 2026-12-28 | H1 | Changes and their tasks are records in `change_request` and `change_task`, with the documented fields and the documented values of the state, from -5 to 4. The values `low`, `moderate` and `high` of the risk, `emergency` of the type, and those of the result are assumed. | Programs look for these names. To check with X3. [Design](../superpowers/specs/2026-12-28-h1-changes-design.md) |
| 41 | 2026-12-28 | H1 | A table can have its own choices for a field that it inherits. In lists of the table above, each record shows the label from its own table. | A change has other states than a task, in the same field. |
| 42 | 2026-12-28 | H1 | What was approved of a change can't be edited afterwards. It has to go back to New, and then needs its approvals again. A refusal also sets it back to New. | Otherwise something else could be done than what was approved. |
| 43 | 2026-12-28 | H1 | Standard changes need no approval, and take their whole plan from a template that a `change_manager` keeps. The role's name is our own. | The template is what was agreed on. |
| 44 | 2026-12-28 | H1 | Changes clash if their planned times overlap. Those of the same group or person come first. A clash is shown and never stops a change. | Without configuration items, nothing better is known. People decide whether it matters. |
| 45 | 2026-12-28 | T7 | Save rules have our own form and API. They use the conditions of access rules, run with Servidora's rights, and count for tables that extend theirs. Tables that decide who can do what have none. | A rule must work the same whoever saves. [Design](../superpowers/specs/2026-12-28-t7-save-rules-design.md) |
