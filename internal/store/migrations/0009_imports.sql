-- X2: Track external source keys for idempotent re-imports and cross-file reference matching.
CREATE TABLE import_keys (
    table_id   integer NOT NULL REFERENCES tables,
    source_key text NOT NULL CHECK (source_key <> ''),
    record_id  uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    PRIMARY KEY (table_id, source_key)
);
CREATE INDEX import_keys_record_id ON import_keys (record_id);
