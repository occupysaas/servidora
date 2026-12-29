-- H3: Configuration Management Database (CMDB) classes and relationships.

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
    owner              uuid REFERENCES users ON DELETE SET NULL,
    support_group      uuid REFERENCES records.sys_user_group ON DELETE SET NULL,
    description        varchar(32000)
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
    ram_gb    numeric(18, 0)
);

CREATE TABLE records.cmdb_ci_service (
    id           uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    service_tier varchar(100),
    url          varchar(500)
);

CREATE TABLE records.cmdb_ci_appl (
    id         uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    app_ver    varchar(100),
    repository varchar(500)
);

CREATE TABLE records.cmdb_ci_computer (
    id          uuid PRIMARY KEY REFERENCES records.cmdb_ci ON DELETE CASCADE,
    model       varchar(120),
    assigned_to uuid REFERENCES users ON DELETE SET NULL
);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, decimals, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, f.decimals, target.id, f.preset, f.storage
FROM (VALUES
    ( 1, 'cmdb_ci',          'number',             'Number',             'text',      false, 40,    NULL, NULL,             NULL,          'number'),
    ( 2, 'cmdb_ci',          'name',               'Name',               'text',      true,  255,   NULL, NULL,             NULL,          'name'),
    ( 3, 'cmdb_ci',          'asset_tag',          'Asset tag',          'text',      false, 100,   NULL, NULL,             NULL,          'asset_tag'),
    ( 4, 'cmdb_ci',          'serial_number',      'Serial number',      'text',      false, 100,   NULL, NULL,             NULL,          'serial_number'),
    ( 5, 'cmdb_ci',          'environment',        'Environment',        'choice',    false, NULL,  NULL, NULL,             'production',  'environment'),
    ( 6, 'cmdb_ci',          'operational_status', 'Operational status', 'choice',    false, NULL,  NULL, NULL,             'operational', 'operational_status'),
    ( 7, 'cmdb_ci',          'ip_address',         'IP address',         'text',      false, 100,   NULL, NULL,             NULL,          'ip_address'),
    ( 8, 'cmdb_ci',          'owner',              'Owner',              'reference', false, NULL,  NULL, 'sys_user',       NULL,          'owner'),
    ( 9, 'cmdb_ci',          'support_group',      'Support group',      'reference', false, NULL,  NULL, 'sys_user_group', NULL,          'support_group'),
    (10, 'cmdb_ci',          'description',        'Description',        'text',      false, 32000, NULL, NULL,             NULL,          'description'),
    (11, 'cmdb_ci_server',   'os',                 'Operating system',   'text',      false, 120,   NULL, NULL,             NULL,          'os'),
    (12, 'cmdb_ci_server',   'cpu_count',          'CPU cores',          'number',    false, NULL,  0,    NULL,             NULL,          'cpu_count'),
    (13, 'cmdb_ci_server',   'ram_gb',             'RAM (GB)',           'number',    false, NULL,  0,    NULL,             NULL,          'ram_gb'),
    (14, 'cmdb_ci_service',  'service_tier',       'Service tier',       'choice',    false, NULL,  NULL, NULL,             'tier2',       'service_tier'),
    (15, 'cmdb_ci_service',  'url',                'Service URL',        'text',      false, 500,   NULL, NULL,             NULL,          'url'),
    (16, 'cmdb_ci_appl',     'app_version',        'Version',            'text',      false, 100,   NULL, NULL,             NULL,          'app_ver'),
    (17, 'cmdb_ci_appl',     'repository',         'Repository',         'text',      false, 500,   NULL, NULL,             NULL,          'repository'),
    (18, 'cmdb_ci_computer', 'model',              'Model',              'text',      false, 120,   NULL, NULL,             NULL,          'model'),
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
    ('cmdb_ci',         'operational_status', 'operational', 'Operational',       1),
    ('cmdb_ci',         'operational_status', 'degraded',    'Degraded',          2),
    ('cmdb_ci',         'operational_status', 'maintenance', 'Under maintenance', 3),
    ('cmdb_ci',         'operational_status', 'retired',     'Retired',           4),
    ('cmdb_ci_service', 'service_tier',       'tier1',       'Tier 1 (Critical)', 1),
    ('cmdb_ci_service', 'service_tier',       'tier2',       'Tier 2 (Standard)', 2),
    ('cmdb_ci_service', 'service_tier',       'tier3',       'Tier 3 (Internal)', 3)
) c (table_name, field_name, value, label, position)
JOIN tables t ON t.name = c.table_name
JOIN fields f ON f.table_id = t.id AND f.name = c.field_name;

-- Directed CI dependency relationships (no self loops, no duplicate edges).
CREATE TABLE cmdb_rel_ci (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    parent_id  uuid NOT NULL REFERENCES records.cmdb_ci ON DELETE CASCADE,
    child_id   uuid NOT NULL REFERENCES records.cmdb_ci ON DELETE CASCADE,
    rel_type   varchar(120) NOT NULL DEFAULT 'Depends on::Used by',
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    CHECK (parent_id <> child_id),
    UNIQUE (parent_id, child_id, rel_type)
);
CREATE INDEX cmdb_rel_ci_parent ON cmdb_rel_ci (parent_id);
CREATE INDEX cmdb_rel_ci_child ON cmdb_rel_ci (child_id);

-- Access rules on cmdb_ci (inherited by all CMDB subclasses):
-- signed-in users can read; agents can create/write; only admins delete.
INSERT INTO access_rules (table_id, field_id, action, role_id, condition)
SELECT ci.id, NULL, r.action, role.id, ''
FROM (VALUES
    (1, 'read',   NULL),
    (2, 'create', 'agent'),
    (3, 'write',  'agent')
) r (position, action, role)
JOIN tables ci ON ci.name = 'cmdb_ci'
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

INSERT INTO saved_lists (table_id, name, query)
SELECT id, l.name, l.query FROM tables, (VALUES
    (1, 'Operational CIs', 'operational_status=operational^ORDERBYname'),
    (2, 'Production CIs', 'environment=production^ORDERBYname')
) l (position, name, query) WHERE tables.name = 'cmdb_ci' ORDER BY l.position;

UPDATE tables_revision SET revision = revision + 1;
