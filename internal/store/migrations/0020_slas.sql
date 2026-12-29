-- S3: Service level targets — schedules, business hours, holidays, definitions,
-- and task_sla records on the table engine.

CREATE TABLE sla_schedules (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    name       varchar(100) NOT NULL UNIQUE,
    timezone   varchar(100) NOT NULL DEFAULT 'UTC',
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_at timestamptz NOT NULL DEFAULT date_trunc('second', now())
);

CREATE TABLE sla_schedule_windows (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    schedule_id  uuid NOT NULL REFERENCES sla_schedules ON DELETE CASCADE,
    day_of_week  smallint NOT NULL CHECK (day_of_week BETWEEN 0 AND 6),
    start_minute smallint NOT NULL CHECK (start_minute BETWEEN 0 AND 1439),
    end_minute   smallint NOT NULL CHECK (end_minute BETWEEN 1 AND 1440 AND end_minute > start_minute)
);
CREATE INDEX sla_schedule_windows_schedule ON sla_schedule_windows (schedule_id, day_of_week, start_minute);

CREATE TABLE sla_schedule_holidays (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    schedule_id uuid NOT NULL REFERENCES sla_schedules ON DELETE CASCADE,
    day         date NOT NULL,
    name        varchar(100) NOT NULL DEFAULT '',
    annual      boolean NOT NULL DEFAULT false,
    UNIQUE (schedule_id, day, annual)
);
CREATE INDEX sla_schedule_holidays_schedule ON sla_schedule_holidays (schedule_id, day);

CREATE TABLE sla_definitions (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    name             varchar(100) NOT NULL UNIQUE,
    table_id         integer NOT NULL REFERENCES tables,
    target_type      varchar(20) NOT NULL CHECK (target_type IN ('response', 'resolution')),
    duration_seconds integer NOT NULL CHECK (duration_seconds > 0 AND duration_seconds <= 31536000),
    warning_percent  smallint NOT NULL DEFAULT 75 CHECK (warning_percent BETWEEN 0 AND 99),
    schedule_id      uuid REFERENCES sla_schedules ON DELETE RESTRICT,
    start_condition  text NOT NULL DEFAULT '',
    pause_condition  text NOT NULL DEFAULT '',
    stop_condition   text NOT NULL DEFAULT '',
    cancel_condition text NOT NULL DEFAULT '',
    active           boolean NOT NULL DEFAULT true,
    position         integer NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_at       timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE INDEX sla_definitions_table ON sla_definitions (table_id, position, id);

-- Attached targets are ordinary records so programs, lists and reports (P1) can
-- read them. link = true deletes a task's targets when the task is deleted.
INSERT INTO tables (name, label, storage, link)
VALUES ('task_sla', 'Service level target', 'records.task_sla', true);

CREATE TABLE records.task_sla (
    id                               uuid PRIMARY KEY DEFAULT uuidv7(),
    class                            integer NOT NULL REFERENCES tables,
    version                          integer NOT NULL DEFAULT 0,
    created_at                       timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by                       text NOT NULL,
    updated_at                       timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by                       text NOT NULL,
    task                             uuid NOT NULL REFERENCES records.task ON DELETE CASCADE,
    target_name                      varchar(100),
    target_type                      varchar(40),
    stage                            varchar(40),
    active                           boolean NOT NULL DEFAULT true,
    has_breached                     boolean NOT NULL DEFAULT false,
    warning_reached                  boolean NOT NULL DEFAULT false,
    start_time                       timestamptz,
    planned_end_time                 timestamptz,
    warning_time                     timestamptz,
    pause_time                       timestamptz,
    end_time                         timestamptz,
    breached_at                      timestamptz,
    business_percentage              numeric(18, 2),
    business_duration                numeric(18, 0),
    business_pause_duration          numeric(18, 0),
    duration                         numeric(18, 0),
    pause_duration                   numeric(18, 0),
    timezone                         varchar(100),
    -- Internal state columns (not exposed as user fields).
    definition_id                    uuid REFERENCES sla_definitions ON DELETE SET NULL,
    snapshot                         jsonb NOT NULL DEFAULT '{}'::jsonb,
    segment_start                    timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    accumulated_business_seconds     bigint NOT NULL DEFAULT 0,
    accumulated_pause_seconds        bigint NOT NULL DEFAULT 0,
    accumulated_business_pause_seconds bigint NOT NULL DEFAULT 0,
    table_name                       text NOT NULL DEFAULT 'task'
);
CREATE INDEX task_sla_task ON records.task_sla (task, id);
CREATE INDEX task_sla_active ON records.task_sla (planned_end_time, id) WHERE active;
CREATE INDEX task_sla_active_def ON records.task_sla (task, definition_id) WHERE active;

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, decimals, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, f.mandatory, f.length, f.decimals, target.id, f.preset, f.name
FROM (VALUES
    ( 1, 'task',                    'Task',                     'reference', true,  NULL::integer, NULL::integer, 'task', NULL),
    ( 2, 'target_name',             'Target',                   'text',      false, 100,           NULL,          NULL,   NULL),
    ( 3, 'target_type',             'Type',                     'choice',    false, NULL,          NULL,          NULL,   'resolution'),
    ( 4, 'stage',                   'Stage',                    'choice',    false, NULL,          NULL,          NULL,   'in_progress'),
    ( 5, 'active',                  'Active',                   'yes_no',    false, NULL,          NULL,          NULL,   'true'),
    ( 6, 'has_breached',            'Breached',                 'yes_no',    false, NULL,          NULL,          NULL,   'false'),
    ( 7, 'warning_reached',         'Warning reached',          'yes_no',    false, NULL,          NULL,          NULL,   'false'),
    ( 8, 'start_time',              'Started',                  'date_time', false, NULL,          NULL,          NULL,   NULL),
    ( 9, 'planned_end_time',        'Planned end',              'date_time', false, NULL,          NULL,          NULL,   NULL),
    (10, 'warning_time',            'Warning at',               'date_time', false, NULL,          NULL,          NULL,   NULL),
    (11, 'pause_time',              'Paused since',             'date_time', false, NULL,          NULL,          NULL,   NULL),
    (12, 'end_time',                'Ended',                    'date_time', false, NULL,          NULL,          NULL,   NULL),
    (13, 'breached_at',             'Breached at',              'date_time', false, NULL,          NULL,          NULL,   NULL),
    (14, 'business_percentage',     'Business elapsed (%)',     'number',    false, NULL,          2,             NULL,   NULL),
    (15, 'business_duration',       'Business elapsed (s)',     'number',    false, NULL,          0,             NULL,   NULL),
    (16, 'business_pause_duration', 'Business paused (s)',      'number',    false, NULL,          0,             NULL,   NULL),
    (17, 'duration',                'Elapsed (s)',              'number',    false, NULL,          0,             NULL,   NULL),
    (18, 'pause_duration',          'Paused (s)',               'number',    false, NULL,          0,             NULL,   NULL),
    (19, 'timezone',                'Time zone',                'text',      false, 100,           NULL,          NULL,   NULL)
) f (position, name, label, type, mandatory, length, decimals, target, preset)
JOIN tables t ON t.name = 'task_sla'
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES
    ('target_type', 'response',    'Response',    1),
    ('target_type', 'resolution',  'Resolution',  2),
    ('stage',       'in_progress', 'In progress', 1),
    ('stage',       'paused',      'Paused',      2),
    ('stage',       'achieved',    'Achieved',    3),
    ('stage',       'breached',    'Breached',    4),
    ('stage',       'cancelled',   'Cancelled',   5)
) c (field, value, label, position)
JOIN fields f ON f.name = c.field
JOIN tables t ON t.id = f.table_id AND t.name = 'task_sla';

