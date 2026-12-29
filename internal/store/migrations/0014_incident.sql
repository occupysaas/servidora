-- S1: Incident table as data on the engine, plus generic data-driven field lookups.
-- No Go code path is specific to incidents.

-- Fields that follow from others, for any table. When a field in match_values
-- changes and all of them have the values there, target_field gets target_value,
-- unless whoever saves the record chose a value for it and firm is false. The
-- first that fits decides. See internal/records/derive.go.
CREATE TABLE field_lookups (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_id     integer NOT NULL REFERENCES tables,
    match_values jsonb NOT NULL,
    target_field integer NOT NULL REFERENCES fields,
    target_value text NOT NULL,
    position     integer NOT NULL DEFAULT 0,
    firm         boolean NOT NULL DEFAULT false
);
CREATE INDEX field_lookups_table_id ON field_lookups (table_id, position, id);

-- Incident extends task with INC auto-numbering.
INSERT INTO tables (name, label, parent, prefix, storage)
SELECT 'incident', 'Incident', id, 'INC', 'records.incident'
FROM tables WHERE name = 'task';

CREATE TABLE records.incident (
    id             uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    caller_id      uuid REFERENCES users ON DELETE SET NULL,
    category       varchar(100),
    subcategory    varchar(100),
    impact         varchar(100),
    urgency        varchar(100),
    contact_type   varchar(100),
    incident_state varchar(100),
    hold_reason    varchar(100),
    close_code     varchar(100),
    close_notes    varchar(32000),
    resolved_at    timestamptz,
    resolved_by    uuid REFERENCES users ON DELETE SET NULL
);
CREATE INDEX incident_caller_id ON records.incident (caller_id);
CREATE INDEX incident_state_id ON records.incident (incident_state, id);
DO $$ BEGIN
    EXECUTE format('CREATE SEQUENCE records.n%s', (SELECT id FROM tables WHERE name = 'incident'));
END $$;

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.preset, f.name
FROM (VALUES
    ( 1, 'caller_id',      'Caller',           'reference', false, NULL,  'sys_user', 'me'),
    ( 2, 'category',       'Category',         'choice',    false, NULL,  NULL,       'inquiry'),
    ( 3, 'subcategory',    'Subcategory',      'text',      false, 100,   NULL,       NULL),
    ( 4, 'impact',         'Impact',           'choice',    false, NULL,  NULL,       '3'),
    ( 5, 'urgency',        'Urgency',          'choice',    false, NULL,  NULL,       '3'),
    ( 6, 'contact_type',   'Channel',          'choice',    false, NULL,  NULL,       'self_service'),
    ( 7, 'incident_state', 'Incident state',   'choice',    false, NULL,  NULL,       '1'),
    ( 8, 'hold_reason',    'On hold reason',   'choice',    false, NULL,  NULL,       NULL),
    ( 9, 'close_code',     'Resolution code',  'choice',    false, NULL,  NULL,       NULL),
    (10, 'close_notes',    'Resolution notes', 'text',      false, 32000, NULL,       NULL),
    (11, 'resolved_at',    'Resolved',         'date_time', false, NULL,  NULL,       NULL),
    (12, 'resolved_by',    'Resolved by',      'reference', false, NULL,  'sys_user', NULL)
) f (position, name, label, type, mandatory, length, target, preset)
JOIN tables t ON t.name = 'incident'
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES
    ('impact',         '1',                  'High',                 1),
    ('impact',         '2',                  'Medium',               2),
    ('impact',         '3',                  'Low',                  3),
    ('urgency',        '1',                  'High',                 1),
    ('urgency',        '2',                  'Medium',               2),
    ('urgency',        '3',                  'Low',                  3),
    ('incident_state', '1',                  'New',                  1),
    ('incident_state', '2',                  'In progress',          2),
    ('incident_state', '3',                  'On hold',              3),
    ('incident_state', '6',                  'Resolved',             4),
    ('incident_state', '7',                  'Closed',               5),
    ('incident_state', '8',                  'Cancelled',            6),
    ('category',       'inquiry',            'Inquiry / Help',       1),
    ('category',       'software',           'Software',             2),
    ('category',       'hardware',           'Hardware',             3),
    ('category',       'network',            'Network',              4),
    ('category',       'database',           'Database',             5),
    ('contact_type',   'self_service',       'Self-service',         1),
    ('contact_type',   'email',              'Email',                2),
    ('contact_type',   'phone',              'Phone',                3),
    ('contact_type',   'chat',               'Chat',                 4),
    ('hold_reason',    'awaiting_caller',    'Awaiting caller',      1),
    ('hold_reason',    'awaiting_change',    'Awaiting change',      2),
    ('hold_reason',    'awaiting_problem',   'Awaiting problem',     3),
    ('hold_reason',    'awaiting_vendor',    'Awaiting vendor',      4),
    ('close_code',     'solved_permanently', 'Solved (permanently)', 1),
    ('close_code',     'solved_workaround',  'Solved (workaround)',  2),
    ('close_code',     'not_reproducible',   'Not reproducible',     3),
    ('close_code',     'duplicate',          'Duplicate',            4),
    ('close_code',     'canceled_by_caller', 'Cancelled by caller',   5)
) c (field, value, label, position)
JOIN fields f ON f.name = c.field
JOIN tables t ON t.id = f.table_id AND t.name = 'incident';

