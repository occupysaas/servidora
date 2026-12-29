-- Configuration items in several classes, and how they depend on each other. All
-- of them are ordinary records.

INSERT INTO tables (name, label, prefix, storage)
VALUES ('cmdb_ci', 'Configuration item', 'CI', 'records.cmdb_ci');

CREATE TABLE records.cmdb_ci (
    id                 uuid PRIMARY KEY DEFAULT uuidv7(),
    class              integer NOT NULL REFERENCES tables,
    version            integer NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by         text NOT NULL,
    updated_at         timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by         text NOT NULL,
    number             varchar(40),
    name               varchar(255),
    asset_tag          varchar(100),
    serial_number      varchar(100),
    environment        varchar(100),
    operational_status varchar(100),
    ip_address         varchar(100),
    owned_by           uuid REFERENCES users ON DELETE SET NULL,
    support_group      uuid REFERENCES records.sys_user_group ON DELETE SET NULL,
    short_description  varchar(1000)
);
CREATE INDEX cmdb_ci_number ON records.cmdb_ci (number);
CREATE INDEX cmdb_ci_name_lower ON records.cmdb_ci (lower(name));
CREATE INDEX cmdb_ci_serial ON records.cmdb_ci (serial_number) WHERE serial_number IS NOT NULL AND serial_number <> '';
CREATE INDEX cmdb_ci_asset_tag ON records.cmdb_ci (asset_tag) WHERE asset_tag IS NOT NULL AND asset_tag <> '';
DO $$ BEGIN
    EXECUTE format('CREATE SEQUENCE records.n%s', (SELECT id FROM tables WHERE name = 'cmdb_ci'));
END $$;

INSERT INTO tables (name, label, parent, storage)
SELECT c.name, c.label, base.id, c.storage
FROM tables base
CROSS JOIN (VALUES
    ('cmdb_ci_server',   'Server',           'records.cmdb_ci_server'),
    ('cmdb_ci_service',  'Business service', 'records.cmdb_ci_service'),
    ('cmdb_ci_appl',     'Application',      'records.cmdb_ci_appl'),
    ('cmdb_ci_computer', 'Computer',         'records.cmdb_ci_computer')
) c (name, label, storage)
WHERE base.name = 'cmdb_ci';

CREATE TABLE records.cmdb_ci_server (
    id        uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    os        varchar(120),
    cpu_count numeric(18, 0),
    ram       numeric(18, 0)
);

CREATE TABLE records.cmdb_ci_service (
    id           uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    service_tier varchar(100),
    url          varchar(500)
);

CREATE TABLE records.cmdb_ci_appl (
    id         uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    version    varchar(100),
    repository varchar(500)
);

CREATE TABLE records.cmdb_ci_computer (
    id           uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    model_number varchar(120),
    assigned_to  uuid REFERENCES users ON DELETE SET NULL
);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, decimals, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, f.decimals, target.id, f.preset, f.storage
FROM (VALUES
    ( 1, 'cmdb_ci',          'number',             'Number',             'text',      false, 40,    NULL, NULL,             NULL,          'number'),
    ( 2, 'cmdb_ci',          'name',               'Name',               'text',      true,  255,   NULL, NULL,             NULL,          'name'),
    ( 3, 'cmdb_ci',          'asset_tag',          'Asset tag',          'text',      false, 100,   NULL, NULL,             NULL,          'asset_tag'),
    ( 4, 'cmdb_ci',          'serial_number',      'Serial number',      'text',      false, 100,   NULL, NULL,             NULL,          'serial_number'),
    ( 5, 'cmdb_ci',          'environment',        'Environment',        'choice',    false, NULL,  NULL, NULL,             'production',  'environment'),
    ( 6, 'cmdb_ci',          'operational_status', 'Operational status', 'choice',    false, NULL,  NULL, NULL,             '1',           'operational_status'),
    ( 7, 'cmdb_ci',          'ip_address',         'IP address',         'text',      false, 100,   NULL, NULL,             NULL,          'ip_address'),
    ( 8, 'cmdb_ci',          'owned_by',           'Owner',              'reference', false, NULL,  NULL, 'sys_user',       NULL,          'owned_by'),
    ( 9, 'cmdb_ci',          'support_group',      'Support group',      'reference', false, NULL,  NULL, 'sys_user_group', NULL,          'support_group'),
    (10, 'cmdb_ci',          'short_description',  'Description',        'text',      false, 1000,  NULL, NULL,             NULL,          'short_description'),
    (11, 'cmdb_ci_server',   'os',                 'Operating system',   'text',      false, 120,   NULL, NULL,             NULL,          'os'),
    (12, 'cmdb_ci_server',   'cpu_count',          'CPU cores',          'number',    false, NULL,  0,    NULL,             NULL,          'cpu_count'),
    (13, 'cmdb_ci_server',   'ram',                'Memory (MB)',        'number',    false, NULL,  0,    NULL,             NULL,          'ram'),
    (14, 'cmdb_ci_service',  'service_tier',       'Service tier',       'choice',    false, NULL,  NULL, NULL,             'tier2',       'service_tier'),
    (15, 'cmdb_ci_service',  'url',                'Service URL',        'text',      false, 500,   NULL, NULL,             NULL,          'url'),
    (16, 'cmdb_ci_appl',     'version',            'Version',            'text',      false, 100,   NULL, NULL,             NULL,          'version'),
    (17, 'cmdb_ci_appl',     'repository',         'Repository',         'text',      false, 500,   NULL, NULL,             NULL,          'repository'),
    (18, 'cmdb_ci_computer', 'model_number',       'Model',              'text',      false, 120,   NULL, NULL,             NULL,          'model_number'),
    (19, 'cmdb_ci_computer', 'assigned_to',        'Assigned to',        'reference', false, NULL,  NULL, 'sys_user',       NULL,          'assigned_to')
) f (position, table_name, name, label, type, mandatory, length, decimals, target, preset, storage)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES
    ('cmdb_ci',         'environment',        'production',  'Production',        1),
    ('cmdb_ci',         'environment',        'staging',     'Staging',           2),
    ('cmdb_ci',         'environment',        'development', 'Development',       3),
    ('cmdb_ci',         'operational_status', '1',           'Operational',       1),
    ('cmdb_ci',         'operational_status', '2',           'Not operational',   2),
    ('cmdb_ci',         'operational_status', '3',           'Under maintenance', 3),
    ('cmdb_ci',         'operational_status', '6',           'Retired',           4),
    ('cmdb_ci_service', 'service_tier',       'tier1',       'Tier 1 (Critical)', 1),
    ('cmdb_ci_service', 'service_tier',       'tier2',       'Tier 2 (Standard)', 2),
    ('cmdb_ci_service', 'service_tier',       'tier3',       'Tier 3 (Internal)', 3)
) c (table_name, field_name, value, label, position)
JOIN tables t ON t.name = c.table_name
JOIN fields f ON f.table_id = t.id AND f.name = c.field_name;

