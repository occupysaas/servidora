-- P1: Reports and a dashboard — saved declarative reports, dashboards, widgets,
-- and a seeded shared Operations dashboard covering open work, age, volume, and
-- service level targets met.

CREATE TABLE saved_reports (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id      uuid REFERENCES users ON DELETE CASCADE, -- NULL is shared for everyone
    name         varchar(100) NOT NULL,
    description  varchar(300) NOT NULL DEFAULT '',
    table_id     integer NOT NULL REFERENCES tables,
    query        text NOT NULL DEFAULT '',
    chart_type   varchar(20) NOT NULL DEFAULT 'bar'
        CHECK (chart_type IN ('number', 'bar', 'line', 'donut', 'table')),
    aggregate    varchar(20) NOT NULL DEFAULT 'count'
        CHECK (aggregate IN ('count', 'sum', 'avg', 'min', 'max', 'percent')),
    group_by     varchar(200) NOT NULL DEFAULT '',
    bucket       varchar(20) NOT NULL DEFAULT 'value'
        CHECK (bucket IN ('value', 'day', 'week', 'month', 'age')),
    metric_field varchar(200) NOT NULL DEFAULT '',
    target_query text NOT NULL DEFAULT '',
    sort         varchar(20) NOT NULL DEFAULT 'value_desc'
        CHECK (sort IN ('value_desc', 'value_asc', 'label_asc', 'label_desc')),
    row_limit    integer NOT NULL DEFAULT 25
        CHECK (row_limit BETWEEN 1 AND 100),
    created_at   timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_at   timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE INDEX saved_reports_user_table ON saved_reports (user_id, table_id);

CREATE TABLE dashboards (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id     uuid REFERENCES users ON DELETE CASCADE, -- NULL is shared for everyone
    name        varchar(100) NOT NULL,
    description varchar(300) NOT NULL DEFAULT '',
    is_default  boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_at  timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE INDEX dashboards_user_id ON dashboards (user_id);
-- One default for each person, and one for everyone.
CREATE UNIQUE INDEX dashboards_default ON dashboards (user_id) NULLS NOT DISTINCT WHERE is_default;

CREATE TABLE dashboard_widgets (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    dashboard_id uuid NOT NULL REFERENCES dashboards ON DELETE CASCADE,
    report_id    uuid NOT NULL REFERENCES saved_reports ON DELETE CASCADE,
    title        varchar(100) NOT NULL DEFAULT '',
    width        smallint NOT NULL DEFAULT 1 CHECK (width IN (1, 2)),
    position     integer NOT NULL DEFAULT 0
);
CREATE INDEX dashboard_widgets_dashboard ON dashboard_widgets (dashboard_id, position, id);

-- Seed starter shared reports covering open work, age, volume, and targets met.
WITH seeded_reports AS (
    INSERT INTO saved_reports (
        user_id, name, description, table_id, query, chart_type, aggregate,
        group_by, bucket, metric_field, target_query, sort, row_limit
    )
    SELECT NULL, r.name, r.description, t.id, r.query, r.chart_type, r.aggregate,
           r.group_by, r.bucket, '', r.target_query, r.sort, r.row_limit
    FROM (VALUES
        (1, 'Open work',
            'Active tasks across the service desk.',
            'task', 'active=true', 'number', 'count',
            '', 'value', '', 'value_desc', 25),
        (2, 'Targets met',
            'Share of non-cancelled service level targets that have not breached.',
            'task_sla', 'stage!=cancelled', 'number', 'percent',
            '', 'value', 'has_breached=false', 'value_desc', 25),
        (3, 'Open work by priority',
            'Active tasks grouped by priority.',
            'task', 'active=true', 'bar', 'count',
            'priority', 'value', '', 'value_desc', 25),
        (4, 'Open work age',
            'How long active tasks have been open.',
            'task', 'active=true', 'bar', 'count',
            'opened_at', 'age', '', 'label_asc', 25),
        (5, 'Work volume by day',
            'Tasks created each day over the last 30 days.',
            'task', 'sys_created_on>=javascript:gs.daysAgoStart(30)', 'line', 'count',
            'sys_created_on', 'day', '', 'label_asc', 60),
        (6, 'Service level targets by stage',
            'Attached service level targets by current stage.',
            'task_sla', '', 'donut', 'count',
            'stage', 'value', '', 'value_desc', 25),
        (7, 'Targets met by type',
            'Response and resolution service level attainment.',
            'task_sla', 'stage!=cancelled', 'bar', 'percent',
            'target_type', 'value', 'has_breached=false', 'value_desc', 25),
        (8, 'Open incidents by state',
            'Active incidents grouped by state.',
            'incident', 'active=true', 'bar', 'count',
            'state', 'value', '', 'value_desc', 25)
    ) r (pos, name, description, table_name, query, chart_type, aggregate, group_by, bucket, target_query, sort, row_limit)
    JOIN tables t ON t.name = r.table_name
    ORDER BY r.pos
    RETURNING id, name
),
ops_dashboard AS (
    INSERT INTO dashboards (user_id, name, description, is_default)
    VALUES (
        NULL,
        'Operations dashboard',
        'Open work, age, daily volume, and service level targets met.',
        true
    )
    RETURNING id
)
INSERT INTO dashboard_widgets (dashboard_id, report_id, title, width, position)
SELECT d.id, r.id, '', w.width, w.position
FROM ops_dashboard d
JOIN (VALUES
    ('Open work',                      1, 1),
    ('Targets met',                    1, 2),
    ('Open work by priority',          1, 3),
    ('Open work age',                  1, 4),
    ('Work volume by day',             2, 5),
    ('Service level targets by stage', 1, 6),
    ('Targets met by type',            1, 7)
) w (report_name, width, position) ON true
JOIN seeded_reports r ON r.name = w.report_name
ORDER BY w.position;
