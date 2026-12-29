-- S4: Inbound and outbound service-desk email settings, notification templates,
-- thread watermarks, transactional outbox, and inbound audit/dedup log.

CREATE TABLE email_settings (
    id                 integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled            boolean NOT NULL DEFAULT false,
    reply_to           text NOT NULL DEFAULT '',
    unknown_sender     text NOT NULL DEFAULT 'reject' CHECK (unknown_sender IN ('reject', 'create_user', 'guest_incident')),
    allowed_domains    text[] NOT NULL DEFAULT '{}',
    -- The mail server whose Authentication-Results header says whether a sender is
    -- who the message says. Without it, no message is accepted.
    verified_by        text NOT NULL DEFAULT '',
    notify_on_create   boolean NOT NULL DEFAULT true,
    notify_on_comment  boolean NOT NULL DEFAULT true,
    notify_on_assign   boolean NOT NULL DEFAULT true,
    notify_on_resolve  boolean NOT NULL DEFAULT true,
    inbound_token_hash bytea,
    updated_at         timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by         text NOT NULL DEFAULT 'servidora'
);
INSERT INTO email_settings (id) VALUES (1);

CREATE TABLE email_templates (
    event      text PRIMARY KEY CHECK (event IN (
        'incident_created',
        'incident_commented',
        'incident_assigned',
        'incident_resolved',
        'task_commented'
    )),
    name       text NOT NULL,
    enabled    boolean NOT NULL DEFAULT true,
    subject    text NOT NULL,
    body       text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL DEFAULT 'servidora'
);

INSERT INTO email_templates (event, name, enabled, subject, body) VALUES
    ('incident_created',   'Incident created',   true, '[{number}] {short_description}',
     'Your incident {number} has been logged.' || E'\n\n' || 'Summary: {short_description}' || E'\n' || 'State: {state}' || E'\n' || 'Priority: {priority}' || E'\n\n' || 'Reply to this email to add a comment.'),
    ('incident_commented', 'Incident commented', true, 'Re: [{number}] {short_description}',
     '{actor} added a comment on incident {number}.' || E'\n\n' || 'Reply to this email to respond.'),
    ('incident_assigned',  'Incident assigned',  true, '[{number}] Assigned: {short_description}',
     'Incident {number} has been assigned.' || E'\n\n' || 'Summary: {short_description}' || E'\n' || 'Priority: {priority}' || E'\n' || 'Assigned to: {assigned_to}' || E'\n' || 'Group: {assignment_group}'),
    ('incident_resolved',  'Incident resolved',  true, '[{number}] Resolved: {short_description}',
     'Incident {number} has been marked as resolved.' || E'\n\n' || 'Summary: {short_description}' || E'\n\n' || 'If the problem persists, reply to this email to add a comment.'),
    ('task_commented',     'Task commented',     true, 'Re: [{number}] {short_description}',
     '{actor} added a comment on {number}.' || E'\n\n' || 'Reply to this email to respond.');

-- Cryptographic reply watermark per record, deleted when the record is deleted.
CREATE TABLE email_watermarks (
    token      text PRIMARY KEY,
    record_id  uuid NOT NULL UNIQUE,
    table_id   integer NOT NULL REFERENCES tables,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now())
);

-- Outbound notification queue and delivery log. The text is written when a
-- message is sent, from what the recipient may read then.
CREATE TABLE email_outbox (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    record_id   uuid,
    table_name  text NOT NULL DEFAULT '',
    event       text NOT NULL,
    recipient_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    recipient   text NOT NULL,
    actor       text NOT NULL DEFAULT '',
    entry_id    bigint, -- the comment
    subject     text NOT NULL DEFAULT '',
    message_id  text NOT NULL,
    status      text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed', 'suppressed')),
    last_error  text NOT NULL DEFAULT '',
    tries       integer NOT NULL DEFAULT 0,
    next_at     timestamptz NOT NULL DEFAULT now(),
    created_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    sent_at     timestamptz
);
CREATE INDEX email_outbox_next ON email_outbox (next_at, id) WHERE status = 'queued';
CREATE INDEX email_outbox_record ON email_outbox (record_id, id DESC) WHERE record_id IS NOT NULL;
CREATE INDEX email_outbox_message_id ON email_outbox (message_id);
CREATE INDEX email_outbox_recipient ON email_outbox (recipient_id);
CREATE UNIQUE INDEX email_outbox_entry ON email_outbox (entry_id, recipient_id) WHERE entry_id IS NOT NULL;

-- Audit log and Message-ID deduplication for inbound email.
CREATE TABLE email_inbound_log (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id  text NOT NULL DEFAULT '',
    sender      text NOT NULL,
    recipient   text NOT NULL DEFAULT '',
    subject     text NOT NULL DEFAULT '',
    action      text NOT NULL CHECK (action IN (
        'created_incident',
        'added_comment',
        'ignored_auto',
        'ignored_loop',
        'ignored_duplicate',
        'ignored_disabled',
        'rejected_unverified',
        'rejected_unknown_sender',
        'rejected_inactive_sender',
        'rejected_access',
        'rejected_invalid'
    )),
    reason      text NOT NULL DEFAULT '',
    record_id   uuid,
    table_name  text NOT NULL DEFAULT '',
    attachments integer NOT NULL DEFAULT 0,
    received_at timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE UNIQUE INDEX email_inbound_log_message_id ON email_inbound_log (message_id) WHERE message_id <> '';
CREATE INDEX email_inbound_log_record ON email_inbound_log (record_id, id DESC) WHERE record_id IS NOT NULL;
CREATE INDEX email_inbound_log_received ON email_inbound_log (received_at DESC, id DESC);
