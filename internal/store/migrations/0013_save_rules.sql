-- T7: Deterministic rules evaluated when a record is saved (default, set, require).
CREATE TABLE save_rules (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_id   integer NOT NULL REFERENCES tables,
    name       text NOT NULL CHECK (name <> ''),
    when_event text NOT NULL CHECK (when_event IN ('create', 'update', 'both')),
    condition  text NOT NULL DEFAULT '',
    action     text NOT NULL CHECK (action IN ('require', 'default', 'set')),
    field_id   integer NOT NULL REFERENCES fields,
    value      text NOT NULL DEFAULT '',
    position   integer NOT NULL DEFAULT 0,
    active     boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX save_rules_table_id ON save_rules (table_id, position, id);

UPDATE tables_revision SET revision = revision + 1;
