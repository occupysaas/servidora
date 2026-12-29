# Servidora: roadmap design

Status: draft for maintainer approval (2026-12-28).

## Intent

Servidora is an open-source IT service desk on a general table engine, and programs written for ServiceNow's Table API can use it.

Companies are asking for a ServiceNow replacement. ServiceNow charges for each person who works tickets, and Servidora won't.

## Decisions

- **The table engine comes first.** Incidents, requests and changes are tables defined as data. No part of the engine knows what an incident is.
- **Try SalesCompel's engine before writing one.** It already has custom objects and fields, access rules, approvals, assignment rules, flows and reports in Go. Item F3 decides. It must gain tables that extend other tables, which SalesCompel's package guide doesn't list.
- **Real columns, not JSON.** SalesCompel measured both in its Plan 27 and kept typed tables and columns. Start from that decision and measure again only for extended tables.
- **Compatible from the start.** T3 serves records on the Table API's paths and parameters. Other ServiceNow APIs follow in the order customers need them.
- **Write the contract by hand.** The API lists on GitHub and APIs.io are made by a third party, and some files are marked derived or generated. Use them as an index of what exists, not as the contract.

## Release 0.1.0

24 of the 35 items make up 0.1.0. The [roadmap](../../paths/README.md) marks them.

## Not planned for 0.1.0

- Running ServiceNow scripts or plugins
- HR, security, finance and customer service apps
- Finding devices on the network
- AI agents

## The longest chain

This order decides how soon 0.1.0 can ship, whatever the number of people:

F1 → F3 → F4 → T1 → T3 → T4 → T8 → Q1 → Q2 → Q3 → L2 → L3

Give these items to the most available person first. Everything else can run beside them.

## Every plan keeps the same shape

1. Review ServiceNow's public changelog since the last plan, where the item is about compatibility.
2. Observe or read the permitted sources in `CLEAN_ROOM.md`, and record what you learned in your own words in `docs/compat/observations/`.
3. Storage, through a forward-only migration with an upgrade test.
4. API operations, with the source of each.
5. Behavior, with access checks on every read path.
6. Interface, translated and usable by keyboard.
7. Tests, including one with someone who isn't allowed.
8. Documentation, decisions and known gaps.

## Risks

- **Copied code drifts from its sibling.** A security fix in one project must reach the other. F2 or F4 records the source commit, and security fixes name the sibling repositories to check.
- **Too many projects at once.** Gidora is at release candidate 3. Its remaining release items come before new items here.
- **Agents agree with each other.** The reviewer of a task is never the model that wrote it.
