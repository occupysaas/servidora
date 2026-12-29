-- What changed in records: one row for each field of a change. It goes away with
-- its record. The record can be in any table, so the database can't check it.
CREATE TABLE record_history (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    record_id uuid NOT NULL,
    version   integer NOT NULL, -- of the record after the change
    field_id  integer NOT NULL REFERENCES fields,
    old_value text, -- NULL is no value
    new_value text,
    at        timestamptz NOT NULL,
    by        text NOT NULL
);
CREATE INDEX record_history_record ON record_history (record_id, field_id, version DESC);

-- What administrators have to be able to look up later: changes to tables, to
-- who can do what, and deleted records. Servidora never deletes from it.
CREATE TABLE admin_log (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at         timestamptz NOT NULL DEFAULT date_trunc('second', clock_timestamp()),
    by         text NOT NULL,
    action     text NOT NULL,
    table_name text NOT NULL,
    record_id  uuid,
    detail     jsonb NOT NULL DEFAULT '{}'
);