-- Agents read all targets; signed-in people read targets on tasks they opened.
-- Only Servidora creates or updates targets.
INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, 'read', role.id, r.condition
FROM (VALUES
    (1, 'agent', ''),
    (2, NULL,    'task.opened_by=javascript:gs.getUserID()')
) r (position, role, condition)
JOIN tables t ON t.name = 'task_sla'
LEFT JOIN records.sys_user_role role ON role.name = r.role
-- Without the role, its rule would count for everyone.
WHERE r.role IS NULL OR role.id IS NOT NULL
ORDER BY r.position;

INSERT INTO saved_lists (table_id, name, query)
SELECT id, l.name, l.query FROM tables, (VALUES
    (1, 'Active targets',   'active=true^ORDERBYplanned_end_time'),
    (2, 'At warning',       'active=true^warning_reached=true^has_breached=false^ORDERBYplanned_end_time'),
    (3, 'Breached targets', 'has_breached=true^ORDERBYDESCbreached_at'),
    (4, 'Achieved targets', 'stage=achieved^ORDERBYDESCend_time')
) l (position, name, query) WHERE tables.name = 'task_sla' ORDER BY l.position;

-- A standard Monday-Friday 09:00-17:00 UTC schedule to get started.
WITH s AS (
    INSERT INTO sla_schedules (name, timezone)
    VALUES ('Business hours (UTC)', 'UTC')
    RETURNING id
)
INSERT INTO sla_schedule_windows (schedule_id, day_of_week, start_minute, end_minute)
SELECT s.id, d, 540, 1020 FROM s, unnest(ARRAY[1, 2, 3, 4, 5]) d;

UPDATE tables_revision SET revision = revision + 1;
