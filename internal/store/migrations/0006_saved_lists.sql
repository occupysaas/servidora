-- Lists of records that people come back to.
CREATE TABLE saved_lists (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    table_id   integer NOT NULL REFERENCES tables,
    user_id    uuid REFERENCES users ON DELETE CASCADE, -- NULL is a list for everyone
    name       varchar(100) NOT NULL,
    query      text NOT NULL DEFAULT '',   -- an encoded query, with the order
    columns    text[] NOT NULL DEFAULT '{}' -- names of fields; none for the usual ones
);
CREATE INDEX saved_lists_table_id ON saved_lists (table_id, user_id);
CREATE INDEX saved_lists_user_id ON saved_lists (user_id);

INSERT INTO saved_lists (table_id, name, query)
SELECT id, l.name, l.query FROM tables, (VALUES
    (1, 'Open tasks', 'active=true^ORDERBYDESCopened_at'),
    (2, 'Open tasks assigned to me', 'active=true^assigned_to=javascript:gs.getUserID()^ORDERBYpriority'),
    (3, 'Open tasks of my groups', 'active=true^assignment_groupINjavascript:gs.getUser().getMyGroups()^ORDERBYpriority')
) l (position, name, query) WHERE tables.name = 'task' ORDER BY l.position;
