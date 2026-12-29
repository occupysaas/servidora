-- A table can have its own choices for a field of a table that it extends, for
-- example other states. choices are as in Option in internal/tables.
CREATE TABLE own_choices (
    table_id integer NOT NULL REFERENCES tables,
    field_id integer NOT NULL REFERENCES fields,
    preset   text NOT NULL, -- the value of new records
    choices  jsonb NOT NULL,
    PRIMARY KEY (table_id, field_id)
);
CREATE INDEX own_choices_field ON own_choices (field_id);

INSERT INTO tables (name, label, storage) VALUES ('standard_change_template', 'Standard change template', 'records.standard_change_template');
INSERT INTO tables (name, label, parent, prefix, storage)
SELECT n.name, n.label, t.id, n.prefix, 'records.' || n.name
FROM (VALUES (1, 'change_request', 'Change', 'CHG'), (2, 'change_task', 'Change task', 'CTASK')) n (position, name, label, prefix)
JOIN tables t ON t.name = 'task' ORDER BY n.position;

CREATE TABLE records.standard_change_template (
    id                   uuid PRIMARY KEY DEFAULT uuidv7(),
    class                integer NOT NULL REFERENCES tables,
    version              integer NOT NULL DEFAULT 0,
    created_at           timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by           text NOT NULL,
    updated_at           timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by           text NOT NULL,
    name                 varchar(100),
    active               boolean NOT NULL DEFAULT false,
    risk                 varchar(100),
    justification        varchar(32000),
    implementation_plan  varchar(32000),
    risk_impact_analysis varchar(32000),
    backout_plan         varchar(32000),
    test_plan            varchar(32000)
);
CREATE TABLE records.change_request (
    id                       uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    type                     varchar(100),
    standard_change_template uuid REFERENCES records.standard_change_template ON DELETE SET NULL,
    requested_by             uuid REFERENCES users ON DELETE SET NULL,
    risk                     varchar(100),
    start_date               timestamptz,
    end_date                 timestamptz,
    work_start               timestamptz,
    work_end                 timestamptz,
    justification            varchar(32000),
    implementation_plan      varchar(32000),
    risk_impact_analysis     varchar(32000),
    backout_plan             varchar(32000),
    test_plan                varchar(32000),
    close_code               varchar(100),
    close_notes              varchar(32000),
    stage                    varchar(100) NOT NULL DEFAULT '-5' -- not a field: the state that was last checked
);
-- For the calendar and for changes at the same time.
CREATE INDEX change_request_end ON records.change_request (end_date, start_date);
CREATE TABLE records.change_task (
    id                 uuid PRIMARY KEY REFERENCES records.task ON DELETE CASCADE,
    change_request     uuid REFERENCES records.change_request ON DELETE SET NULL,
    planned_start_date timestamptz,
    planned_end_date   timestamptz
);
CREATE INDEX change_task_change ON records.change_task (change_request);
DO $$ DECLARE t integer; BEGIN
    FOR t IN SELECT id FROM tables WHERE name IN ('change_request', 'change_task') LOOP
        EXECUTE format('CREATE SEQUENCE records.n%s', t);
    END LOOP;
