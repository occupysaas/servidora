-- Which record a row of an imported file became, by what the file calls it. A
-- later import finds the record again, and other files can point to it.
CREATE TABLE import_keys (
    table_id   integer NOT NULL REFERENCES tables, -- the topmost one
    source_key text NOT NULL CHECK (source_key <> '' AND length(source_key) <= 500),
    record_id  uuid NOT NULL, -- can be gone
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    PRIMARY KEY (table_id, source_key)
);
CREATE INDEX import_keys_record_id ON import_keys (record_id);
