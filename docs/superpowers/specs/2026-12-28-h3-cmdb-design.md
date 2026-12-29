# H3: Configuration items

Status: built, revised in review (2026-12-29).

## Goal

Items, their classes and their relationships, with a map of what depends on what,
and a file import that finds the items that are there already.

## Decisions

### Everything is a record

Items, relationships and kinds of relationships are tables like all others. So the
Table API, access rules, history, save rules, lists, forms and the import count for
them, and none of that is written twice.

| Table | Extends | Own fields |
|---|---|---|
| `cmdb_ci` (Configuration item) | – (numbers start with `CI`) | `number`, `name`, `asset_tag`, `serial_number`, `environment`, `operational_status`, `ip_address`, `owned_by`, `support_group`, `short_description` |
| `cmdb_ci_server` (Server) | `cmdb_ci` | `os`, `cpu_count`, `ram` |
| `cmdb_ci_service` (Business service) | `cmdb_ci` | `service_tier`, `url` |
| `cmdb_ci_appl` (Application) | `cmdb_ci` | `version`, `repository` |
| `cmdb_ci_computer` (Computer) | `cmdb_ci` | `model_number`, `assigned_to` |
| `cmdb_rel_type` (Kind of relationship) | – | `name` |
| `cmdb_rel_ci` (Relationship) | – | `parent`, `type`, `child` |

A kind has two names in one, such as `Depends on::Used by`: the parent depends on
the child, and the child is used by the parent. The documentation of the CMDB
Instance API shows names in this form, and `cmdb_ci_linux_server` and other
classes that administrators can add as tables of their own.

An item can't have a relationship to itself, and not the same one twice. A
relationship goes away with either of its items.

### Access

Agents read, add and change items and relationships, and delete relationships.
Only administrators delete items and change the kinds. Others see nothing, because
items show how a network is built. Access rules can change all of this.

### The map

`GET /api/servidora/1/cmdb/graph/{id}?depth=3` answers with the items around one:
down to what it depends on, and up to what depends on it, 1 to 5 steps far. Circles
are fine, and an item stands where it is nearest. The map has at most 200 items,
the nearest first, and 1,000 relationships, and says if there are more.

The map only has the items and relationships that the person may read, and doesn't
look behind an item that they may not. Without access to the item itself, the
answer is the same as if there were none.

It is a tab in the dialog of an item: a column for each step, what depends on the
item on the left and what it depends on on the right. A list below says the same
in words, also for people who don't see the drawing. New relationships are added
right there.

### Import

The [import of files](2026-12-28-x2-import-files-design.md) works for items too.
It suggests the serial number, the asset tag and the name to find items that are
there already.

## Checks

- `internal/server/cmdb_test.go`: classes, numbers, relationships, the map with
  circles and steps, what others see, the import twice, deleting an item.
- `web/src/cmdb/map.test.ts`: where the items stand.
- `web/e2e/items.spec.ts`: the map, adding to it, and going on from it.
