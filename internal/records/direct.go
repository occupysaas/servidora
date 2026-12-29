package records

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	id, changed, err := insert(ctx, tx, c, t, ch, p)
	if err != nil {
		return "", err
	}
	return id, after(ctx, tx, c, t, id, changed, true, p)
}

// Change changes a record.
func Change(ctx context.Context, tx pgx.Tx, c *tables.Catalog, table, id string, values map[string]any, p access.Person) error {
	t := c.Table(table)
	ch, err := read(ctx, tx, c, t, values, false, false, p)
	if err != nil {
		return err
	}
	ch.own = true
	changed, err := update(ctx, tx, c, t, id, ch, p)
	if err != nil {
		return err
	}
	return after(ctx, tx, c, t, id, ch.withEntries(changed), false, p)
}

// withEntries adds the journals that got an entry to the fields that changed.
func (ch change) withEntries(fields []string) []string {
	fields = slices.Clone(fields)
	for _, e := range ch.entries {
		fields = append(fields, e.field.Name)
	}
	return fields
}

// Save does what a request to the Table API does: it adds a record if id is
// empty and changes that one otherwise, with the save rules and with what
// follows from the change. With shown, values are what people see. It returns the
// ID.
func (s *Service) Save(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, values map[string]any, shown bool, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, id, "", values, shown, false, p)
}

// Import is Save for a new record that keeps the ID it had elsewhere, if there is
// one. Nobody else may have it here.
func (s *Service) Import(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, keep string, values map[string]any, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, "", keep, values, true, false, p)
}

// ImportValues is like Import with explicit control over whether input values
// are interpreted as display values.
func (s *Service) ImportValues(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, keep string, values map[string]any, shown bool, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, "", keep, values, shown, false, p)
}

// Step is Create or Change with what follows from it in requests and changes, as
// if a person had done it. Flows use it.
func (s *Service) Step(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, values map[string]any, p access.Person) (string, error) {
	return s.put(ctx, tx, c, t, id, "", values, false, true, p)
}

func (s *Service) put(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id, keep string, values map[string]any, shown, own bool, p access.Person) (string, error) {
	if !own {
		afresh(tx)
	}
	isNew := id == ""
	ch, err := read(ctx, tx, c, t, values, shown, isNew, p)
	if err != nil {
		return "", err
	}
	ch.id, ch.own = keep, own
	var changed []string
	if isNew {
		id, changed, err = insert(ctx, tx, c, t, ch, p)
	} else {
		changed, err = update(ctx, tx, c, t, id, ch, p)
	}
	if follow := s.Changed[t.Chain()[0].Name]; err == nil && follow != nil {
		err = follow(ctx, tx, c, id, changed, isNew, p)
	}
	if err == nil {
		err = after(ctx, tx, c, t, id, ch.withEntries(changed), isNew, p)
	}
	if err == nil && !own {
		err = Follow(ctx, tx)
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

// Class returns the concrete table that a record belongs to, resolving child
// classes when the record was accessed through a parent table.
func Class(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string) (*tables.Table, error) {
	var class int
	if err := tx.QueryRow(ctx, "SELECT class FROM "+t.Chain()[0].SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
		return nil, err
	}
	own := c.OfID(class)
	if own == nil {
		return nil, fmt.Errorf("no table has the number %d", class)
	}
	return own, nil
}

// Lock keeps others from changing the record id of t until the end of the
// transaction. It says whether the record is there.
func Lock(ctx context.Context, tx pgx.Tx, t *tables.Table, id string) (bool, error) {
	err := lock(ctx, tx, t.Chain()[0], id, "NO KEY UPDATE")
	if errors.Is(err, errNoRecord) {
		return false, nil
	}
	return err == nil, err
}

// MatchesCondition says whether record id of t fits an encoded-query condition.
// An empty condition always matches. Conditions are evaluated with Servidora's
// rights while keeping p for scripts such as javascript:gs.getUserID().
func MatchesCondition(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id, condition string, p access.Person) (yes bool, err error) {
	if condition == "" {
		return true, nil
	}
	b := newBuilder(c, t, access.System)
	b.me, b.strict = p, true
	where, err := b.condition1(condition)
	if err != nil {
		return false, err
	}
	sql := "SELECT EXISTS (SELECT" + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid AND (" + where + "))"
	err = tx.QueryRow(ctx, sql, b.args...).Scan(&yes)
	return yes, err
}

// ReadValues returns the display text of the named fields on one record.
// Unknown or journal fields are left out.
func ReadValues(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, names []string) (map[string]string, error) {
	return ReadValuesFor(ctx, tx, c, t, id, names, access.System)
}

// ReadValuesFor is ReadValues for a person. It leaves out fields that they can't
// read, and has nothing for references to records that they can't read. Whether
// they can read this record is up to the caller.
func ReadValuesFor(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, names []string, p access.Person) (map[string]string, error) {
	result := map[string]string{}
	if len(names) == 0 {
		return result, nil
	}
	b := newBuilder(c, t, p)
	var cols []string
	var kept []string
	seen := map[string]bool{}
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		col, ok, err := b.column(name)
		if err != nil || !ok || col.hidden || col.kind == tables.Journal {
			continue
		}
		cols = append(cols, "coalesce("+b.display(col)+"::text, '')")
		kept = append(kept, name)
	}
	if len(kept) == 0 {
		return result, nil
	}
	vals := make([]string, len(kept))
	into := make([]any, len(kept))
	for i := range vals {
		into[i] = &vals[i]
	}
	sql := "SELECT " + strings.Join(cols, ", ") + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid"
	if b.err != nil {
		return nil, b.err
	}
	if err := tx.QueryRow(ctx, sql, b.args...).Scan(into...); err != nil {
		return nil, err
	}
	for i, name := range kept {
		result[name] = vals[i]
	}
	return result, nil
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
