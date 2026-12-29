-- What people can ask for. Categories and items are records like any other, so
-- they have forms, lists, access rules and a history.
INSERT INTO tables (name, label, storage) VALUES
    ('sc_category', 'Catalog category', 'records.sc_category'),
    ('sc_cat_item', 'Catalog item',     'records.sc_cat_item');

CREATE TABLE records.sc_category (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    class       integer NOT NULL REFERENCES tables,
    version     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by  text NOT NULL,
    name        varchar(100),
    description varchar(1000),
    active      boolean NOT NULL DEFAULT false
);
CREATE TABLE records.sc_cat_item (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    class             integer NOT NULL REFERENCES tables,
    version           integer NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by        text NOT NULL,
    name              varchar(100),
    short_description varchar(255),
    description       varchar(32000),
    category          uuid REFERENCES records.sc_category ON DELETE SET NULL,
    role              uuid REFERENCES records.sys_user_role ON DELETE SET NULL,
    active            boolean NOT NULL DEFAULT false
);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.preset, f.name
FROM (VALUES
    (1, 'sc_category', 'name',              'Name',              'text',      true,  100,   NULL,            NULL),
    (2, 'sc_category', 'description',       'Description',       'text',      false, 1000,  NULL,            NULL),
    (3, 'sc_category', 'active',            'Active',            'yes_no',    false, NULL,  NULL,            'true'),
    (4, 'sc_cat_item', 'name',              'Name',              'text',      true,  100,   NULL,            NULL),
    (5, 'sc_cat_item', 'short_description', 'Short description', 'text',      false, 255,   NULL,            NULL),
    (6, 'sc_cat_item', 'description',       'Description',       'text',      false, 32000, NULL,            NULL),
    (7, 'sc_cat_item', 'category',          'Category',          'reference', false, NULL,  'sc_category',   NULL),
    (8, 'sc_cat_item', 'role',              'Only for the role', 'reference', false, NULL,  'sys_user_role', NULL),
    (9, 'sc_cat_item', 'active',            'Active',            'yes_no',    false, NULL,  NULL,            'true')
) f (position, table_name, name, label, type, mandatory, length, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

-- What an item asks, in order. See the type Question in internal/catalog.
CREATE TABLE catalog_questions (
    item_id   uuid PRIMARY KEY REFERENCES records.sc_cat_item ON DELETE CASCADE,
    questions jsonb NOT NULL,
    revision  integer NOT NULL DEFAULT 1 -- counts the changes
);

INSERT INTO records.sys_user_role (class, created_by, updated_by, name, description)
SELECT id, 'servidora', 'servidora', 'catalog_admin', 'Manages what people can request' FROM tables WHERE name = 'sys_user_role'
ON CONFLICT (name) DO NOTHING;

-- Items for a role are only in the catalog itself, which knows who has it.
INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, r.action, role.id, r.condition
FROM (VALUES
    (1, 'sc_category', 'read',   NULL,            'active=true'),
    (2, 'sc_category', 'read',   'catalog_admin', ''),
    (3, 'sc_category', 'create', 'catalog_admin', ''),
    (4, 'sc_category', 'write',  'catalog_admin', ''),
    (5, 'sc_category', 'delete', 'catalog_admin', ''),
    (6, 'sc_cat_item', 'read',   NULL,            'active=true^roleISEMPTY'),
    (7, 'sc_cat_item', 'read',   'catalog_admin', ''),
    (8, 'sc_cat_item', 'create', 'catalog_admin', ''),
    (9, 'sc_cat_item', 'write',  'catalog_admin', ''),
    (10, 'sc_cat_item', 'delete', 'catalog_admin', ''),
    -- To choose the role that an item is for.
    (11, 'sys_user_role', 'read', 'catalog_admin', '')
) r (position, table_name, action, role, condition)
JOIN tables t ON t.name = r.table_name
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

UPDATE tables_revision SET revision = revision + 1;
