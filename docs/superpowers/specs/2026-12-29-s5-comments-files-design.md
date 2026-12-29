# S5: Comments, work notes and files

Status: built (2026-12-29).

## Goal

Give every record a paginated stream of comments and internal work notes, plus
attached files, with strict separation so internal work notes and internal files
never reach a requester.

## Decisions

### Comments, work notes and how they look different

Journal fields already live in `journal_entries` (from T3) and follow each
field's `access_rules` (from T4). On `task` (and every table that extends it,
including `incident`, `sc_request`, `sc_req_item`, `sc_task`, `change_request`
and `change_task`), `comments` is readable and writable by everyone who can read
the record, while `work_notes` requires the `agent` role for both read and
write. Any custom journal field whose `read` rules restrict it to specific roles
is treated as internal as well.

To prevent staff from posting an internal note as a public comment by mistake,
work notes are distinguished from comments across four channels at once (never
by colour alone, and working in light, dark and forced-colours modes as well as
RTL):

1. **Audience badge and label:** comments carry a quiet green badge
   (`Visible to requester`) alongside their field label; work notes carry a
   prominent red/accent badge (`Staff only`).
2. **Card framing:** comments use a standard surface with a solid green start
   border (`border-s-4 border-s-selected-rule`); work notes use a dashed accent
   outer border, a thick solid accent start border, and the soft tinted
   `--accent-soft` background.
3. **Composer framing:** when staff switch the composer to a work note, the
   composer panel adopts the same dashed accent border and soft background,
   displays an explicit warning that only staff see it, and changes the submit
   button from `Post comment` to `Add work note`.
4. **Requester isolation:** requesters never see the mode toggle, the `work_notes`
   field metadata, any `work_notes` entry, or any internal file anywhere in the
   API responses or DOM.

### Full paginated journal stream

`GET /api/servidora/1/records/{table}/{id}/journal` returns 50 entries per page,
newest first, using `before=<entry_id>` cursor pagination, solving T3's
100-entry / 200,000-character truncation for the web app. Only entries for
journal fields that the caller may read are returned. Requesting `?field=<name>`
for an unreadable field returns `403`.

`POST /api/servidora/1/records/{table}/{id}/journal` appends an entry to a
journal field (up to 100,000 characters) and bumps the record's version and
`updated_at`/`updated_by`. Anyone with record `write` access and field `write`
access may post to any journal field on non-protected tables. On the `task`
family, a requester who can `read` their own record (such as an incident or
request) may post to `comments` even without record-level `write` access, while
remaining forbidden from writing `work_notes` or modifying record fields.

### Attached files

Files are stored transactionally in PostgreSQL in two tables
(`record_attachments` for metadata and `record_attachment_data` for bytes) so
listing files never touches binary payloads, backups and upgrades preserve
attachments automatically, and deleting a record deletes its attachments in the
same transaction.

- **Endpoints:**
  - `GET /api/servidora/1/records/{table}/{id}/files`
  - `POST /api/servidora/1/records/{table}/{id}/files` (`multipart/form-data`, fields `file` and optional `internal`)
  - `GET /api/servidora/1/records/{table}/{id}/files/{fileId}`
  - `DELETE /api/servidora/1/records/{table}/{id}/files/{fileId}`
- **Validation:** maximum 10 MiB per file, maximum 100 files per record, non-empty
  files only; strict filename validation rejecting path separators (`/`, `\`),
  `..`, NUL bytes, control characters and names over 255 characters; server-side
  content sniffing (`http.DetectContentType` + magic byte checks) blocking
  HTML, SVG and executable binaries even if renamed (JavaScript only by its
  extension, because its text can't be told from any other); safe download
  headers (`Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`,
  `Content-Security-Policy: default-src 'none'; sandbox`, `Cache-Control: no-store`).
- **Access:** anyone who can read the record sees and downloads non-internal
  files. Internal files (`internal=true`) are only visible and downloadable to
  staff: whoever may read the `work_notes`, or in tables without them, every
  journal that only some roles read. Without such a journal, only administrators
  are staff; requesters receive `404` on direct access so existence is
  never revealed. Uploading requires record `write` access (or `comments` write
  on a readable `task` record for non-internal files); protected tables allow
  administrators only. Deleting requires record `write` access (or being the
  original uploader of a non-internal file on a record they can still upload to).

## Checks

- `internal/journal/files_test.go`: unit tests for filename/path-traversal
  validation and MIME sniffing / spoofing detection.
- `internal/server/journal_test.go`: end-to-end integration tests for comments,
  work notes, pagination, requester isolation (confirming notes and internal
  files never reach a requester via journal, parent table, Table API, history,
  or direct file endpoints), cross-user isolation, cross-record IDOR, file
  validation, and cascade deletion with records.
- `web/src/records/journal.test.ts`: frontend unit tests for file size
  formatting, client-side validation, and stream filtering.
- `web/e2e/journal.spec.ts`: browser tests verifying agent comments/work notes
  visual distinction, file upload/download/delete, requester isolation, dark/light
  themes, RTL, and axe-core accessibility.
