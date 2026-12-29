package records

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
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
func read(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, body map[string]any, shown, isNew bool, p access.Person) (change, error) {
	var ch change
	wrong, forbidden := map[string]string{}, map[string]string{}
	for _, f := range t.All() {
		sent, ok := body[f.Name]
		if !ok && !isNew {
			continue
		}
		s, fine := text(sent, shown)
		if !fine {
			wrong[f.Name] = "Send text, a number, true or false."
			continue
		}
		if !ok && f.Default != "" && !inactive(f, f.Default) {
			value := f.Default
			switch {
			case value == tables.DefaultNow && f.Type == tables.DateTime:
				// The database's clock, which also says when the record was created.
				var now time.Time
				if err := tx.QueryRow(ctx, "SELECT date_trunc('second', now())").Scan(&now); err != nil {
					return ch, err
				}
				value = now.UTC().Format(time.RFC3339)
			case value == tables.DefaultMe && f.Type == tables.Reference:
				value = p.ID
			}
			ch.sets = append(ch.sets, set{f, &value})
			continue
		}
		// A change tells whether the value was different. So it must not get that far
		// if the person can't read the field.
		if ok && !p.Field(f, tables.Write) && (isNew && s != "" || f.Type == tables.Journal && s != "" || !isNew && !p.Field(f, tables.Read)) {
			forbidden[f.Name] = cantChange
			continue
		}
		if s == "" && isNew && f.Name == "number" {
			number, err := nextNumber(ctx, tx, t)
			if err != nil {
				return ch, err
			}
			s = number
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
			if s, message, err = stored(ctx, tx, c, f, s, p); err != nil {
				return ch, err
			}
			if message != "" {
				wrong[f.Name] = message
				continue
			}
		}
		if f.Name == "email" && f.Owner().Name == "sys_user" {
			// People sign in with it.
			s = strings.ToLower(s)
			if a, err := mail.ParseAddress(s); err != nil || a.Address != s {
				wrong[f.Name] = "Enter an email address."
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
	if len(forbidden) > 0 {
		return ch, forbid(forbidden)
	}
	if len(wrong) > 0 {
		return ch, httpapi.Invalid(wrong)
	}
	return ch, nil
}

const cantChange = "You can't change this field."

func forbid(fields map[string]string) error {
	return &httpapi.Error{Status: http.StatusForbidden, Message: "You can't change some of the fields.", Fields: fields}
}

// allowed says whether the person may do action with the record as it is now.
func allowed(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, action string) (yes bool, err error) {
	if p.Everything() {
		return true, nil
	}
	b := newBuilder(c, t, p)
	sql := "SELECT EXISTS (SELECT" + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid AND " + b.permit(t, "a", action) + ")"
	if b.err != nil {
		return false, b.err
	}
	err = tx.QueryRow(ctx, sql, b.args...).Scan(&yes)
	return yes, err
}

// may returns an error unless the person may do action with the record. Someone
// who can't read it doesn't get to know that it exists.
func may(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, action string) error {
	if yes, err := allowed(ctx, tx, c, t, id, p, tables.Read); err != nil || !yes {
		return errors.Join(err, map[bool]error{true: errNoRecord}[err == nil])
	}
	yes, err := allowed(ctx, tx, c, t, id, p, action)
	if err == nil && !yes {
		return httpapi.Fail(http.StatusForbidden, "You can't do this with this record.")
	}
	return err
}

// reachable refuses references to records that the person can't read, with the
// same answer as for records that don't exist.
func reachable(ctx context.Context, tx pgx.Tx, c *tables.Catalog, ch change, p access.Person) error {
	me, _ := recordID(p.ID)
	for _, s := range ch.sets {
		if s.field.Type != tables.Reference || s.value == nil {
			continue
		}
		if id, _ := recordID(*s.value); id == me {
			continue // everyone knows themselves
		}
		yes, err := allowed(ctx, tx, c, c.Table(s.field.Table), *s.value, p, tables.Read)
		if err != nil {
			return err
		}
		if !yes {
			return httpapi.Invalid(map[string]string{s.field.Name: "There is no such record."})
		}
	}
	return nil
}

// nextNumber counts on for the nearest table that has numbers. It is empty if
// none has. A number isn't used again if saving the record fails.
func nextNumber(ctx context.Context, tx pgx.Tx, t *tables.Table) (string, error) {
	chain := t.Chain()
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i].Prefix == "" {
			continue
		}
		var n int64
		err := tx.QueryRow(ctx, "SELECT nextval('"+chain[i].Sequence()+"')").Scan(&n)
		return fmt.Sprintf("%s%07d", chain[i].Prefix, n), err
	}
	return "", nil
}

