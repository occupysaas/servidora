-- Fast lookup of a person's own tickets in the self-service portal.
CREATE INDEX task_opened_by ON records.task (opened_by, id) WHERE opened_by IS NOT NULL;
CREATE INDEX sc_request_requested_for ON records.sc_request (requested_for, id) WHERE requested_for IS NOT NULL;
