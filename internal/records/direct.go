package records

import (
	"context"
	"strings"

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
	return s.put(ctx, tx, c, t, id, "", values, shown, p)
}

// Import is Save for a new record that keeps the ID it had elsewhere, if there is
// one. Nobody else may have it here.
func (s *Service) Import(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, keep string, values map[string]any, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, "", keep, values, true, p)
}

// ImportValues is like Import with explicit control over whether input values
// are interpreted as display values.
func (s *Service) ImportValues(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, keep string, values map[string]any, shown bool, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, "", keep, values, shown, p)
}

func (s *Service) put(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id, keep string, values map[string]any, shown bool, p access.Person) (string, error) {
	isNew := id == ""
	ch, err := read(ctx, tx, c, t, values, shown, isNew, p)
	if err != nil {
		return "", err
	}
	ch.id = keep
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

// IsID says whether s looks like the ID of a record.
func IsID(s string) bool {
	_, ok := recordID(s)
	return ok
}

// WithID says whether a record of t, or of a table that extends it, has the ID.
func WithID(ctx context.Context, tx pgx.Tx, t *tables.Table, id string) (there bool, err error) {
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+source(t, "a")+" WHERE a.id = $1::uuid)", id).Scan(&there)
	return there, err
}

// With finds up to two records of t that the person may read and that have the
// values in the fields. Values are what people see. One that its field can't have
// finds none.
func (s *Service) With(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, fields []*tables.Field, values []string, p access.Person) ([]string, error) {
	b := newBuilder(c, t, p)
	where := []string{b.permit(t, "a", tables.Read)}
	for i, f := range fields {
		if f.Type == tables.Journal || !p.Field(f, tables.Read) {
			return nil, nil
		}
		value, wrong, err := stored(ctx, tx, c, f, values[i], p)
		if err != nil {
			return nil, err
		}
		if f.Name == "email" && f.Owner().Name == "sys_user" {
			value = strings.ToLower(value)
		}
		if wrong == "" {
			value, wrong = check(f, value)
		}
		if wrong != "" {
			return nil, nil
		}
		where = append(where, fieldSQL(f, "a")+" = "+set{field: f}.sql(b.arg(value)))
	}
	if b.err != nil {
		return nil, b.err
	}
	rows, err := tx.Query(ctx, "SELECT replace(a.id::text, '-', '')"+b.from()+" WHERE "+strings.Join(where, " AND ")+" LIMIT 2", b.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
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

// PermitSQL returns an EXISTS predicate that is true when the record identified
// by idExpr belongs to t (or a subclass of t) and p may perform action on it.
// Placeholders continue after len(args).
func PermitSQL(c *tables.Catalog, t *tables.Table, p access.Person, action, idExpr string, args []any) (string, []any, error) {
	b := newBuilder(c, t, p)
	b.args = args
	perm := b.permit(t, "a", action)
	if b.err != nil {
		return "", nil, b.err
	}
	if perm == "FALSE" {
		return "FALSE", args, nil
	}
	sql := "EXISTS (SELECT 1" + b.from() + " WHERE a.id = " + idExpr
	if perm != "TRUE" {
		sql += " AND " + perm
	}
	sql += ")"
	return sql, b.args, nil
}

// RecordSummary holds display metadata and current version of a record.
type RecordSummary struct {
	DisplayName  string
	DisplayValue string
	Version      int
}

// Summary reads the display field name, display value, and current version of
// a record in t (checking field read visibility for p).
func Summary(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person) (RecordSummary, error) {
	b := newBuilder(c, t, p)
	title := titleField(t)
	displayName := "sys_id"
	if title != nil && p.Field(title, tables.Read) {
		displayName = title.Name
	}
	var out RecordSummary
	out.DisplayName = displayName
	sql := "SELECT coalesce(" + b.title(t, "a") + "::text, ''), a.version" + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid"
	if b.err != nil {
		return out, b.err
	}
	if err := tx.QueryRow(ctx, sql, b.args...).Scan(&out.DisplayValue, &out.Version); err != nil {
		return out, err
	}
	return out, nil
}
