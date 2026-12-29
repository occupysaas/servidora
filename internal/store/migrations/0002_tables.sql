-- Tables and fields that people define. Each has a real table in the schema
-- "records", named after its number: records.t5 with columns f12, f13 and so on.
CREATE SCHEMA records;

CREATE TABLE tables (
    id         integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL UNIQUE,
    label      text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE fields (
    id         integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_id   integer NOT NULL REFERENCES tables,
    name       text NOT NULL,
    label      text NOT NULL,
    type       text NOT NULL,
    mandatory  boolean NOT NULL DEFAULT false,
    max_length integer CHECK ((max_length IS NOT NULL) = (type = 'text')),
    decimals   integer CHECK ((decimals IS NOT NULL) = (type = 'number')),
    target     integer REFERENCES tables CHECK ((target IS NOT NULL) = (type = 'reference')),
    UNIQUE (table_id, name)
);

CREATE TABLE field_choices (
    field_id integer NOT NULL REFERENCES fields,
    value    text NOT NULL,
    label    text NOT NULL,
    active   boolean NOT NULL,
    position integer NOT NULL,
    PRIMARY KEY (field_id, value)
);

-- One row. The number grows with every change to the tables above, so that each
-- server knows when what it remembers is out of date.
CREATE TABLE tables_revision (
    revision bigint NOT NULL
);
INSERT INTO tables_revision VALUES (1);
