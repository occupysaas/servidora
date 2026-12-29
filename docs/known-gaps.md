# Known gaps

What doesn't work yet and isn't an item on the [roadmap](paths/README.md) by itself.
Some of it is among the ideas to [vote](voting.md) for.

| Since | Gap | Until then |
|---|---|---|
| F4 | People can't change or reset their own password. | Whoever runs the server uses `servidora set-password`. |
| F4 | There are no pages for accounts or API tokens. | `servidora add-user`, and the API for tokens. |
| F4 | One sign-in provider, without groups from it. Someone needs an account before their first single sign-on. | `servidora add-user -no-password` |
| F4 | Pull requests aren't checked against GitHub's list of vulnerable packages. That needs a public repository. | `security.yml` checks each week and when packages change on `main`. |
| F4 | If a proxy isn't named in `SERVIDORA_PROXIES`, or someone on your own private network pretends to be one, wrong passwords are only counted for each account, not for each network. Counting them for the proxy would lock everyone out at once. | Name your proxies. The log warns when one isn't named. |
| T1 | Tables and fields can't be deleted, and their names for programs can't change. | Hide them, or change the label. |
| T1 | A field can't be unique. | |
| T3 | Times in "display" values are in UTC, not in the person's time zone. | |
| T3 | The Table API answers and reads JSON only, not XML. | Programs ask for `application/json`. |
| T3 | Programs sign in with an email address and an API token as the password, or with the token alone. There is no OAuth. | |
| T3 | Queries can't have hierarchies, related lists, "dynamic" values, relative times or scripts other than the ones that `docs/compat/table-api.md` lists. | They are refused, never left out. |
| T3 | A value in a query can't contain `^`. | |
| T3 | A journal in the Table API shows its newest 100 entries, and at most 200,000 characters. | The journal page and API (S5) show all entries with pagination. |
| T3 | Deleting a record can empty a mandatory field that points to it. | Programs see it as a change of that record. |
| T2 | No table can extend `sys_user`. | Add fields to it. |
| T2 | Only the fields that Servidora brings along have a value for new records that come without one. | |
| T2 | Two records can have the same number if a program sends its own. | |
| T4 | Only administrators can change people, groups, their members and roles. Nobody can manage just their own group, or change their own name. | |
| T4 | A role can't contain another, and a group can't be in another. | Give a group several roles. |
| T4 | Rules can only allow. There are none that forbid something to someone who another rule allows it. | |
| T4 | If no two records can have the same value, for example a number, a refused change tells that a record with this value exists, even to someone who can't read it. | |
| T6 | The filter dialog can't make conditions with "or", or about fields of a referenced record. | Put the query in the address, after `?query=`. |
| T6 | Finding a record by its name reads all names of a table, which can be slow for very large ones. | |
| T6 | Names of tables, fields and choices are only in the language that someone entered them in. | |
| T5 | An earlier value or a deleted record can't be brought back. | The history shows earlier values. |
| T5 | The administration log can't be searched, and doesn't have what `servidora add-user` and `servidora set-password` do, nor who signed in. | `SELECT * FROM admin_log` in the database. |
| T5 | Deleting a record that very many others point to takes long, because each of them changes: 13 seconds for a person who opened 400,000 tasks. | Make people inactive instead. |
| T8 | If two administrators arrange the form of a table at the same time, the last one wins. | The administration log has both, and can undo. |
| T8 | There is one form for each table, the same for everyone. | Rules hide fields from people who may not read them. |
| Q1 | A question can't depend on the answer to another, and can't take a file. | Ask it anyway, and attach files to the request after sending it (S5). |
| Q1 | An item is for everyone or for one role. | Give the role to groups. |
| Q1 | Only administrators can add a question that points to records, because it needs the list of all tables. | |
| Q1 | The catalog offers at most 200 categories to choose from, by name. | Search finds items of all of them. |
| Q2 | The tasks of an item open one after the other, never at the same time. | Make further tasks by hand and choose the item in them. |
| Q2 | Whoever asked can't change or cancel their request. | Ask an agent, or add a comment (S5). |
| Q2 | If the open task of an item is deleted, the next one doesn't open. Only administrators can delete tasks. | Close the item, or open it again. |
| Q2 | If an administrator adds a field to one of the three tables that needs a value and has no default, nobody can send requests. | Give the field a default. |
| Q3 | Emails are in English, because accounts have no language yet. The page behind the link has all languages. | |
| Q3 | Emails about approvals are the only ones. Nobody gets an email when their request is approved or refused. | "My requests" shows it. |
| Q3 | If someone becomes inactive after they were asked, nobody else is asked. | An administrator answers for them. |
| Q3 | Someone who becomes a deputy gets no email about what was asked before. | It is on their "Approvals" page. |
| Q3 | An email can arrive twice if the mail server's answer got lost. | One answer counts. |
| H1 | Changes at the same time are found by their times, groups and people, not by the configuration items that they change. There are no times in which changes are forbidden. | The calendar shows what else is planned. |
| H1 | Everyone in the assignment group is asked to assess a change, and the first answer counts. | |
| H1 | The same people authorize all changes, whatever their risk. | Choose a group in which all must approve. |
| H1 | A change that repeats has to be made each time. | Standard changes take their plan from a template. |
| H1 | The states of changes can't be edited in the administration. Neither can choices that a table has of its own for a field that it inherits. | |
| H1 | Programs that count on ServiceNow's values for risk, type and result may need other ones. | The labels are the usual ones. X3 checks the values. |
| H1 | If a group is deleted, it disappears from changes that were approved with it. | They can't start without a group. Make groups inactive, or set the change back to New. |
| T7 | Save rules have no page. | Administrators set them through the API, and undo them in the administration log. |
| T7 | On the pages, a field that always needs a value has to be filled in even if a save rule would do it. | Make the field optional and add a rule that requires it. |
| T7 | Save rules don't count for tasks that the catalog makes, nor for other steps that Servidora takes by itself. | They count as soon as someone changes the task. |
| S1 | The table that gives the priority for impact and urgency has no page and no API. | Choose the priority by hand, or add a save rule. |
| S1 | People who aren't agents can't edit fields of their incident after they reported it. | They can add comments and attach files (S5). |
| X2 | When a record was made and last changed isn't imported. It is the time of the import. | Import it into a field of your own. |
| X2 | Only the current values are imported, without history, comments or files. | S5 brings comments and files. |
| X2 | An import can't empty a field. | Empty it by hand or through the API. |
| X2 | If two systems call different records the same, for example 1, 2 and 3, a file from the second one finds the records of the first. | Mark a column that goes into a field, or make the values different first. |
| X2 | Requests and changes that are closed already may be refused, because their own checks count for imports too. | The report says which rows. |
| X2 | If the connection breaks during an import, up to 8 seconds of rows may be saved without the page knowing. Going on imports them again. | Mark a column that says which record a row is. Then they only change. |
| H3 | Incidents and changes don't say which configuration item they are about. | Administrators can add a field that points to `cmdb_ci`. |
| H3 | The class of an item can't change afterwards. | Make a new item, and delete the old one. |
| H3 | The map shows at most 200 items, and 5 steps. | Open one of the items to see what is around it. |
| S2 | A person can be assigned who isn't a member of the assignment group. | |
| S2 | Rules don't share tasks out between the members of a group, and don't look at who is away. | The group decides who does it. |
| S7 | Everyone sees the work queue in the menu, also people who don't work on tasks. For them it is empty. | |
| S7 | If two people take a task within the same moment, the later one gets it. | The page shows who has it, and the history who had it. |
| S7 | The work queue doesn't update by itself while someone looks at it. | Use Refresh, or come back to the tab. |
| S7 | The buttons to take a task and pass it on are there even if the person may not do that, for example for the group of a change that is planned already. | The server refuses it and says why. |
| S6 | Linked article titles and space names are cached when linked and are not automatically refreshed when a Sophidora page is renamed or deleted. | Open the link in Sophidora, or unlink and re-link the page. |
| S6 | Before Sophidora adds full-text search (`/api/sophidora/1/search`), suggestions fall back to matching titles among the 50 most recently modified current pages. | Type a title keyword in the suggestion search box, or link by URL. |
| S6 | An agent can find every page that Servidora's account may read in Sophidora, also ones that they couldn't open there themselves. | Give that account only the spaces that all agents may read. |
| S6 | An article that is started from an incident has English headings. | Change them in Sophidora. |
| G1 | Comments are not copied between Servidora and Gidora. | Open the linked Gidora issue from the incident or problem. |
| G1 | Existing Gidora issues cannot be linked manually by key from Servidora; only issues created from an incident or problem are tracked. | Create the bug from the incident or problem in Servidora. |
| G1 | When Gidora moves to another address, the issues that were linked before keep their last status. | Open them in Gidora. |
| G1 | Gidora's API token and webhook secret are stored in the database as they are, and Gidora may have an address without encryption. | Protect the database and its backups, and use an `https://` address. |
| S3 | Service level targets don't send emails or run flows when warning or breach is reached. | Check the "At warning" and "Breached targets" lists on `task_sla`, or wire flows in W1. |
| S3 | Contracts are out of scope; targets match tasks by encoded-query conditions on the task table family. | Filter on task fields such as priority, category, or assignment group. |
| W1 | Flows have no scripting, and approval steps only work on tables that extend `task`. | Combine conditions, approvals, tasks, waits, and record updates, or extend `task` for tables that need approvals. |
| W1 | Duration waits resume on the server's 5-second background tick rather than sub-second timers. | Use minute-granularity waits. |
| H2 | Trend detection and automatic grouping of similar incidents into a problem are not built. | Agents link incidents to a problem by hand. |
| H2 | Only agents see the known-error list by default. | Administrators can add a read rule on `problem` with `known_error=true`. |
| Q4 | The portal doesn't search articles, not even with Sophidora connected. | Set `SERVIDORA_KNOWLEDGE_URL` to link to the articles from the portal home. |
| Q4 | Portal branding (name, same-origin logo, colour) is set through environment variables rather than an administration page. | Set `SERVIDORA_PORTAL_NAME`, `SERVIDORA_PORTAL_LOGO`, and `SERVIDORA_PORTAL_COLOR`. |
| X1 | The Attachment API has no encryption contexts, and files are capped at 10 MiB and 100 per record. | |
| X1 | The Import Set API runs synchronously directly into a table without staging transform maps or scripts, and `insertMultiple` accepts at most 1,000 rows per request. | Split larger feeds into chunks, or use file imports (X2) for custom column mapping. |
| X1 | The Service Catalog API exposes one default catalog without pricing, delivery times, or scripted record producers. | |
| X1 | Batch API (`/api/now/v1/batch`) and Scripted REST APIs are not implemented. | Call the Table, Attachment, Aggregate, Import Set, and Service Catalog endpoints directly. |
| S4 | Servidora ingests email via its HTTP webhook (`/api/servidora/1/email/inbound`) or CLI pipe (`servidora ingest-email`) rather than polling an IMAP/POP3 mailbox directly. | Forward mail from your MTA, fetchmail, or cloud email worker with the rotated bearer token or pipe into `servidora ingest-email`. |
| S4 | Exchange Online leaves its own name out of `Authentication-Results`, so Servidora can't trust that header. | Let a mail server of your own, with OpenDMARC for example, check messages and hand them over. |
| S4 | The log of incoming and outgoing email grows without a limit. | |
| S4 | Outbound notifications render in English because user accounts do not store a preferred language yet. | Templates can be edited into your organization's language on the Email page. |
| P1 | Scheduled reports and emailed dashboard digests are out of scope. | Open a dashboard or export a report as CSV directly. |
| P1 | Grouped reports return at most 100 groups and time-series buckets are grouped in UTC rather than the viewer's local time zone. | Add a filter condition to narrow the records, or open the underlying list. |
