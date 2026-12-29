-- Roles, who has them, and rules that say what a role may do.
ALTER TABLE tables ADD link boolean NOT NULL DEFAULT false; -- its records go away with either record that they join

INSERT INTO tables (name, label, storage, link) VALUES
    ('sys_user_role',      'Role',             'records.sys_user_role',      false),
    ('sys_user_has_role',  'Role of a person', 'records.sys_user_has_role',  true),
    ('sys_group_has_role', 'Role of a group',  'records.sys_group_has_role', true),
    ('sys_user_grmember',  'Group member',     'records.sys_user_grmember',  true);

CREATE TABLE records.sys_user_role (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    class       integer NOT NULL REFERENCES tables,
    version     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by  text NOT NULL,
    name        varchar(100) NOT NULL UNIQUE,
    description varchar(1000)
);
CREATE TABLE records.sys_user_has_role (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    class      integer NOT NULL REFERENCES tables,
    version    integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    role_id    uuid NOT NULL REFERENCES records.sys_user_role ON DELETE CASCADE,
    UNIQUE (user_id, role_id)
);
CREATE TABLE records.sys_group_has_role (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    class      integer NOT NULL REFERENCES tables,
    version    integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL,
    group_id   uuid NOT NULL REFERENCES records.sys_user_group ON DELETE CASCADE,
    role_id    uuid NOT NULL REFERENCES records.sys_user_role ON DELETE CASCADE,
    UNIQUE (group_id, role_id)
);
CREATE TABLE records.sys_user_grmember (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    class      integer NOT NULL REFERENCES tables,
    version    integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    group_id   uuid NOT NULL REFERENCES records.sys_user_group ON DELETE CASCADE,
    UNIQUE (user_id, group_id)
);

-- For deleting a role or a group.
CREATE INDEX sys_user_has_role_role_id ON records.sys_user_has_role (role_id);
CREATE INDEX sys_group_has_role_role_id ON records.sys_group_has_role (role_id);
CREATE INDEX sys_user_grmember_group_id ON records.sys_user_grmember (group_id);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.storage
FROM (VALUES
    ( 1, 'sys_user_role',      'name',        'Name',        'text',      true,  100,  NULL,             'name'),
    ( 2, 'sys_user_role',      'description', 'Description', 'text',      false, 1000, NULL,             'description'),
    ( 3, 'sys_user_has_role',  'user',        'Person',      'reference', true,  NULL, 'sys_user',       'user_id'),
    ( 4, 'sys_user_has_role',  'role',        'Role',        'reference', true,  NULL, 'sys_user_role',  'role_id'),
    ( 5, 'sys_group_has_role', 'group',       'Group',       'reference', true,  NULL, 'sys_user_group', 'group_id'),
    ( 6, 'sys_group_has_role', 'role',        'Role',        'reference', true,  NULL, 'sys_user_role',  'role_id'),
    ( 7, 'sys_user_grmember',  'user',        'Person',      'reference', true,  NULL, 'sys_user',       'user_id'),
    ( 8, 'sys_user_grmember',  'group',       'Group',       'reference', true,  NULL, 'sys_user_group', 'group_id')
) f (position, table_name, name, label, type, mandatory, length, target, storage)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

-- A rule allows something. Without one that fits, nobody but administrators can.
CREATE TABLE access_rules (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_id  integer NOT NULL REFERENCES tables,
    field_id  integer REFERENCES fields,
    action    text NOT NULL CHECK (action IN ('read', 'create', 'write', 'delete')),
    -- NULL is everyone who is signed in. A role with rules can't be deleted: a
    -- field without its rule would be free for all.
    role_id   uuid REFERENCES records.sys_user_role,
    condition text NOT NULL DEFAULT '' -- an encoded query, for rules about records
);
CREATE INDEX access_rules_role_id ON access_rules (role_id);

INSERT INTO records.sys_user_role (class, created_by, updated_by, name, description)
SELECT id, 'servidora', 'servidora', 'agent', 'Works on tasks' FROM tables WHERE name = 'sys_user_role';

INSERT INTO access_rules (table_id, field_id, action, role_id, condition)
SELECT t.id, f.id, r.action, role.id, r.condition
FROM (VALUES
    ( 1, 'sys_user',          NULL,         'read',   NULL,    ''),
    ( 2, 'sys_user_group',    NULL,         'read',   NULL,    ''),
    ( 3, 'sys_user_grmember', NULL,         'read',   NULL,    ''),
    ( 4, 'task',              NULL,         'read',   'agent', ''),
    ( 5, 'task',              NULL,         'read',   NULL,    'opened_by=javascript:gs.getUserID()'),
    ( 6, 'task',              NULL,         'create', 'agent', ''),
    ( 7, 'task',              NULL,         'write',  'agent', ''),
    ( 8, 'task',              'work_notes', 'read',   'agent', ''),
    ( 9, 'task',              'work_notes', 'write',  'agent', '')
) r (position, table_name, field, action, role, condition)
JOIN tables t ON t.name = r.table_name
LEFT JOIN fields f ON f.table_id = t.id AND f.name = r.field
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

UPDATE tables_revision SET revision = revision + 1;
