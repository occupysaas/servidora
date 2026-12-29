-- What people wrote in journal fields. Entries are only added, and go away with
-- their record. The record can be in any table, so the database can't check it.
CREATE TABLE journal_entries (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    record_id  uuid NOT NULL,
    field_id   integer NOT NULL REFERENCES fields,
    body       text NOT NULL,
    created_at timestamptz NOT NULL,
    created_by text NOT NULL
);
CREATE INDEX journal_entries_record ON journal_entries (record_id, field_id, id);
