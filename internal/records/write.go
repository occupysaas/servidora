package records

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// maxEntry is the most characters in one journal entry.
const maxEntry = 100_000

// change is what a request writes to a record.
type change struct {
	sets    []set
	entries []set // for journals
}

type set struct {
	field *tables.Field
	value *string // nil empties the field
}

// sql is the value as the column's own type, so that a comparison sees the same
// rounding as the column.
func (s set) sql(placeholder string) string {
	if s.field.Type == tables.Number {
		return fmt.Sprintf("%s::text::numeric(18, %d)", placeholder, s.field.Decimals)
	}
	return placeholder + "::text::" + cast(s.field.Type)
}

// read checks the fields that a request sends. As documented for reading, it
// leaves out what isn't a field. Programs also send standard fields back, and
// those only the server changes.
func read(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, body map[string]any, shown, isNew bool) (change, error) {
	var ch change
	wrong := map[string]string{}
	for i := range t.Fields {
		f := &t.Fields[i]
		sent, ok := body[f.Name]
		if !ok && !isNew {
			continue
		}
		s, ok := text(sent, shown)
		if !ok {
			wrong[f.Name] = "Send text, a number, true or false."
			continue
		}
		if s == "" {
			switch {
			case f.Type == tables.Journal && !isNew:
			case f.Mandatory:
				wrong[f.Name] = "Enter a value."
			case f.Type == tables.Journal || isNew:
			case f.Type == tables.YesNo:
				no := "false"
				ch.sets = append(ch.sets, set{f, &no})
			default:
				ch.sets = append(ch.sets, set{f, nil})
			}
			continue
		}
		if shown {
			var message string
			var err error
			if s, message, err = stored(ctx, tx, c, f, s); err != nil {
				return ch, err
			}
			if message != "" {
				wrong[f.Name] = message
				continue
			}
		}
		value, message := check(f, s)
		if message == "" && isNew && inactive(f, value) {
			message = "This choice is no longer offered."
		}
		if message != "" {
			wrong[f.Name] = message
			continue
		}
		if f.Type == tables.Journal {
			ch.entries = append(ch.entries, set{f, &value})
		} else {
			ch.sets = append(ch.sets, set{f, &value})
		}
	}
	if len(wrong) > 0 {
		return ch, httpapi.Invalid(wrong)
	}
	return ch, nil
}

func inactive(f *tables.Field, value string) bool {
	return f.Type == tables.Choice && slices.ContainsFunc(f.Choices, func(o tables.Option) bool { return o.Value == value && !o.Active })
}

