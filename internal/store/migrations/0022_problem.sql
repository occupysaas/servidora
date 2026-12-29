-- H2: Problem table on the engine, linked incidents and changes, known-error
-- lists, states, priority matrix, and access rules.

INSERT INTO tables (name, label, parent, prefix, storage)
SELECT 'problem', 'Problem', id, 'PRB', 'records.problem'
FROM tables WHERE name = 'task';

CREATE TABLE records.problem (
    id              uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    problem_state   varchar(100),
    category        varchar(100),
    impact          varchar(100),
    urgency         varchar(100),
    known_error     boolean NOT NULL DEFAULT false,
    cause_notes     varchar(32000),
    workaround      varchar(32000),
    fix_notes       varchar(32000),
    resolution_code varchar(100),
    rfc             uuid REFERENCES records.change_request ON DELETE SET NULL,
    resolved_at     timestamptz,
    resolved_by     uuid REFERENCES users ON DELETE SET NULL,
    stage           varchar(100) NOT NULL DEFAULT '101' -- not a field: the state that was last handled
);
CREATE INDEX problem_state_id ON records.problem (problem_state, id);
CREATE INDEX problem_known_error ON records.problem (id) WHERE known_error;
CREATE INDEX problem_rfc ON records.problem (rfc) WHERE rfc IS NOT NULL;
DO $$ BEGIN
    EXECUTE format('CREATE SEQUENCE records.n%s', (SELECT id FROM tables WHERE name = 'problem'));
END $$;

-- Multiple incidents and changes can link to a problem.
ALTER TABLE records.incident ADD problem_id uuid REFERENCES records.problem ON DELETE SET NULL;
CREATE INDEX incident_problem_id ON records.incident (problem_id) WHERE problem_id IS NOT NULL;

ALTER TABLE records.change_request ADD problem_id uuid REFERENCES records.problem ON DELETE SET NULL;
CREATE INDEX change_request_problem_id ON records.change_request (problem_id) WHERE problem_id IS NOT NULL;

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.preset, f.name
FROM (VALUES
    ( 1, 'problem',        'problem_state',   'Problem state',   'choice',    false, NULL,  NULL,             '101'),
    ( 2, 'problem',        'category',        'Category',        'choice',    false, NULL,  NULL,             'inquiry'),
    ( 3, 'problem',        'impact',          'Impact',          'choice',    false, NULL,  NULL,             '3'),
    ( 4, 'problem',        'urgency',         'Urgency',         'choice',    false, NULL,  NULL,             '3'),
    ( 5, 'problem',        'known_error',     'Known error',     'yes_no',    false, NULL,  NULL,             'false'),
    ( 6, 'problem',        'cause_notes',     'Root cause',      'text',      false, 32000, NULL,             NULL),
    ( 7, 'problem',        'workaround',      'Workaround',      'text',      false, 32000, NULL,             NULL),
    ( 8, 'problem',        'fix_notes',       'Fix notes',       'text',      false, 32000, NULL,             NULL),
    ( 9, 'problem',        'resolution_code', 'Resolution code', 'choice',    false, NULL,  NULL,             NULL),
    (10, 'problem',        'rfc',             'Change request',  'reference', false, NULL,  'change_request', NULL),
    (11, 'problem',        'resolved_at',     'Resolved',        'date_time', false, NULL,  NULL,             NULL),
    (12, 'problem',        'resolved_by',     'Resolved by',     'reference', false, NULL,  'sys_user',       NULL),
    (13, 'incident',       'problem_id',      'Problem',         'reference', false, NULL,  'problem',        NULL),
    (14, 'change_request', 'problem_id',      'Problem',         'reference', false, NULL,  'problem',        NULL)
) f (position, table_name, name, label, type, mandatory, length, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES
    ('impact',          '1',             'High',                1),
    ('impact',          '2',             'Medium',              2),
    ('impact',          '3',             'Low',                 3),
    ('urgency',         '1',             'High',                1),
    ('urgency',         '2',             'Medium',              2),
    ('urgency',         '3',             'Low',                 3),
    ('problem_state',   '101',           'New',                 1),
    ('problem_state',   '102',           'Assess',              2),
    ('problem_state',   '103',           'Root cause analysis', 3),
    ('problem_state',   '104',           'Fix in progress',     4),
    ('problem_state',   '106',           'Resolved',            5),
    ('problem_state',   '107',           'Closed',              6),
    ('category',        'inquiry',       'Inquiry / Help',      1),
    ('category',        'software',      'Software',            2),
    ('category',        'hardware',      'Hardware',            3),
    ('category',        'network',       'Network',             4),
    ('category',        'database',      'Database',            5),
    ('resolution_code', 'fix_applied',   'Fix applied',         1),
    ('resolution_code', 'risk_accepted', 'Risk accepted',       2),
    ('resolution_code', 'duplicate',     'Duplicate',           3),
    ('resolution_code', 'canceled',      'Cancelled',           4)
) c (field, value, label, position)
JOIN fields f ON f.name = c.field
JOIN tables t ON t.id = f.table_id AND t.name = 'problem';