func inactive(f *tables.Field, value string) bool {
	return f.Type == tables.Choice && slices.ContainsFunc(f.Choices, func(o tables.Option) bool { return o.Value == value && !o.Active })
}

// stored finds the value behind what people see.
func stored(ctx context.Context, tx pgx.Tx, c *tables.Catalog, f *tables.Field, s string, p access.Person) (value, wrong string, err error) {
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
		b := newBuilder(c, target, p)
		sql := "SELECT replace(a.id::text, '-', '')" + b.from() + " WHERE " + b.title(target, "a") + " = " + b.arg(s) + " AND " + b.permit(target, "a", tables.Read) + " LIMIT 2"
		if b.err != nil {
			return "", "", b.err
		}
		rows, err := tx.Query(ctx, sql, b.args...)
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
func insert(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, ch change, p access.Person) (string, error) {
	if err := reachable(ctx, tx, c, ch, p); err != nil {
		return "", err
	}
	var id string
	who := p.Email
	for i, level := range t.Chain() {
		columns := []string{"class", "created_at", "updated_at", "created_by", "updated_by"}
		values := []string{"$1", "date_trunc('second', now())", "date_trunc('second', now())", "$2", "$2"}
		args := []any{t.ID, who}
		if i > 0 {
			columns, values, args = []string{"id"}, []string{"$1::uuid"}, []any{id}
		}
		for _, s := range ch.of(level) {
			args = append(args, s.value)
			columns = append(columns, s.field.Column())
			values = append(values, s.sql(fmt.Sprintf("$%d", len(args))))
		}
		err := tx.QueryRow(ctx, "INSERT INTO "+level.SQL()+" ("+strings.Join(columns, ", ")+") VALUES ("+
			strings.Join(values, ", ")+") RETURNING replace(id::text, '-', '')", args...).Scan(&id)
		if err != nil {
			return "", explain(err, level)
		}
	}
	// The conditions of a rule are about the record as it would be.
	if yes, err := allowed(ctx, tx, c, t, id, p, tables.Create); err != nil || !yes {
		return "", errors.Join(err, map[bool]error{true: httpapi.Fail(http.StatusForbidden, "You can't create this record.")}[err == nil])
	}
	if err := logged(ctx, tx, c, t, id, history.RecordCreated, ch, who); err != nil {
		return "", err
	}
	return id, write(ctx, tx, id, ch.entries, who)
}

// of is what the change writes to the columns of one table.
func (ch change) of(t *tables.Table) []set {
	var own []set
	for _, s := range ch.sets {
		if s.field.Owner() == t {
			own = append(own, s)
		}
	}
	return own
}

// lock keeps others from changing the record until the end of the transaction.
func lock(ctx context.Context, tx pgx.Tx, t *tables.Table, id, how string) error {
	var there bool
	err := tx.QueryRow(ctx, "SELECT TRUE FROM "+source(t, "a")+" WHERE a.id = $1::uuid FOR "+how+" OF a", id).Scan(&there)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoRecord
	}
	return err
}

// later is the time of a change. The change may have waited for another one, so
// it can't be the time at which it started.
const later = "greatest(updated_at, date_trunc('second', clock_timestamp()))"

