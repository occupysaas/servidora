-- W1: Declarative flows, execution runs, and per-step audit logs.
CREATE TABLE flows (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    name              text NOT NULL CHECK (name <> ''),
    description       text NOT NULL DEFAULT '',
    table_id          integer NOT NULL REFERENCES tables,
    trigger_event     text NOT NULL CHECK (trigger_event IN ('create', 'update', 'both')),
    trigger_condition text NOT NULL DEFAULT '',
    steps             jsonb NOT NULL DEFAULT '[]'::jsonb,
    active            boolean NOT NULL DEFAULT true,
    revision          integer NOT NULL DEFAULT 1,
    created_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by        text NOT NULL
);
CREATE INDEX flows_table_active ON flows (table_id, id) WHERE active;

CREATE TABLE flow_runs (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    flow_id           uuid NOT NULL REFERENCES flows ON DELETE CASCADE,
    flow_revision     integer NOT NULL,
    table_id          integer NOT NULL REFERENCES tables,
    record_id         uuid NOT NULL,
    status            text NOT NULL CHECK (status IN ('running', 'waiting', 'completed', 'failed', 'cancelled')),
    steps_snapshot    jsonb NOT NULL,
    cursor            jsonb NOT NULL DEFAULT '[]'::jsonb,
    waiting_kind      text NOT NULL DEFAULT '' CHECK (waiting_kind IN ('', 'condition', 'duration', 'approval', 'task')),
    waiting_step_id   text NOT NULL DEFAULT '',
    waiting_condition text NOT NULL DEFAULT '',
    waiting_round_id  uuid REFERENCES approval_rounds ON DELETE SET NULL,
    waiting_task_id   uuid REFERENCES records.task ON DELETE SET NULL,
    waiting_on_reject text NOT NULL DEFAULT '' CHECK (waiting_on_reject IN ('', 'stop', 'continue')),
    resume_at         timestamptz,
    last_approval     text NOT NULL DEFAULT '' CHECK (last_approval IN ('', 'approved', 'rejected')),
    last_task_state   text NOT NULL DEFAULT '',
    steps_executed    integer NOT NULL DEFAULT 0,
    triggered_by      text NOT NULL,
    triggered_by_id   uuid REFERENCES users ON DELETE SET NULL,
    error_message     text NOT NULL DEFAULT '',
    started_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_at        timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    finished_at       timestamptz
);
CREATE INDEX flow_runs_flow ON flow_runs (flow_id, id DESC);
CREATE INDEX flow_runs_record ON flow_runs (record_id, id DESC);
CREATE INDEX flow_runs_waiting_duration ON flow_runs (resume_at, id) WHERE status = 'waiting' AND waiting_kind = 'duration';
CREATE INDEX flow_runs_waiting_condition ON flow_runs (record_id) WHERE status = 'waiting' AND waiting_kind = 'condition';
CREATE INDEX flow_runs_waiting_approval ON flow_runs (waiting_round_id) WHERE status = 'waiting' AND waiting_kind = 'approval';
CREATE INDEX flow_runs_waiting_task ON flow_runs (waiting_task_id) WHERE status = 'waiting' AND waiting_kind = 'task';
CREATE UNIQUE INDEX flow_runs_active_unique ON flow_runs (flow_id, record_id) WHERE status IN ('running', 'waiting');

CREATE TABLE flow_run_steps (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id    uuid NOT NULL REFERENCES flow_runs ON DELETE CASCADE,
    step_id   text NOT NULL,
    step_name text NOT NULL,
    step_kind text NOT NULL,
    status    text NOT NULL CHECK (status IN ('completed', 'waiting', 'skipped', 'failed', 'cancelled')),
    detail    jsonb NOT NULL DEFAULT '{}'::jsonb,
    at        timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE INDEX flow_run_steps_run ON flow_run_steps (run_id, id);

-- An approval that a flow asked for is not the one that the task itself needs.
ALTER TABLE approval_rounds ADD COLUMN by_flow boolean NOT NULL DEFAULT false;