-- Problem states live in inherited task.state; problem_state mirrors it for programs.
INSERT INTO own_choices (table_id, field_id, preset, choices)
SELECT t.id, f.id, '101', '[{"value": "101", "label": "New"}, {"value": "102", "label": "Assess"}, {"value": "103", "label": "Root cause analysis"},
    {"value": "104", "label": "Fix in progress"}, {"value": "106", "label": "Resolved"}, {"value": "107", "label": "Closed"}]'
FROM tables t JOIN tables task ON task.name = 'task' JOIN fields f ON f.table_id = task.id AND f.name = 'state' WHERE t.name = 'problem';
UPDATE fields SET hidden = true WHERE name = 'problem_state' AND table_id = (SELECT id FROM tables WHERE name = 'problem');

-- Standard 3x3 Impact x Urgency -> Priority lookup rows.
INSERT INTO field_lookups (table_id, match_values, target_field, target_value, position)
SELECT prb.id, m.match_json::jsonb, pri.id, m.priority, m.pos
FROM tables prb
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
WHERE prb.name = 'problem'
ORDER BY m.pos;

-- state counts most, then problem_state, then active.
INSERT INTO field_lookups (table_id, match_values, target_field, target_value, position, firm)
SELECT prb.id, l.match::jsonb, f.id, l.value, l.position, l.firm
FROM (
    SELECT 100 + (n - 100) AS position, jsonb_build_object('problem_state', n::text) AS match, 'state' AS target, n::text AS value, false AS firm FROM unnest(ARRAY[101, 102, 103, 104, 106, 107]) n
    UNION ALL SELECT 110 + (n - 100), jsonb_build_object('state', n::text), 'active', (n < 107)::text, true FROM unnest(ARRAY[101, 102, 103, 104, 106, 107]) n
    UNION ALL SELECT 120 + (n - 100), jsonb_build_object('active', 'false', 'state', n::text), 'state', '107', false FROM unnest(ARRAY[101, 102, 103, 104, 106]) n
    UNION ALL SELECT 130 + (n - 100), jsonb_build_object('active', 'true', 'state', n::text), 'state', '102', false FROM unnest(ARRAY[107]) n
    UNION ALL SELECT 140 + (n - 100), jsonb_build_object('state', n::text), 'problem_state', n::text, true FROM unnest(ARRAY[101, 102, 103, 104, 106, 107]) n
) l
JOIN tables prb ON prb.name = 'problem'
JOIN tables task ON task.name = 'task'
JOIN fields f ON f.name = l.target AND f.table_id IN (prb.id, task.id);

-- Automatic timestamps and actors when resolving, closing, or reopening a problem.
INSERT INTO save_rules (table_id, name, when_event, condition, action, field_id, value, position)
SELECT prb.id, r.name, 'both', r.condition, r.action, f.id, r.value, r.position
FROM (VALUES
    (0, 'Resolved: when',          'stateIN106,107',         'default', 'resolved_at', 'now'),
    (1, 'Resolved: by whom',       'stateIN106,107',         'default', 'resolved_by', 'me'),
    (2, 'Closed: when',            'state=107',              'default', 'closed_at',   'now'),
    (3, 'Closed: by whom',         'state=107',              'default', 'closed_by',   'me'),
    (4, 'Not resolved: no time',   'stateIN101,102,103,104', 'set',     'resolved_at', ''),
    (5, 'Not resolved: no person', 'stateIN101,102,103,104', 'set',     'resolved_by', ''),
    (6, 'Not closed: no time',     'stateIN101,102,103,104,106', 'set', 'closed_at',   ''),
    (7, 'Not closed: no person',   'stateIN101,102,103,104,106', 'set', 'closed_by',   '')
) r (position, name, condition, action, field, value)
JOIN tables prb ON prb.name = 'problem'
JOIN tables task ON task.name = 'task'
JOIN fields f ON f.name = r.field AND f.table_id IN (prb.id, task.id);

-- Agents work problems. Only administrators delete them. Non-agents see nothing
-- by default because root causes can describe internal systems.
INSERT INTO access_rules (table_id, field_id, action, role_id, condition)
SELECT prb.id, NULL, r.action, role.id, ''
FROM (VALUES
    (1, 'read',   'agent'),
    (2, 'create', 'agent'),
    (3, 'write',  'agent')
) r (position, action, role)
JOIN tables prb ON prb.name = 'problem'
JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

-- Default saved lists, including the known-error list.
INSERT INTO saved_lists (table_id, name, query, columns)
SELECT id, l.name, l.query, l.columns FROM tables, (VALUES
    (1, 'Open problems',                 'active=true^ORDERBYpriority^ORDERBYDESCopened_at', '{}'::text[]),
    (2, 'Known errors',                  'known_error=true^active=true^ORDERBYpriority^ORDERBYDESCopened_at', ARRAY['number','short_description','priority','state','workaround','assigned_to']),
    (3, 'All known errors',              'known_error=true^ORDERBYDESCopened_at', ARRAY['number','short_description','priority','state','workaround','resolution_code']),
    (4, 'Problems without a workaround', 'active=true^workaroundISEMPTY^ORDERBYpriority^ORDERBYDESCopened_at', '{}'::text[]),
    (5, 'My open problems',              'active=true^assigned_to=javascript:gs.getUserID()^ORDERBYpriority', '{}'::text[])
) l (position, name, query, columns) WHERE tables.name = 'problem' ORDER BY l.position;

UPDATE tables_revision SET revision = revision + 1;
