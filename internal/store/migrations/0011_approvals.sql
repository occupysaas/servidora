-- Who someone reports to, and who answers for them while they are away.
ALTER TABLE users
    ADD manager    uuid REFERENCES users ON DELETE SET NULL,
    ADD deputy     uuid REFERENCES users ON DELETE SET NULL,
    ADD away_until date; -- the last day
CREATE INDEX users_deputy ON users (deputy) WHERE deputy IS NOT NULL;

INSERT INTO tables (name, label, storage) VALUES ('sysapproval_approver', 'Approval', 'records.sysapproval_approver');

-- Everyone who is asked at once about a task. everyone says whether all of them
-- must approve; otherwise the first answer counts.
CREATE TABLE approval_rounds (
    id       uuid PRIMARY KEY DEFAULT uuidv7(),
    task_id  uuid NOT NULL REFERENCES records.task ON DELETE CASCADE,
    everyone boolean NOT NULL,
    state    text NOT NULL DEFAULT 'requested' CHECK (state IN ('requested', 'approved', 'rejected', 'cancelled')),
    asked_by uuid[] NOT NULL -- who can't answer, because it is their own request
);
CREATE INDEX approval_rounds_task ON approval_rounds (task_id, id);

CREATE TABLE records.sysapproval_approver (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    class       integer NOT NULL REFERENCES tables,
    version     integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    updated_by  text NOT NULL,
    sysapproval uuid REFERENCES records.task ON DELETE SET NULL,
    approver    uuid REFERENCES users ON DELETE SET NULL,
    state       varchar(100),
    comments    varchar(1000),
    decided_by  uuid REFERENCES users ON DELETE SET NULL,
    decided_at  timestamptz,
    by_email    boolean NOT NULL DEFAULT false,
    round       uuid REFERENCES approval_rounds ON DELETE SET NULL -- not a field
);
CREATE INDEX sysapproval_approver_round ON records.sysapproval_approver (round);

INSERT INTO fields (table_id, name, label, type, mandatory, max_length, target, preset, storage)
SELECT t.id, f.name, f.label, f.type, false, f.length, target.id, f.preset, f.name
FROM (VALUES
    (1, 'sys_user',             'manager',     'Manager',           'reference', NULL::integer, 'sys_user', NULL),
    (2, 'sysapproval_approver', 'sysapproval', 'Approval for',      'reference', NULL,          'task',     NULL),
    (3, 'sysapproval_approver', 'approver',    'Approver',          'reference', NULL,          'sys_user', NULL),
    (4, 'sysapproval_approver', 'state',       'State',             'choice',    NULL,          NULL,       'requested'),
    (5, 'sysapproval_approver', 'comments',    'Reason',            'text',      1000,          NULL,       NULL),
    (6, 'sysapproval_approver', 'decided_by',  'Answered by',       'reference', NULL,          'sys_user', NULL),
    (7, 'sysapproval_approver', 'decided_at',  'Answered',          'date_time', NULL,          NULL,       NULL),
    (8, 'sysapproval_approver', 'by_email',    'Answered by email', 'yes_no',    NULL,          NULL,       NULL)
) f (position, table_name, name, label, type, length, target, preset)
JOIN tables t ON t.name = f.table_name
LEFT JOIN tables target ON target.name = f.target
ORDER BY f.position;

INSERT INTO field_choices (field_id, value, label, active, position)
SELECT f.id, c.value, c.label, true, c.position
FROM (VALUES (1, 'requested', 'Requested'), (2, 'approved', 'Approved'), (3, 'rejected', 'Refused'), (4, 'cancelled', 'Cancelled')) c (position, value, label)
JOIN fields f ON f.name = 'state' JOIN tables t ON t.id = f.table_id AND t.name = 'sysapproval_approver';

-- Answers go through /approvals, which checks whose turn it is. So only
-- administrators change these records.
INSERT INTO access_rules (table_id, action, role_id, condition)
SELECT t.id, 'read', role.id, r.condition
FROM (VALUES (1, 'agent', ''), (2, NULL, 'approver=javascript:gs.getUserID()')) r (position, role, condition)
JOIN tables t ON t.name = 'sysapproval_approver'
LEFT JOIN records.sys_user_role role ON role.name = r.role
ORDER BY r.position;

-- Who approves an item of the catalog. See the type Rule in internal/approvals.
CREATE TABLE catalog_approvals (
    item_id uuid PRIMARY KEY REFERENCES records.sc_cat_item ON DELETE CASCADE,
    rule    jsonb NOT NULL
);
ALTER TABLE request_details ADD approval jsonb; -- the rule when it was sent

-- Emails that are still to be sent. The link in one is made when it is sent, and
-- only its hash is kept, so a copy of the database can't be used to approve.
CREATE TABLE approval_emails (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    approval_id uuid NOT NULL REFERENCES records.sysapproval_approver ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    tries       integer NOT NULL DEFAULT 0,
    next_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX approval_emails_next ON approval_emails (next_at);
CREATE INDEX approval_emails_approval ON approval_emails (approval_id);
CREATE INDEX approval_emails_user ON approval_emails (user_id);
CREATE TABLE approval_links (
    token_hash  bytea PRIMARY KEY,
    approval_id uuid NOT NULL REFERENCES records.sysapproval_approver ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL
);
CREATE INDEX approval_links_approval ON approval_links (approval_id);
CREATE INDEX approval_links_user ON approval_links (user_id);
CREATE INDEX approval_links_expires ON approval_links (expires_at);

UPDATE tables_revision SET revision = revision + 1;
