-- What people asked for. A request has items, and an item has tasks that open one
-- after the other. All three are tasks, so they are in the lists of tasks too.
INSERT INTO tables (name, label, parent, prefix, storage)
SELECT n.name, n.label, t.id, n.prefix, 'records.' || n.name
FROM (VALUES (1, 'sc_request', 'Request', 'REQ'), (2, 'sc_req_item', 'Requested item', 'RITM'), (3, 'sc_task', 'Request task', 'SCTASK')) n (position, name, label, prefix)
JOIN tables t ON t.name = 'task' ORDER BY n.position;

CREATE TABLE records.sc_request (
    id            uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    requested_for uuid REFERENCES users ON DELETE SET NULL
);
CREATE TABLE records.sc_req_item (
    id       uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    request  uuid REFERENCES records.sc_request ON DELETE SET NULL,
    cat_item uuid REFERENCES records.sc_cat_item ON DELETE SET NULL
);
CREATE TABLE records.sc_task (
    id           uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    request_item uuid REFERENCES records.sc_req_item ON DELETE SET NULL,
    step         numeric(18, 0)
);
DO $$ DECLARE t integer; BEGIN
    FOR t IN SELECT id FROM tables WHERE name IN ('sc_request', 'sc_req_item', 'sc_task') LOOP
        EXECUTE format('CREATE SEQUENCE records.n%s', t);
    END LOOP;
END $$;

INSERT INTO fields (table_id, name, label, type, mandatory, decimals, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, false, f.decimals, target.id, f.preset, f.name
FROM (VALUES
    (1, 'sc_request',  'requested_for', 'Requested for',  'reference', NULL::integer, 'sys_user',    'me'),
    (2, 'sc_req_item', 'request',       'Request',        'reference', NULL,          'sc_request',  NULL),
    (3, 'sc_req_item', 'cat_item',      'Catalog item',   'reference', NULL,          'sc_cat_item', NULL),
    (4, 'sc_task',     'request_item',  'Requested item', 'reference', NULL,          'sc_req_item', NULL),
    (5, 'sc_task',     'step',          'Step',           'number',    0,             NULL,          NULL)
) f (position, table_name, name, label, type, decimals, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

-- The tasks that an item brings, in order. See the type Step in internal/catalog.
CREATE TABLE catalog_steps (
    item_id  uuid PRIMARY KEY REFERENCES records.sc_cat_item ON DELETE CASCADE,
    steps    jsonb NOT NULL,
    revision integer NOT NULL DEFAULT 1 -- counts the changes
);
-- What someone answered and which tasks the item had then. Later changes of the
-- catalog don't change it.
CREATE TABLE request_details (
    item_id uuid PRIMARY KEY REFERENCES records.sc_req_item ON DELETE CASCADE,
    answers jsonb NOT NULL,
    steps   jsonb NOT NULL
);

INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, r.action, role.id, r.condition
FROM (VALUES
    (1, 'sc_request',  'read', 'agent', ''),
    (2, 'sc_request',  'read', NULL,    'opened_by=javascript:gs.getUserID()^ORrequested_for=javascript:gs.getUserID()'),
    (3, 'sc_req_item', 'read', 'agent', ''),
    (4, 'sc_req_item', 'read', NULL,    'opened_by=javascript:gs.getUserID()^ORrequest.requested_for=javascript:gs.getUserID()'),
    (5, 'sc_task',     'read', 'agent', '')
) r (position, table_name, action, role, condition)
JOIN tables t ON t.name = r.table_name
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

UPDATE tables_revision SET revision = revision + 1;
