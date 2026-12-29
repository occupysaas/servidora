# S4: Email in and out

Status: built (2026-12-29).

## Goal

Let people report incidents and reply to existing tickets by email, send
customizable notification emails when tickets are created, commented on,
assigned, or resolved, and guarantee that automatic emails never trigger mail
loops and internal `work_notes` never leave Servidora over email.

## Decisions

### 1. Sender matching and unknown senders

Inbound emails identify the sender from the parsed `From` header (lowercased,
matching `users.email`). Anyone can write any address there, so it counts only if
the mail server named in the settings (`verified_by`) confirms its domain in the
topmost `Authentication-Results` header with its name: `dmarc=pass` for that
domain, or `dkim=pass` with a signature of exactly that domain if there is no
DMARC result. That server must remove such headers that come from outside (RFC
8601, section 5). Everything else is refused as `rejected_unverified`, also if no
server is named.

- **Active user match:** When `lower(users.email) = lower(from)` and
  `users.active = true`, the email acts as that person under Servidora's normal
  `access.Person` rules.
- **Inactive user:** If the address belongs to a deactivated account
  (`active = false`), the email is refused (`rejected_inactive_sender`) and no
  outbound email is sent.
- **Unknown sender (no account):** Administrators choose one of three policies
  in Email settings (default: `reject`):
  1. `reject` (default): Refuse the email (`rejected_unknown_sender`), log the
     receipt, and send no reply so Servidora never generates backscatter spam.
  2. `create_user`: Create an active passwordless non-administrator account
     (`users` row with empty `password_hash`, `administrator = false`) using
     the sender's display name (or email local-part) and open a new incident as
     that caller.
  3. `guest_incident`: Open a new incident with `contact_type = 'email'` and no
     `caller_id`/`opened_by`, prepending `From: <sender>` to the description
     without creating an account.
- **Optional domain allowlist (`allowed_domains`):** When non-empty, unknown
  senders under `create_user` or `guest_incident` are only accepted if their
  domain matches one of the configured domains; others are rejected as
  `rejected_unknown_sender`.
- **Existing tickets require access:** Unknown senders (`guest_incident`) can
  never append comments to an existing ticket. Even for matched active users,
  relying on watermark, `In-Reply-To`/`References`, or a ticket number in the
  subject still runs `records.Readable` and `comments` write checks so a user
  cannot inject comments into someone else's private ticket by guessing its
  number (`rejected_access`).

### 2. Loop and auto-responder suppression

Servidora never sends an outbound email in response to a suppressed or rejected
inbound email, and suppresses automatic inbound mail before creating or
updating any record:

- Empty `Return-Path: <>` or bounce envelopes.
- `Auto-Submitted` header with any value other than `no` (RFC 3834).
- `Precedence` header of `bulk`, `junk`, `list`, or `auto_reply`.
- Auto-reply / list headers: `X-Auto-Response-Suppress`, `X-Autoreply`
  (`yes`/`true`/`1`), `X-Autorespond`, `X-Failed-Recipients`, `List-Id`,
  `List-Unsubscribe`, or our own loop marker `X-Servidora-Origin`.
- Delivery/disposition report MIME types: `multipart/report`,
  `message/delivery-status`, `message/disposition-notification`.
- Own-address guard: sender equals `SERVIDORA_SMTP_FROM` or configured
  `reply_to` (`ignored_loop`).
- System/no-reply local-parts: `mailer-daemon`, `postmaster`, `noreply`,
  `no-reply`, `do-not-reply`, `donotreply`, `bounce`, `bounces`,
  `autoresponder`, `autoreply`, `daemon`, `null`.
- Idempotent `Message-ID` deduplication via unique index on
  `email_inbound_log.message_id` (`ignored_duplicate`).
- Never echo a comment back to its own author.
- Every outbound email carries `Auto-Submitted: auto-generated` and
  `X-Servidora-Origin: <site-host>`.

### 3. Threading and strict `work_notes` isolation

Inbound emails resolve an existing ticket in priority order:

1. **Cryptographic watermark** (`[Ref:MSG-<16 hex>]`) in `Subject`,
   `X-Servidora-Watermark`, or body, looked up in `email_watermarks`.
2. **`In-Reply-To` and `References`** headers matched against sent
   `email_outbox.message_id` / `thread_id` and previously ingested
   `email_inbound_log.message_id`.
3. **Subject ticket number** (e.g. `[INC0000001]` or `Re: INC0000001 ...`)
   matched against `records.task.number` (guarded by `records.Readable` for the
   sender's `access.Person`).

Matched replies append strictly to the public `comments` journal field (after
stripping quoted reply chains) and never touch `work_notes`. Outbound
notification hooks only fire for `comments` and never read, quote, or send
`work_notes` or `internal=true` attachments.

### 4. Safe inbound attachments

MIME attachments are parsed with depth and part caps (max 25 MiB raw message,
max 10 attachments per email, each up to S5's 10 MiB limit) and validated
through S5's `internal/journal` file validator (`ValidateAttachment`: strict
filename/path-traversal checks, blocked executable/active extensions, ELF/PE/
Mach-O magic-byte detection, HTML/SVG/script sniffing, and extension-vs-MIME
matching). Safe attachments are stored transactionally in `record_attachments`
with `internal = false`; unsafe attachments are dropped without breaking the
message body.

### 5. Outbound notifications, templates, and header/SSRF safety

Notifications use a transactional PostgreSQL outbox (`email_outbox`) drained by
a background worker (`inbound.Deliver`) using `FOR UPDATE SKIP LOCKED` with
exponential backoff, mirroring Q3's `approvals.Deliver`. The queue holds only who
hears about which change. The text is written when a message is sent, from what
the recipient may read then, and nothing is sent if the account ended, the
record can't be read any more or the notification was turned off:

- Five built-in templates seeded in `0026_email.sql` and editable by
  administrators: `incident_created`, `incident_commented`,
  `incident_assigned`, `incident_resolved`, and `task_commented`.
- Safe `{placeholder}` substitution (`{number}`, `{short_description}`,
  `{description}`, `{state}`, `{priority}`, `{caller}`, `{assigned_to}`,
  `{assignment_group}`, `{comment}`, `{actor}`, `{link}`, `{watermark}`) with
  no script evaluation; HTML bodies escape all interpolated values.
- Header-injection guards reject CR/LF/NUL/control characters in `To`,
  `Reply-To`, `Message-ID`, `In-Reply-To`, `References`, `Subject`, and
  `Watermark`.
- Link/SSRF guard verifies that outbound action links use `http`/`https`
  pointing strictly to Servidora's configured `SERVIDORA_URL` host. SMTP
  credentials remain environment-only (`SERVIDORA_SMTP_*`) and are never stored
  in or returned from the database.

### 6. Ingestion entry points and admin surface

- `POST /api/servidora/1/email/inbound` accepts raw `message/rfc822` or JSON
  `{"raw": "..."}`, authenticated by an administrator or a dedicated rotated
  bearer token (`servidora_in_...`, stored only as SHA-256 hash).
- `servidora ingest-email` reads a raw RFC 5322 email from `stdin` for MTA
  pipes (Postfix/Sendmail/fetchmail).
- Administrator APIs under `/api/servidora/1/email/*` (`settings`, `token`,
  `templates`, `log`) record changes in `admin_log` (`email_settings_changed`,
  `email_template_changed`, `email_token_changed`) with undo support for
  settings and templates.
- Admin UI at `/email` (`web/src/email/EmailPage.vue`) provides Settings,
  Templates, and Inbound/Outbound Activity tabs across all 5 locales (`en`,
  `de`, `fr`, `pt-BR`, `he`).
