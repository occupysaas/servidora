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
	entries []set    // for journals
	given   []string // fields of a new record for which the request has a value
	// awaited are fields that need a value and get one from a save rule.
	awaited map[string]string
	// own is a step that Servidora takes by itself. Save rules are for people and
	// programs, and would get in the way of what the step belongs to.
	own bool
	// id is the one that a new record gets. Without it, it gets the next one.
	id string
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
	wrong, forbidden, awaited := map[string]string{}, map[string]string{}, map[string]string{}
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
		if isNew && s == "" && !p.Field(f, tables.Write) {
			ok = false // leaving a field empty is a choice too, and not theirs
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
			case f.Mandatory && t.Fills(f.Name, isNew):
				awaited[f.Name] = "Enter a value."
				if !isNew {
					ch.sets = append(ch.sets, set{f, nil})
				}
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
		if isNew && ok {
			ch.given = append(ch.given, f.Name)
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
	ch.awaited = awaited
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
		target := c.Table(s.field.Table)
		if id, _ := recordID(*s.value); id == me && target.Chain()[0].Name == "sys_user" {
			continue // everyone knows themselves
		}
		yes, err := allowed(ctx, tx, c, target, *s.value, p, tables.Read)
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

// fits checks choices once it is known to which table the record belongs. A
// table can have others than the one that it extends.
func fits(t *tables.Table, ch change) error {
	wrong := map[string]string{}
	for _, s := range ch.sets {
		if s.value == nil || s.field.Type != tables.Choice {
			continue
		}
		if f := t.Field(s.field.Name); !hasChoice(f, *s.value) {
			wrong[f.Name] = "This isn't one of the choices."
		} else if s.field.Varies() && inactive(f, *s.value) {
			wrong[f.Name] = "This choice is no longer offered."
		}
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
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

// CheckValue returns a value for a field the way it is stored, or says what is
// wrong with it.
func CheckValue(f *tables.Field, value string) (stored, wrong string) {
	stored, wrong = check(f, value)
	if wrong == "" && inactive(f, stored) {
		wrong = "This choice is no longer offered."
	}
	return stored, wrong
}

// insert adds a record. It returns its ID and the fields that have a value.
func insert(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, ch change, p access.Person) (id string, fields []string, err error) {
	if err := fits(t, ch); err != nil {
		return "", nil, err
	}
	if ch.own && len(ch.awaited) > 0 {
		return "", nil, httpapi.Invalid(ch.awaited)
	}
	if err := reachable(ctx, tx, c, ch, p); err != nil {
		return "", nil, err
	}
	who := p.Email
	for i, level := range t.Chain() {
		columns := []string{"class", "created_at", "updated_at", "created_by", "updated_by"}
		values := []string{"$1", "date_trunc('second', now())", "date_trunc('second', now())", "$2", "$2"}
		args := []any{t.ID, who}
		if i > 0 {
			columns, values, args = []string{"id"}, []string{"$1::uuid"}, []any{id}
		} else if ch.id != "" {
			columns, values, args = append(columns, "id"), append(values, "$3::uuid"), append(args, ch.id)
		}
		for _, s := range ch.of(level) {
			args = append(args, s.value)
			columns = append(columns, s.field.Column())
			values = append(values, s.sql(fmt.Sprintf("$%d", len(args))))
		}
		err := tx.QueryRow(ctx, "INSERT INTO "+level.SQL()+" ("+strings.Join(columns, ", ")+") VALUES ("+
			strings.Join(values, ", ")+") RETURNING replace(id::text, '-', '')", args...).Scan(&id)
		if err != nil {
			return "", nil, explain(err, level)
		}
	}
	for _, s := range ch.sets {
		if s.value != nil {
			fields = append(fields, s.field.Name)
		}
	}
	if !ch.own {
		more, err := derive(ctx, tx, c, t, id, true, fields, ch.given, p)
		if err != nil {
			return "", nil, err
		}
		for _, d := range more {
			if !slices.Contains(fields, d.field.Name) {
				fields = append(fields, d.field.Name)
			}
		}
	}
	// The conditions of a rule are about the record as it would be.
	if yes, err := allowed(ctx, tx, c, t, id, p, tables.Create); err != nil || !yes {
		return "", nil, errors.Join(err, map[bool]error{true: httpapi.Fail(http.StatusForbidden, "You can't create this record.")}[err == nil])
	}
	if t.Protected() {
		if err := logged(ctx, tx, c, t, []string{id}, history.RecordCreated, ch.values(), who); err != nil {
			return "", nil, err
		}
	}
	return id, fields, write(ctx, tx, id, ch.entries, who)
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
// with the same person and time of its last change. It returns the fields that
// were.
func update(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, ch change, p access.Person) (fields []string, err error) {
	who := p.Email
	if ch.own && len(ch.awaited) > 0 {
		return nil, httpapi.Invalid(ch.awaited)
	}
	if err := lock(ctx, tx, t, id, "NO KEY UPDATE"); err != nil {
		return nil, err
	}
	// Only now, because someone else may have changed the record until then.
	if err := may(ctx, tx, c, t, id, p, tables.Write); err != nil {
		return nil, err
	}
	args, compare := []any{id}, []string{}
	var before, after []string
	for _, s := range ch.sets {
		args = append(args, s.value)
		before = append(before, column{sql: fieldSQL(s.field, "a"), kind: s.field.Type}.value()+"::text")
		after = append(after, column{sql: s.sql(fmt.Sprintf("$%d", len(args))), kind: s.field.Type}.value()+"::text")
		compare = append(compare, fieldSQL(s.field, "a")+" IS DISTINCT FROM "+s.sql(fmt.Sprintf("$%d", len(args))))
	}
	unlike := make([]bool, len(compare))
	var old, now []*string // the values as text, for the history
	if len(compare) > 0 {
		err := tx.QueryRow(ctx, "SELECT ARRAY["+strings.Join(compare, ", ")+"], ARRAY["+strings.Join(before, ", ")+"], ARRAY["+strings.Join(after, ", ")+
			"] FROM "+source(t, "a")+" WHERE a.id = $1::uuid", args...).Scan(&unlike, &old, &now)
		if err != nil {
			return nil, explain(err, t)
		}
	}
	var changed change
	for i, s := range ch.sets {
		// If the person can't read the field, a record that stays as it is would
		// tell them that they guessed its value.
		if !unlike[i] && p.Field(s.field, tables.Read) {
			continue
		}
		if !p.Field(s.field, tables.Write) {
			return nil, forbid(map[string]string{s.field.Name: cantChange})
		}
		if s.value != nil && inactive(s.field, *s.value) {
			return nil, httpapi.Invalid(map[string]string{s.field.Name: "This choice is no longer offered."})
		}
		changed.sets, fields = append(changed.sets, s), append(fields, s.field.Name)
	}
	if len(changed.sets) == 0 && len(ch.entries) == 0 {
		return nil, nil
	}
	own := t
	if slices.ContainsFunc(changed.sets, func(s set) bool { return s.field.Varies() }) {
		var class int
		if err := tx.QueryRow(ctx, "SELECT class FROM "+t.Chain()[0].SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
			return nil, err
		}
		if own = c.OfID(class); own == nil {
			return nil, fmt.Errorf("no table has the number %d", class)
		}
	}
	if err := fits(own, changed); err != nil {
		return nil, err
	}
	if err := reachable(ctx, tx, c, changed, p); err != nil {
		return nil, err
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
		if i == 0 {
			err = tx.QueryRow(ctx, sql+" RETURNING version", args...).Scan(&version)
		} else {
			_, err = tx.Exec(ctx, sql, args...)
		}
		if err != nil {
			return nil, explain(err, level)
		}
	}
	// Save rules can change what the person sent, so only what comes out counts.
	var results []different
	for i, s := range ch.sets {
		if unlike[i] {
			results = append(results, different{s.field, old[i], now[i]})
		}
	}
	if !ch.own {
		more, err := derive(ctx, tx, c, t, id, false, fields, fields, p)
		if err != nil {
			return nil, err
		}
		for _, d := range more {
			if at := slices.IndexFunc(results, func(r different) bool { return r.field.ID == d.field.ID }); at >= 0 {
				results[at].now = d.now
			} else {
				results = append(results, d)
				fields = append(fields, d.field.Name)
			}
		}
	}
	for _, r := range results {
		if same(r.old, r.now) {
			fields = slices.DeleteFunc(fields, func(name string) bool { return name == r.field.Name })
		} else if err := remember(ctx, tx, id, version, r.field, r.old, r.now, who); err != nil {
			return nil, err
		}
	}
	if len(changed.sets) > 0 && t.Protected() {
		if err := logged(ctx, tx, c, t, []string{id}, history.RecordChanged, changed.values(), who); err != nil {
			return nil, err
		}
	}
	for _, s := range changed.sets {
		if s.field.Name == "name" && s.field.Owner().Name == "sys_user_role" {
			// The rules that every server keeps in memory name the role.
			if _, err := tx.Exec(ctx, "UPDATE tables_revision SET revision = revision + 1"); err != nil {
				return nil, err
			}
		}
		if s.field.Name == "active" && s.field.Owner().Name == "sys_user" && *s.value == "false" {
			// For good: the person signs in anew if the account becomes active again.
			if err := auth.SignOut(ctx, tx, id); err != nil {
				return nil, err
			}
		}
	}
	return fields, write(ctx, tx, id, ch.entries, who)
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
	if err := lock(ctx, tx, t, id, "UPDATE"); err != nil {
		return err
	}
	if err := may(ctx, tx, c, t, id, p, tables.Delete); err != nil {
		return err
	}
	return erase(ctx, tx, c, t, []string{id}, p)
}

// erase deletes records of t, or of tables above and below it, with everything
// that belongs to them. It doesn't check whether the person may.
func erase(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, ids []string, p access.Person) error {
	who, top := p.Email, t.Chain()[0]
	for _, own := range c.Tables {
		if own.Chain()[0] != top {
			continue
		}
		// Once a record is locked in all of its tables, nobody can point to it any more.
		if _, err := tx.Exec(ctx, "SELECT FROM "+source(own, "a")+" WHERE a.id = ANY($1::text[]::uuid[]) AND a.class = $2 ORDER BY a.id FOR UPDATE", ids, own.ID); err != nil {
			return err
		}
	}
	if err := logged(ctx, tx, c, t, ids, history.RecordDeleted, nil, who); err != nil {
		return err
	}
	if c.Gone != nil {
		if err := c.Gone(ctx, tx, ids); err != nil {
			return err
		}
	}
	changed := map[*tables.Table]map[string][]string{} // the fields by topmost table and record: one change for each record
	for _, other := range c.Tables {
		for i := range other.Fields {
			f := &other.Fields[i]
			// Its own table, or one above or below it.
			if f.Type != tables.Reference || c.Table(f.Table).Chain()[0] != top {
				continue
			}
			if f.Joins() {
				// Nothing is left of these without the record.
				rows, err := tx.Query(ctx, "SELECT id::text FROM "+other.SQL()+" WHERE "+f.Column()+" = ANY($1::text[]::uuid[]) ORDER BY id FOR UPDATE", ids)
				if err != nil {
					return err
				}
				links, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					return err
				}
				if len(links) > 0 {
					if err := erase(ctx, tx, c, other, links, p); err != nil {
						return err
					}
				}
				continue
			}
			emptied, err := empty(ctx, tx, c, f, ids, who)
			if err != nil {
				return err
			}
			root := other.Chain()[0]
			for _, id := range emptied {
				if changed[root] == nil {
					changed[root] = map[string][]string{}
				}
				changed[root][id] = append(changed[root][id], f.Name)
			}
		}
	}
	for root, records := range changed {
		if _, err := tx.Exec(ctx, "UPDATE "+root.SQL()+" SET version = version + 1, updated_by = $2, updated_at = "+later+
			" WHERE id = ANY($1::text[]::uuid[])", slices.Collect(maps.Keys(records)), who); err != nil {
			return err
		}
	}
	// The tables that extend the topmost one follow by themselves.
	if _, err := tx.Exec(ctx, "DELETE FROM "+top.SQL()+" WHERE id = ANY($1::text[]::uuid[])", ids); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "access_rules_role_id_fkey" {
			return httpapi.Fail(http.StatusConflict, "Access rules still name this role. Change them first.")
		}
		return err
	}
	// An imported record of another table can have the same ID.
	var classes []int
	for _, other := range c.Tables {
		if other.Chain()[0] == top {
			classes = append(classes, other.ID)
		}
	}
	for _, table := range []string{"record_attachments", "email_watermarks"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE record_id = ANY($1::text[]::uuid[]) AND table_id = ANY($2)", ids, classes); err != nil {
			return err
		}
	}
	for _, table := range []string{"journal_entries", "record_history"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE record_id = ANY($1::text[]::uuid[])", ids); err != nil {
			return err
		}
	}
	// Losing what they pointed to is a change like any other.
	for root, records := range changed {
		for _, id := range slices.Sorted(maps.Keys(records)) {
			if err := after(ctx, tx, c, root, id, records[id], false, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// empty empties a field in all records where it points to one of ids, and
// returns theirs.
func empty(ctx context.Context, tx pgx.Tx, c *tables.Catalog, f *tables.Field, ids []string, who string) ([]string, error) {
	// The topmost table first, like every other change.
	where := " FROM " + source(f.Owner(), "a") + " WHERE " + fieldSQL(f, "a") + " = ANY($1::text[]::uuid[])"
	rows, err := tx.Query(ctx, "SELECT a.id::text"+where+" ORDER BY a.id FOR NO KEY UPDATE OF a", ids)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(found) == 0 {
		return nil, err
	}
	if f.Owner().Name == "sc_cat_item" && f.Name == "role" {
		// Without the role, everyone could ask for them.
		return nil, httpapi.Fail(http.StatusConflict, "Catalog items are only for this role. Change them first.")
	}
	// erase counts all fields that it empties in a record as one change.
	if _, err := tx.Exec(ctx, "INSERT INTO record_history (record_id, version, field_id, old_value, at, by) SELECT a.id, a.version + 1, $2, replace("+
		fieldSQL(f, "a")+"::text, '-', ''), date_trunc('second', clock_timestamp()), $3"+where, ids, f.ID, who); err != nil {
		return nil, err
	}
	if f.Owner().Protected() {
		if err := logged(ctx, tx, c, f.Owner(), found, history.RecordChanged, map[string]any{f.Name: nil}, who); err != nil {
			return nil, err
		}
	}
	_, err = tx.Exec(ctx, "UPDATE "+f.Owner().SQL()+" SET "+f.Column()+" = NULL WHERE "+f.Column()+" = ANY($1::text[]::uuid[])", ids)
	return found, err
}

// writing runs a change, and runs it again if the database ended it because two
// changes waited for each other.
func writing(ctx context.Context, db *pgxpool.Pool, do func(pgx.Tx) error) error {
	for try := 1; ; try++ {
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			w := &work{Tx: tx}
			if err := do(w); err != nil {
				return err
			}
			return Follow(ctx, w)
		})
		var pg *pgconn.PgError
		if try == 4 || !errors.As(err, &pg) || pg.Code != "40P01" && pg.Code != "40001" {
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
	case "23514":
		return httpapi.Fail(http.StatusBadRequest, "These values don't go together.")
	case "22003": // only after rounding up
		return httpapi.Fail(http.StatusBadRequest, "A number has too many digits.")
	}
	return err
}
