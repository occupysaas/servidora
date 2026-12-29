-- Compatible APIs (X1): sequential import set numbers, per-row import outcomes,
-- and per-user service catalog carts.
CREATE SEQUENCE compat_import_set_seq;

CREATE TABLE compat_import_rows (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    import_set    text NOT NULL,
    table_id      integer NOT NULL REFERENCES tables,
    target_id     uuid,
    status        text NOT NULL CHECK (status IN ('inserted', 'updated', 'ignored', 'error')),
    display_name  text NOT NULL DEFAULT '',
    display_value text NOT NULL DEFAULT '',
    error_message text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT date_trunc('second', now()),
    created_by    text NOT NULL
);
CREATE INDEX compat_import_rows_table_target ON compat_import_rows (table_id, target_id, created_at DESC, id DESC) WHERE target_id IS NOT NULL;
CREATE INDEX compat_import_rows_set ON compat_import_rows (import_set, id);

CREATE TABLE compat_catalog_cart (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    item_id    uuid NOT NULL REFERENCES records.sc_cat_item ON DELETE CASCADE,
    quantity   integer NOT NULL CHECK (quantity BETWEEN 1 AND 50),
    answers    jsonb NOT NULL,
    -- For whom the whole cart is, or empty for the person who ordered it. It is
    -- checked when the order is sent.
    requested_for uuid,
    created_at timestamptz NOT NULL DEFAULT date_trunc('second', now())
);
CREATE INDEX compat_catalog_cart_user ON compat_catalog_cart (user_id, created_at, id);
