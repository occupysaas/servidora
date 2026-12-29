package records

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/tables"
)

// What other parts of Servidora do with records, as part of their own change.
// Rules apply to p as always. Use p.Unlimited for what follows from something
// that the person may do. Save rules don't count for these steps.

// Create adds a record. What values doesn't have gets its default.
func Create(ctx context.Context, tx pgx.Tx, c *tables.Catalog, table string, values map[string]any, p access.Person) (string, error) {
	t := c.Table(table)
	ch, err := read(ctx, tx, c, t, values, false, true, p)
	if err != nil {
		return "", err
	}
	ch.own = true
	id, _, err := insert(ctx, tx, c, t, ch, p)
	return id, err
}

// Change changes a record.
func Change(ctx context.Context, tx pgx.Tx, c *tables.Catalog, table, id string, values map[string]any, p access.Person) error {
	t := c.Table(table)
	ch, err := read(ctx, tx, c, t, values, false, false, p)
	if err != nil {
		return err
	}
	ch.own = true
	_, err = update(ctx, tx, c, t, id, ch, p)
	return err
}

// Save does what a request to the Table API does: it adds a record if id is
// empty and changes that one otherwise, with the save rules and with what
// follows from the change. With shown, values are what people see. It returns the
// ID.
func (s *Service) Save(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, values map[string]any, shown bool, p access.Person) (string, error) {
	isNew := id == ""
	ch, err := read(ctx, tx, c, t, values, shown, isNew, p)
	if err != nil {
		return "", err
	}
	var changed []string
	if isNew {
		id, changed, err = insert(ctx, tx, c, t, ch, p)
	} else {
		changed, err = update(ctx, tx, c, t, id, ch, p)
	}
	if follow := s.Changed[t.Chain()[0].Name]; err == nil && follow != nil {
		err = follow(ctx, tx, c, id, changed, isNew, p)
	}
	return id, err
}

// Readable says whether the person may read a record.
func Readable(ctx context.Context, tx pgx.Tx, c *tables.Catalog, table, id string, p access.Person) (bool, error) {
	return allowed(ctx, tx, c, c.Table(table), id, p, tables.Read)
}

// Visible is a query for the IDs of the records of a table that the person may
// read, to use inside another one. Its arguments come after those in args.
func Visible(c *tables.Catalog, table string, p access.Person, args ...any) (string, []any, error) {
	t := c.Table(table)
	b := newBuilder(c, t, p)
	b.args = args
	sql := "SELECT a.id" + b.from() + " WHERE " + b.permit(t, "a", tables.Read)
	return sql, b.args, b.err
}

// Check looks at a value for f as if someone saved it, and returns how it is
// stored and what people see. If it is wrong, it says why.
func Check(ctx context.Context, tx pgx.Tx, c *tables.Catalog, f tables.Field, s string, p access.Person) (value, shown, wrong string, err error) {
	value, wrong = check(&f, s)
	switch {
	case wrong != "":
	case inactive(&f, value):
		wrong = "This choice is no longer offered."
	case f.Type == tables.Choice:
		for _, o := range f.Choices {
			if o.Value == value {
				shown = o.Label
			}
		}
	case f.Type == tables.Reference:
		t := c.Table(f.Table)
		if t == nil {
			return "", "", "There is no such record.", nil
		}
		yes, err := allowed(ctx, tx, c, t, value, p, tables.Read)
		if err != nil {
			return "", "", "", err
		}
		if !yes {
			return "", "", "There is no such record.", nil
		}
		b := newBuilder(c, t, p)
		sql := "SELECT coalesce(" + b.title(t, "a") + "::text, '')" + b.from() + " WHERE a.id = " + b.arg(value) + "::uuid"
		if b.err != nil {
			return "", "", "", b.err
		}
		if err := tx.QueryRow(ctx, sql, b.args...).Scan(&shown); err != nil {
			return "", "", "", err
		}
	}
	return value, shown, wrong, nil
}

// Writing runs a change in a transaction, and runs it again if the database ended
// it because two changes waited for each other.
func Writing(ctx context.Context, db *pgxpool.Pool, do func(pgx.Tx) error) error {
	return writing(ctx, db, do)
}

// Writable says whether the person may change a record.
func Writable(ctx context.Context, tx pgx.Tx, c *tables.Catalog, table, id string, p access.Person) (bool, error) {
	return allowed(ctx, tx, c, c.Table(table), id, p, tables.Write)
}
