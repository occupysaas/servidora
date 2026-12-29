-- Rules that pick who gets a task. A group or person that was deleted leaves its
-- ID here, so that administrators see which rule needs another one.
CREATE TABLE assignment_rules (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_id  integer NOT NULL REFERENCES tables,
    name      text NOT NULL CHECK (name <> ''),
    condition text NOT NULL DEFAULT '',
    group_id  uuid,
    user_id   uuid,
    position  integer NOT NULL,
    active    boolean NOT NULL DEFAULT true,
    CHECK (group_id IS NOT NULL OR user_id IS NOT NULL)
);
CREATE INDEX assignment_rules_table_id ON assignment_rules (table_id, position, id);

UPDATE tables_revision SET revision = revision + 1;
