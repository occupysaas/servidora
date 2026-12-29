-- Tables that extend another, and the ones that Servidora brings along.
-- storage is the name in the database of those. Others are named after their number.
ALTER TABLE tables
    ADD parent  integer REFERENCES tables,
    ADD prefix  text, -- of the numbers that new records get
    ADD storage text;
ALTER TABLE fields
    ADD storage text,
    ADD preset  text; -- the value if a new record comes without one; also "now" and "me"

-- People. Their records are the accounts, so there is only one list of them.
INSERT INTO tables (name, label, storage) VALUES ('sys_user', 'Person', 'public.users');
ALTER TABLE users
    ADD class      integer REFERENCES tables,
    ADD version    integer NOT NULL DEFAULT 0,
    ADD created_by text NOT NULL DEFAULT 'servidora',
    ADD updated_at timestamptz NOT NULL DEFAULT now(),
    ADD updated_by text NOT NULL DEFAULT 'servidora';
-- Whole seconds, like the times of every other record.
UPDATE users SET class = (SELECT id FROM tables WHERE name = 'sys_user'),
    created_at = date_trunc('second', created_at), updated_at = date_trunc('second', created_at);
ALTER TABLE users
    ALTER created_at SET DEFAULT date_trunc('second', now()),
    ALTER updated_at SET DEFAULT date_trunc('second', now());
DO $$ BEGIN
    EXECUTE format('ALTER TABLE users ALTER class SET NOT NULL, ALTER class SET DEFAULT %s', (SELECT id FROM tables WHERE name = 'sys_user'));
END $$;

INSERT INTO tables (name, label, storage) VALUES ('sys_user_group', 'Group', 'records.sys_user_group');
CREATE TABLE records.sys_user_group (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    class       integer NOT NULL REFERENCES tables,
    version     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  text NOT NULL,
    name        varchar(100),
    description varchar(1000),
    manager     uuid REFERENCES users ON DELETE SET NULL,
    active      boolean NOT NULL DEFAULT false
);

INSERT INTO tables (name, label, prefix, storage) VALUES ('task', 'Task', 'TASK', 'records.task');
CREATE TABLE records.task (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    class             integer NOT NULL REFERENCES tables,
    version           integer NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    created_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    updated_by        text NOT NULL,
    number            varchar(40),
    short_description varchar(255),
    description       varchar(32000),
    state             varchar(100),
    active            boolean NOT NULL DEFAULT false,
    priority          varchar(100),
    assignment_group  uuid REFERENCES records.sys_user_group ON DELETE SET NULL,
    assigned_to       uuid REFERENCES users ON DELETE SET NULL,
    opened_at         timestamptz,
    opened_by         uuid REFERENCES users ON DELETE SET NULL,
    due_date          timestamptz,
    closed_at         timestamptz,
    closed_by         uuid REFERENCES users ON DELETE SET NULL,
    parent            uuid REFERENCES records.task ON DELETE SET NULL
);
-- What people look for most: a number, what is open, and what is new.
CREATE INDEX task_number ON records.task (number);
CREATE INDEX task_active ON records.task (class, id) WHERE active;
CREATE INDEX task_class ON records.task (class, id);
DO $$ BEGIN
    EXECUTE format('CREATE SEQUENCE records.n%s', (SELECT id FROM tables WHERE name = 'task'));
END $$;

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.preset, f.name
FROM (VALUES
    ( 1, 'sys_user',       'name',              'Name',              'text',      true,  255,   NULL,             NULL),
    ( 2, 'sys_user',       'email',             'Email',             'text',      true,  254,   NULL,             NULL),
    ( 3, 'sys_user',       'active',            'Active',            'yes_no',    false, NULL,  NULL,             'true'),
    ( 4, 'sys_user_group', 'name',              'Name',              'text',      true,  100,   NULL,             NULL),
    ( 5, 'sys_user_group', 'description',       'Description',       'text',      false, 1000,  NULL,             NULL),
    ( 6, 'sys_user_group', 'manager',           'Manager',           'reference', false, NULL,  'sys_user',       NULL),
    ( 7, 'sys_user_group', 'active',            'Active',            'yes_no',    false, NULL,  NULL,             'true'),
    ( 8, 'task',           'number',            'Number',            'text',      false, 40,    NULL,             NULL),
    ( 9, 'task',           'short_description', 'Short description', 'text',      false, 255,   NULL,             NULL),
    (10, 'task',           'description',       'Description',       'text',      false, 32000, NULL,             NULL),
    (11, 'task',           'state',             'State',             'choice',    false, NULL,  NULL,             '1'),
    (12, 'task',           'active',            'Active',            'yes_no',    false, NULL,  NULL,             'true'),
    (13, 'task',           'priority',          'Priority',          'choice',    false, NULL,  NULL,             '3'),
    (14, 'task',           'assignment_group',  'Assignment group',  'reference', false, NULL,  'sys_user_group', NULL),
    (15, 'task',           'assigned_to',       'Assigned to',       'reference', false, NULL,  'sys_user',       NULL),
    (16, 'task',           'opened_at',         'Opened',            'date_time', false, NULL,  NULL,             'now'),
    (17, 'task',           'opened_by',         'Opened by',         'reference', false, NULL,  'sys_user',       'me'),
    (18, 'task',           'due_date',          'Due',               'date_time', false, NULL,  NULL,             NULL),
    (19, 'task',           'closed_at',         'Closed',            'date_time', false, NULL,  NULL,             NULL),
    (20, 'task',           'closed_by',         'Closed by',         'reference', false, NULL,  'sys_user',       NULL),
    (21, 'task',           'parent',            'Parent',            'reference', false, NULL,  'task',           NULL),
    (22, 'task',           'comments',          'Comments',          'journal',   false, NULL,  NULL,             NULL),
    (23, 'task',           'work_notes',        'Work notes',        'journal',   false, NULL,  NULL,             NULL)
) f (position, table_name, name, label, type, mandatory, length, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.value::int
FROM (VALUES ('state', '1', 'Open'), ('state', '2', 'In progress'), ('state', '3', 'Done'), ('state', '4', 'Cancelled'),
    ('priority', '1', 'Critical'), ('priority', '2', 'High'), ('priority', '3', 'Medium'), ('priority', '4', 'Low')) c (field, value, label)
JOIN fields f ON f.name = c.field JOIN tables t ON t.id = f.table_id AND t.name = 'task';

UPDATE tables_revision SET revision = revision + 1;