// update changes a record. If nothing is different, the record stays as it is,
// with the same person and time of its last change.
func update(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, ch change, p access.Person) error {
	who := p.Email
	if err := lock(ctx, tx, t, id, "NO KEY UPDATE"); err != nil {
		return err
	}
	// Only now, because someone else may have changed the record until then.
	if err := may(ctx, tx, c, t, id, p, tables.Write); err != nil {
		return err
	}
	args, compare := []any{id}, []string{}
	var before, after []string
	for _, s := range ch.sets {
		args = append(args, s.value)
		before = append(before, column{sql: fieldSQL(s.field, "a"), kind: s.field.Type}.value()+"::text")
		after = append(after, column{sql: s.sql(fmt.Sprintf("$%d", len(args))), kind: s.field.Type}.value()+"::text")
		compare = append(compare, fieldSQL(s.field, "a")+" IS DISTINCT FROM "+s.sql(fmt.Sprintf("$%d", len(args))))
	}
	different := make([]bool, len(compare))
	var old, now []*string // the values as text, for the history
	if len(compare) > 0 {
		err := tx.QueryRow(ctx, "SELECT ARRAY["+strings.Join(compare, ", ")+"], ARRAY["+strings.Join(before, ", ")+"], ARRAY["+strings.Join(after, ", ")+
			"] FROM "+source(t, "a")+" WHERE a.id = $1::uuid", args...).Scan(&different, &old, &now)
		if err != nil {
			return explain(err, t)
		}
	}
	var changed change
	for i, s := range ch.sets {
		// If the person can't read the field, a record that stays as it is would
		// tell them that they guessed its value.
		if !different[i] && p.Field(s.field, tables.Read) {
			continue
		}
		if !p.Field(s.field, tables.Write) {
			return forbid(map[string]string{s.field.Name: cantChange})
		}
		if s.value != nil && inactive(s.field, *s.value) {
			return httpapi.Invalid(map[string]string{s.field.Name: "This choice is no longer offered."})
		}
		changed.sets = append(changed.sets, s)
	}
	if len(changed.sets) == 0 && len(ch.entries) == 0 {
		return nil
	}
	if err := reachable(ctx, tx, c, changed, p); err != nil {
		return err
	}
	var version int
	for i, level := range t.Chain() {
		args, sets := []any{id}, []string{}
		if i == 0 {
			args = append(args, who)
			sets = append(sets, "version = version + 1", "updated_by = $2", "updated_at = "+later)
		}
		for _, s := range changed.of(level) {
			args = append(args, s.value)
			sets = append(sets, s.field.Column()+" = "+s.sql(fmt.Sprintf("$%d", len(args))))
		}
		if len(sets) == 0 {
			continue
		}
		sql := "UPDATE " + level.SQL() + " SET " + strings.Join(sets, ", ") + " WHERE id = $1::uuid"
		var err error
		if i == 0 {
			err = tx.QueryRow(ctx, sql+" RETURNING version", args...).Scan(&version)
		} else {
			_, err = tx.Exec(ctx, sql, args...)
		}
		if err != nil {
			return explain(err, level)
		}
	}
	for i, s := range ch.sets {
		if different[i] {
			if err := remember(ctx, tx, id, version, s.field, old[i], now[i], who); err != nil {
				return err
			}
		}
	}
	if len(changed.sets) > 0 {
		if err := logged(ctx, tx, c, t, id, history.RecordChanged, changed, who); err != nil {
			return err
		}
	}
	for _, s := range changed.sets {
		if s.field.Name == "name" && s.field.Owner().Name == "sys_user_role" {
			// The rules that every server keeps in memory name the role.
			if _, err := tx.Exec(ctx, "UPDATE tables_revision SET revision = revision + 1"); err != nil {
				return err
			}
		}
		if s.field.Name == "active" && s.field.Owner().Name == "sys_user" && *s.value == "false" {
			// For good: the person signs in anew if the account becomes active again.
			if err := auth.SignOut(ctx, tx, id); err != nil {
				return err
			}
		}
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
func remove(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person) error {
	who := p.Email
	if err := lock(ctx, tx, t, id, "UPDATE"); err != nil {
		return err
	}
	if err := may(ctx, tx, c, t, id, p, tables.Delete); err != nil {
		return err
	}
	top := t.Chain()[0]
	// The record can belong to a table below t. Once it is locked in all of its
	// tables, nobody can point to it any more.
	var class int
	if err := tx.QueryRow(ctx, "SELECT class FROM "+top.SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
		return err
	}
	for _, own := range c.Tables {
		if own.ID == class {
			b := newBuilder(c, own, access.System)
			var name string
			if err := tx.QueryRow(ctx, "SELECT "+b.title(own, "a")+" FROM "+source(own, "a")+" WHERE a.id = $1::uuid FOR UPDATE", id).Scan(&name); err != nil {
				return err
			}
			detail := map[string]any{"name": name}
			if own.Protected() {
				names, err := linked(ctx, tx, c, own, id)
				if err != nil {
					return err
				}
				detail["names"] = names
			}
			if err := history.Log(ctx, tx, who, history.RecordDeleted, own.Name, id, detail); err != nil {
				return err
			}
		}
	}
	changed := map[*tables.Table]map[string]bool{} // by topmost table: one change for each record
	for _, other := range c.Tables {
		for i := range other.Fields {
			f := &other.Fields[i]
			// Its own table, or one above or below it.
			if f.Type != tables.Reference || c.Table(f.Table).Chain()[0] != top {
				continue
			}
			if f.Joins() {
				if _, err := tx.Exec(ctx, "WITH gone AS (DELETE FROM "+other.SQL()+" WHERE "+f.Column()+" = $1::uuid RETURNING id), "+
					"journal AS (DELETE FROM journal_entries USING gone WHERE record_id = gone.id) DELETE FROM record_history USING gone WHERE record_id = gone.id", id); err != nil {
					return err
				}
				continue
			}
			ids, err := empty(ctx, tx, f, id, who)
			if err != nil {
				return err
			}
			root := other.Chain()[0]
			for _, id := range ids {
				if changed[root] == nil {
					changed[root] = map[string]bool{}
				}
				changed[root][id] = true
			}
		}
	}
	for root, ids := range changed {
		if _, err := tx.Exec(ctx, "UPDATE "+root.SQL()+" SET version = version + 1, updated_by = $2, updated_at = "+later+
			" WHERE id = ANY($1::text[]::uuid[])", slices.Collect(maps.Keys(ids)), who); err != nil {
			return err
		}
	}
	// The tables that extend the topmost one follow by themselves.
	if _, err := tx.Exec(ctx, "DELETE FROM "+top.SQL()+" WHERE id = $1::uuid", id); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "access_rules_role_id_fkey" {
			return httpapi.Fail(http.StatusConflict, "Access rules still name this role. Change them first.")
		}
		return err
	}
	for _, table := range []string{"journal_entries", "record_history"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE record_id = $1::uuid", id); err != nil {
			return err
		}
	}
	return nil
}