// stored finds the value behind what people see.
func stored(ctx context.Context, tx pgx.Tx, c *tables.Catalog, f *tables.Field, s string) (value, wrong string, err error) {
	switch f.Type {
	case tables.Choice:
		for _, o := range f.Choices {
			if o.Label == s {
				return o.Value, "", nil
			}
		}
	case tables.Reference:
		if _, ok := recordID(s); ok {
			return s, "", nil
		}
		target := c.Table(f.Table)
		rows, err := tx.Query(ctx, "SELECT replace(d.id::text, '-', '') FROM "+target.SQL()+" d WHERE "+title(target, "d")+" = $1 LIMIT 2", s)
		if err != nil {
			return "", "", err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		switch {
		case err != nil:
			return "", "", err
		case len(ids) == 0:
			return "", "There is no such record.", nil
		case len(ids) > 1:
			return "", "Several records have this name. Send the sys_id.", nil
		}
		return ids[0], "", nil
	}
	return s, "", nil
}

// insert adds a record and returns its ID.
func insert(ctx context.Context, tx pgx.Tx, t *tables.Table, ch change, who string) (string, error) {
	columns := []string{"class", "created_at", "updated_at", "created_by", "updated_by"}
	values := []string{"$1", "date_trunc('second', now())", "date_trunc('second', now())", "$2", "$2"}
	args := []any{t.ID, who}
	for _, s := range ch.sets {
		args = append(args, s.value)
		columns = append(columns, s.field.Column())
		values = append(values, s.sql(fmt.Sprintf("$%d", len(args))))
	}
	var id string
	err := tx.QueryRow(ctx, "INSERT INTO "+t.SQL()+" ("+strings.Join(columns, ", ")+") VALUES ("+
		strings.Join(values, ", ")+") RETURNING replace(id::text, '-', '')", args...).Scan(&id)
	if err != nil {
		return "", explain(err, t)
	}
	return id, write(ctx, tx, id, ch.entries, who)
}

// later is the time of a change. The change may have waited for another one, so
// it can't be the time at which it started.
const later = "greatest(updated_at, date_trunc('second', clock_timestamp()))"

// update changes a record. If nothing is different, the record stays as it is,
// with the same person and time of its last change.
func update(ctx context.Context, tx pgx.Tx, t *tables.Table, id string, ch change, who string) error {
	var there bool
	err := tx.QueryRow(ctx, "SELECT TRUE FROM "+t.SQL()+" WHERE id = $1::uuid FOR NO KEY UPDATE", id).Scan(&there)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoRecord
	}
	if err != nil {
		return err
	}
	args := []any{id, who, len(ch.entries) > 0}
	sets, different := "", "$3::boolean"
	for _, s := range ch.sets {
		if s.value != nil && inactive(s.field, *s.value) {
			var same bool
			if err := tx.QueryRow(ctx, "SELECT "+s.field.Column()+" IS NOT DISTINCT FROM $2::text FROM "+t.SQL()+" WHERE id = $1::uuid", id, s.value).Scan(&same); err != nil {
				return err
			}
			if !same {
				return httpapi.Invalid(map[string]string{s.field.Name: "This choice is no longer offered."})
			}
		}
		args = append(args, s.value)
		value := s.sql(fmt.Sprintf("$%d", len(args)))
		sets += ", " + s.field.Column() + " = " + value
		different += " OR " + s.field.Column() + " IS DISTINCT FROM " + value
	}
	_, err = tx.Exec(ctx, "UPDATE "+t.SQL()+" SET version = version + 1, updated_by = $2, updated_at = "+later+
		sets+" WHERE id = $1::uuid AND ("+different+")", args...)
	if err != nil {
		return explain(err, t)
	}
	return write(ctx, tx, id, ch.entries, who)
}

func write(ctx context.Context, tx pgx.Tx, id string, entries []set, who string) error {
	for _, e := range entries {
		if _, err := tx.Exec(ctx, `INSERT INTO journal_entries (record_id, field_id, body, created_at, created_by)
			VALUES ($1::uuid, $2, $3, date_trunc('second', clock_timestamp()), $4)`, id, e.field.ID, e.value, who); err != nil {
			return err
		}
	}
	return nil
}

// remove deletes a record. The fields that point to it become empty, which
// changes those records too.
func remove(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id, who string) error {
	var there bool
	// Nobody can point to the record any more once it is locked.
	err := tx.QueryRow(ctx, "SELECT TRUE FROM "+t.SQL()+" WHERE id = $1::uuid FOR UPDATE", id).Scan(&there)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoRecord
	}
	if err != nil {
		return err
	}
	for _, other := range c.Tables {
		for i := range other.Fields {
			if f := &other.Fields[i]; f.Type == tables.Reference && f.Table == t.Name {
				if _, err := tx.Exec(ctx, "UPDATE "+other.SQL()+" SET "+f.Column()+" = NULL, version = version + 1, updated_by = $2, updated_at = "+later+
					" WHERE "+f.Column()+" = $1::uuid", id, who); err != nil {
					return err
				}
			}
		}
	}
	tag, err := tx.Exec(ctx, "DELETE FROM "+t.SQL()+" WHERE id = $1::uuid", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNoRecord
	}
	_, err = tx.Exec(ctx, "DELETE FROM journal_entries WHERE record_id = $1::uuid", id)
	return err
}

// explain says which field the database refused.
func explain(err error, t *tables.Table) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.Code {
	case "23503": // points to nothing
		for i := range t.Fields {
			if f := &t.Fields[i]; pg.ConstraintName == fmt.Sprintf("t%d_%s_fkey", t.ID, f.Column()) {
				return httpapi.Invalid(map[string]string{f.Name: "There is no such record."})
			}
		}
	case "22003": // only after rounding up
		return httpapi.Fail(http.StatusBadRequest, "A number has too many digits.")
	}
	return err
}