-- How two items belong together. Both names are in the name, first the one for
-- the parent: it depends on the child, and the child is used by it.
INSERT INTO tables (name, label, storage, link) VALUES
    ('cmdb_rel_type', 'Kind of relationship', 'records.cmdb_rel_type', false),
    ('cmdb_rel_ci',   'Relationship',         'records.cmdb_rel_ci',   true);
CREATE TABLE records.cmdb_rel_type (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    class      integer NOT NULL REFERENCES tables,
    version    integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL,
    name       varchar(120) NOT NULL UNIQUE
);
CREATE TABLE records.cmdb_rel_ci (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    class      integer NOT NULL REFERENCES tables,
    version    integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by text NOT NULL,
    parent     uuid NOT NULL REFERENCES records.cmdb_ci ON DELETE CASCADE,
    type       uuid NOT NULL REFERENCES records.cmdb_rel_type ON DELETE CASCADE,
    child      uuid NOT NULL REFERENCES records.cmdb_ci ON DELETE CASCADE,
    CHECK (parent <> child),
    UNIQUE (parent, child, type)
);
CREATE INDEX cmdb_rel_ci_child ON records.cmdb_rel_ci (child);
CREATE INDEX cmdb_rel_ci_type ON records.cmdb_rel_ci (type);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, storage)
SELECT t.id, f.name, f.label, f.type, true, f.length, target.id, f.name
FROM (VALUES
    (1, 'cmdb_rel_type', 'name',   'Name',   'text',      120,  NULL),
    (2, 'cmdb_rel_ci',   'parent', 'Parent', 'reference', NULL, 'cmdb_ci'),
    (3, 'cmdb_rel_ci',   'type',   'Kind',   'reference', NULL, 'cmdb_rel_type'),
    (4, 'cmdb_rel_ci',   'child',  'Child',  'reference', NULL, 'cmdb_ci')
) f (position, table_name, name, label, type, length, target)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO records.cmdb_rel_type (class, created_by, updated_by, name)
SELECT t.id, 'servidora', 'servidora', k.name FROM tables t, (VALUES
    (1, 'Depends on::Used by'), (2, 'Runs on::Runs'), (3, 'Hosted on::Hosts'), (4, 'Connects to::Connected by'), (5, 'Contains::Contained by'), (6, 'Members::Member of')
) k (position, name) WHERE t.name = 'cmdb_rel_type' ORDER BY k.position;

-- Agents keep the items. Others don't see them, because they show how a network
-- is built. Only administrators delete items and change the kinds.
INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, r.action, role.id, ''
FROM (VALUES
    (1, 'cmdb_ci', 'read'), (2, 'cmdb_ci', 'create'), (3, 'cmdb_ci', 'write'), (4, 'cmdb_rel_type', 'read'),
    (5, 'cmdb_rel_ci', 'read'), (6, 'cmdb_rel_ci', 'create'), (7, 'cmdb_rel_ci', 'write'), (8, 'cmdb_rel_ci', 'delete')
) r (position, table_name, action)
JOIN tables t ON t.name = r.table_name
JOIN records.sys_user_role role ON role.name = 'agent'
ORDER BY r.position;

INSERT INTO saved_lists (table_id, name, query)
SELECT id, l.name, l.query FROM tables, (VALUES
    (1, 'Items in operation', 'operational_status=1^ORDERBYname'),
    (2, 'Production', 'environment=production^ORDERBYname')
) l (position, name, query) WHERE tables.name = 'cmdb_ci' ORDER BY l.position;

UPDATE tables_revision SET revision = revision + 1;
