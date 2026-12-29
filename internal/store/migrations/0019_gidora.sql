-- G1: Gidora issue tracker integration (service-account settings, linked issues
-- on incidents/problems, and idempotent signed webhook delivery tracking).

CREATE TABLE gidora_settings (
    id                 smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    base_url           text NOT NULL,
    email              text NOT NULL,
    api_token          text NOT NULL,
    default_project    text NOT NULL DEFAULT '',
    default_issue_type text NOT NULL DEFAULT 'Bug',
    webhook_secret     text NOT NULL DEFAULT '',
    updated_at         timestamptz NOT NULL DEFAULT now(),
    updated_by         text NOT NULL DEFAULT ''
);

-- Links an incident or problem (which extend task) to a Gidora issue and caches
-- its latest known status. Deleting the task removes its links automatically.
CREATE TABLE gidora_issues (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    table_name        text NOT NULL,
    record_id         uuid NOT NULL REFERENCES records.task (id) ON DELETE CASCADE,
    -- The address it was made at. Another server can have the same numbers.
    server            text NOT NULL,
    issue_id          text NOT NULL DEFAULT '',
    issue_key         text NOT NULL,
    project_key       text NOT NULL,
    issue_type        text NOT NULL DEFAULT '',
    summary           text NOT NULL DEFAULT '',
    status_name       text NOT NULL DEFAULT '',
    status_category   text NOT NULL DEFAULT '',
    priority_name     text NOT NULL DEFAULT '',
    resolution_name   text NOT NULL DEFAULT '',
    issue_url         text NOT NULL DEFAULT '',
    deleted_in_gidora boolean NOT NULL DEFAULT false,
    created_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    created_by_name   text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    synced_at         timestamptz NOT NULL DEFAULT now(),
    last_event_at     bigint NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX gidora_issues_once_idx ON gidora_issues (record_id, server, issue_id) WHERE issue_id <> '';
CREATE INDEX gidora_issues_record_idx ON gidora_issues (record_id, created_at DESC, id DESC);
CREATE INDEX gidora_issues_key_idx ON gidora_issues (issue_key);
CREATE INDEX gidora_issues_issue_id_idx ON gidora_issues (issue_id) WHERE issue_id <> '';

-- Tracks X-Atlassian-Webhook-Identifier so duplicate deliveries are ignored.
CREATE TABLE gidora_webhook_deliveries (
    delivery_id text PRIMARY KEY,
    event_type  text NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX gidora_webhook_deliveries_received_idx ON gidora_webhook_deliveries (received_at);