-- An incident has more states than a task, in the same field. Programs also know
-- them as incident_state, so the two fields follow each other. That one is
-- hidden, because people need only one.
INSERT INTO own_choices (table_id, field_id, preset, choices)
SELECT t.id, f.id, '1', '[{"value": "1", "label": "New"}, {"value": "2", "label": "In progress"}, {"value": "3", "label": "On hold"},
    {"value": "6", "label": "Resolved"}, {"value": "7", "label": "Closed"}, {"value": "8", "label": "Cancelled"}]'
FROM tables t JOIN tables task ON task.name = 'task' JOIN fields f ON f.table_id = task.id AND f.name = 'state' WHERE t.name = 'incident';
UPDATE fields SET hidden = true WHERE name = 'incident_state' AND table_id = (SELECT id FROM tables WHERE name = 'incident');

-- state counts most, then incident_state, then active. This order makes that so.
INSERT INTO field_lookups (table_id, match_values, target_field, target_value, position, firm)
SELECT inc.id, l.match::jsonb, f.id, l.value, l.position, l.firm
FROM (
    SELECT 100 + n AS position, jsonb_build_object('incident_state', n::text) AS match, 'state' AS target, n::text AS value, false AS firm FROM unnest(ARRAY[1, 2, 3, 6, 7, 8]) n
    UNION ALL SELECT 110 + n, jsonb_build_object('state', n::text), 'active', (n < 7)::text, true FROM unnest(ARRAY[1, 2, 3, 6, 7, 8]) n
    UNION ALL SELECT 120 + n, jsonb_build_object('active', 'false', 'state', n::text), 'state', '7', false FROM unnest(ARRAY[1, 2, 3, 6]) n
    UNION ALL SELECT 130 + n, jsonb_build_object('active', 'true', 'state', n::text), 'state', '2', false FROM unnest(ARRAY[7, 8]) n
    UNION ALL SELECT 140 + n, jsonb_build_object('state', n::text), 'incident_state', n::text, true FROM unnest(ARRAY[1, 2, 3, 6, 7, 8]) n
) l
JOIN tables inc ON inc.name = 'incident'
JOIN tables task ON task.name = 'task'
JOIN fields f ON f.name = l.target AND f.table_id IN (inc.id, task.id);