END $$;

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, target.id, f.preset, f.name
FROM (VALUES
    ( 1, 'standard_change_template', 'name',                     'Name',                 'text',      true,  100,   NULL,                       NULL),
    ( 2, 'standard_change_template', 'active',                   'Active',               'yes_no',    false, NULL,  NULL,                       'true'),
    ( 3, 'standard_change_template', 'risk',                     'Risk',                 'choice',    false, NULL,  NULL,                       'low'),
    ( 4, 'standard_change_template', 'justification',            'Reason',               'text',      false, 32000, NULL,                       NULL),
    ( 5, 'standard_change_template', 'implementation_plan',      'What is done',         'text',      true,  32000, NULL,                       NULL),
    ( 6, 'standard_change_template', 'risk_impact_analysis',     'What can go wrong',    'text',      false, 32000, NULL,                       NULL),
    ( 7, 'standard_change_template', 'backout_plan',             'How to undo it',       'text',      true,  32000, NULL,                       NULL),
    ( 8, 'standard_change_template', 'test_plan',                'How it is checked',    'text',      false, 32000, NULL,                       NULL),
    ( 9, 'change_request',           'type',                     'Type',                 'choice',    true,  NULL,  NULL,                       'normal'),
    (10, 'change_request',           'standard_change_template', 'Template',             'reference', false, NULL,  'standard_change_template', NULL),
    (11, 'change_request',           'requested_by',             'Requested by',         'reference', false, NULL,  'sys_user',                 'me'),
    (12, 'change_request',           'risk',                     'Risk',                 'choice',    false, NULL,  NULL,                       NULL),
    (13, 'change_request',           'start_date',               'Planned start',        'date_time', false, NULL,  NULL,                       NULL),
    (14, 'change_request',           'end_date',                 'Planned end',          'date_time', false, NULL,  NULL,                       NULL),
    (15, 'change_request',           'work_start',               'Actual start',         'date_time', false, NULL,  NULL,                       NULL),
    (16, 'change_request',           'work_end',                 'Actual end',           'date_time', false, NULL,  NULL,                       NULL),
    (17, 'change_request',           'justification',            'Reason',               'text',      false, 32000, NULL,                       NULL),
    (18, 'change_request',           'implementation_plan',      'What is done',         'text',      false, 32000, NULL,                       NULL),
    (19, 'change_request',           'risk_impact_analysis',     'What can go wrong',    'text',      false, 32000, NULL,                       NULL),
    (20, 'change_request',           'backout_plan',             'How to undo it',       'text',      false, 32000, NULL,                       NULL),
    (21, 'change_request',           'test_plan',                'How it is checked',    'text',      false, 32000, NULL,                       NULL),
    (22, 'change_request',           'close_code',               'Result',               'choice',    false, NULL,  NULL,                       NULL),
    (23, 'change_request',           'close_notes',              'Notes on the result',  'text',      false, 32000, NULL,                       NULL),
    (24, 'change_task',              'change_request',           'Change',               'reference', false, NULL,  'change_request',           NULL),
    (25, 'change_task',              'planned_start_date',       'Planned start',        'date_time', false, NULL,  NULL,                       NULL),
    (26, 'change_task',              'planned_end_date',         'Planned end',          'date_time', false, NULL,  NULL,                       NULL)
) f (position, table_name, name, label, type, mandatory, length, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES
    ('risk',       'low',                    'Low',                    1),
    ('risk',       'moderate',               'Moderate',               2),
    ('risk',       'high',                   'High',                   3),
    ('type',       'normal',                 'Normal',                 1),
    ('type',       'standard',               'Standard',               2),
    ('type',       'emergency',              'Emergency',              3),
    ('close_code', 'successful',             'Successful',             1),
    ('close_code', 'successful_with_issues', 'Successful with issues', 2),
    ('close_code', 'unsuccessful',           'Unsuccessful',           3)
) c (field, value, label, position)
JOIN fields f ON f.name = c.field
JOIN tables t ON t.id = f.table_id AND t.name IN ('change_request', 'standard_change_template');

INSERT INTO own_choices (table_id, field_id, preset, choices)
SELECT t.id, f.id, '-5', '[{"value": "-5", "label": "New"}, {"value": "-4", "label": "Assess"}, {"value": "-3", "label": "Authorize"}, {"value": "-2", "label": "Scheduled"},
    {"value": "-1", "label": "Implement"}, {"value": "0", "label": "Review"}, {"value": "3", "label": "Closed"}, {"value": "4", "label": "Cancelled"}]'
FROM tables t JOIN tables task ON task.name = 'task' JOIN fields f ON f.table_id = task.id AND f.name = 'state' WHERE t.name = 'change_request';

INSERT INTO records.sys_user_role (class, created_by, updated_by, name, description)
SELECT id, 'servidora', 'servidora', 'change_manager', 'Keeps the templates of standard changes' FROM tables WHERE name = 'sys_user_role'
ON CONFLICT (name) DO NOTHING;

INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, r.action, role.id, ''
FROM (VALUES
    (1, 'read', 'agent'), (2, 'read', 'change_manager'), (3, 'create', 'change_manager'), (4, 'write', 'change_manager'), (5, 'delete', 'change_manager')
) r (position, action, role)
JOIN tables t ON t.name = 'standard_change_template'
JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

-- Who authorizes changes. See the type Rule in internal/approvals.
CREATE TABLE change_settings (
    single boolean PRIMARY KEY DEFAULT true CHECK (single),
    rule   jsonb NOT NULL
);

UPDATE tables_revision SET revision = revision + 1;
