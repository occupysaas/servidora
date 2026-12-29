-- Files attached to records. Metadata is separate from the bytes so listing
-- files stays small. Files go away with their record.
CREATE TABLE record_attachments (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    record_id    uuid NOT NULL,
    table_id     integer NOT NULL REFERENCES tables,
    file_name    text NOT NULL,
    content_type text NOT NULL,
    size_bytes   bigint NOT NULL CHECK (size_bytes >= 0),
    sha256       text NOT NULL,
    internal     boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by   text NOT NULL,
    uploader_id  uuid REFERENCES users ON DELETE SET NULL
);
CREATE INDEX record_attachments_record ON record_attachments (record_id, created_at DESC, id DESC);

CREATE TABLE record_attachment_data (
    attachment_id uuid PRIMARY KEY REFERENCES record_attachments ON DELETE CASCADE,
    content       bytea NOT NULL
);

-- Reading all readable journal entries of one record, newest first.
CREATE INDEX journal_entries_record_id ON journal_entries (record_id, id DESC);