// empty empties a field in all records where it points to id, and returns theirs.
func empty(ctx context.Context, tx pgx.Tx, f *tables.Field, id, who string) ([]string, error) {
	// The topmost table first, like every other change.
	rows, err := tx.Query(ctx, "SELECT a.id::text FROM "+source(f.Owner(), "a")+" WHERE "+fieldSQL(f, "a")+" = $1::uuid ORDER BY a.id FOR NO KEY UPDATE OF a", id)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	// remove counts all fields that it empties in a record as one change.
	if _, err := tx.Exec(ctx, "INSERT INTO record_history (record_id, version, field_id, old_value, at, by) SELECT id, version + 1, $2, $3, date_trunc('second', clock_timestamp()), $4 FROM "+
		f.Owner().Chain()[0].SQL()+" WHERE id = ANY($1::text[]::uuid[])", ids, f.ID, id, who); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE "+f.Owner().SQL()+" SET "+f.Column()+" = NULL WHERE "+f.Column()+" = $1::uuid", id)
	return ids, err
}

// writing runs a change, and runs it again if the database ended it because two
// changes waited for each other.
func writing(ctx context.Context, db *pgxpool.Pool, do func(pgx.Tx) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginFunc(ctx, db, do)
		var pg *pgconn.PgError
		if try == 4 || !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
	}
}

// explain says which field the database refused.
func explain(err error, t *tables.Table) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	_, name, _ := strings.Cut(t.SQL(), ".")
	for i := range t.Fields {
		f := &t.Fields[i]
		switch {
		case pg.Code == "23503" && pg.ConstraintName == name+"_"+f.Column()+"_fkey":
			return httpapi.Invalid(map[string]string{f.Name: "There is no such record."})
		case pg.Code == "23505" && pg.ConstraintName == name+"_"+f.Column()+"_key":
			return httpapi.Invalid(map[string]string{f.Name: "Another record has this value."})
		case pg.Code == "23502" && pg.ColumnName == f.Column():
			return httpapi.Invalid(map[string]string{f.Name: "Enter a value."})
		}
	}
	switch pg.Code {
	case "23505":
		return httpapi.Fail(http.StatusConflict, "There is already a record like this.")
	case "22003": // only after rounding up
		return httpapi.Fail(http.StatusBadRequest, "A number has too many digits.")
	}
	return err
}
