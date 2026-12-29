-- Hidden tables and fields keep their records and values. The pages leave them
-- out, and programs still reach them.
ALTER TABLE tables ADD hidden boolean NOT NULL DEFAULT false;
ALTER TABLE fields ADD hidden boolean NOT NULL DEFAULT false;
ALTER TABLE fields ADD CHECK (NOT (hidden AND mandatory));

-- How the form of a table is arranged. Without it, a table uses that of the
-- nearest table that it extends, or else shows its fields one after another.
ALTER TABLE tables ADD form jsonb;