-- When it was resolved and closed, and by whom. Administrators can change these rules.
INSERT INTO save_rules (table_id, name, when_event, condition, action, field_id, value, position)
SELECT inc.id, r.name, 'both', r.condition, r.action, f.id, r.value, r.position
FROM (VALUES
    (0, 'Resolved: when',           'stateIN6,7',   'default', 'resolved_at', 'now'),
    (1, 'Resolved: by whom',        'stateIN6,7',   'default', 'resolved_by', 'me'),
    (2, 'Closed: when',             'stateIN7,8',   'default', 'closed_at',   'now'),
    (3, 'Closed: by whom',          'stateIN7,8',   'default', 'closed_by',   'me'),
    (4, 'Not resolved: no time',    'stateIN1,2,3', 'set',     'resolved_at', ''),
    (5, 'Not resolved: no person',  'stateIN1,2,3', 'set',     'resolved_by', ''),
    (6, 'Not closed: no time',      'stateIN1,2,3,6', 'set',   'closed_at',   ''),
    (7, 'Not closed: no person',    'stateIN1,2,3,6', 'set',   'closed_by',   '')
) r (position, name, condition, action, field, value)
JOIN tables inc ON inc.name = 'incident'
JOIN tables task ON task.name = 'task'
JOIN fields f ON f.name = r.field AND f.table_id IN (inc.id, task.id);

-- Standard 3x3 Impact x Urgency -> Priority lookup rows (purely data-driven).
INSERT INTO field_lookups (table_id, match_values, target_field, target_value, position)
SELECT inc.id, m.match_json::jsonb, pri.id, m.priority, m.pos
FROM tables inc
JOIN tables tsk ON tsk.name = 'task'
JOIN fields pri ON pri.table_id = tsk.id AND pri.name = 'priority'
CROSS JOIN (VALUES
    (1, '{"impact":"1","urgency":"1"}', '1'),
    (2, '{"impact":"1","urgency":"2"}', '2'),
    (3, '{"impact":"1","urgency":"3"}', '3'),
    (4, '{"impact":"2","urgency":"1"}', '2'),
    (5, '{"impact":"2","urgency":"2"}', '3'),
    (6, '{"impact":"2","urgency":"3"}', '4'),
    (7, '{"impact":"3","urgency":"1"}', '3'),
    (8, '{"impact":"3","urgency":"2"}', '4'),
    (9, '{"impact":"3","urgency":"3"}', '4')
) m (pos, match_json, priority)
WHERE inc.name = 'incident'
ORDER BY m.pos;

-- Access rules on incident: callers can open incidents and read their own;
-- agents can read, create, and write all incidents.
INSERT INTO access_rules (table_id, field_id, action, role_id, condition)
SELECT inc.id, NULL, r.action, role.id, r.condition
FROM (VALUES
    (1, 'read',   'agent', ''),
    (2, 'read',   NULL,    'caller_id=javascript:gs.getUserID()^ORopened_by=javascript:gs.getUserID()'),
    (3, 'create', NULL,    ''),
    (4, 'write',  'agent', '')
) r (position, action, role, condition)
JOIN tables inc ON inc.name = 'incident'
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

-- Default saved lists for the incident service desk.
INSERT INTO saved_lists (table_id, name, query)
SELECT id, l.name, l.query FROM tables, (VALUES
    (1, 'Open incidents', 'active=true^ORDERBYpriority^ORDERBYDESCopened_at'),
    (2, 'Critical and high incidents', 'active=true^priorityIN1,2^ORDERBYpriority^ORDERBYDESCopened_at'),
    (3, 'Unassigned incidents', 'active=true^assigned_toISEMPTY^ORDERBYpriority^ORDERBYDESCopened_at'),
    (4, 'My open incidents', 'active=true^assigned_to=javascript:gs.getUserID()^ORDERBYpriority'),
    (5, 'Incidents opened by me', 'caller_id=javascript:gs.getUserID()^ORopened_by=javascript:gs.getUserID()^ORDERBYDESCopened_at')
) l (position, name, query) WHERE tables.name = 'incident' ORDER BY l.position;

UPDATE tables_revision SET revision = revision + 1;
