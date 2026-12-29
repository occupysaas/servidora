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
	"github.com/occupysaas/servidora/internal/rules"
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

// CheckValue validates a literal value for field f and returns an error message,
// or "" if valid.
func CheckValue(f *tables.Field, raw string) string {
	val, msg := check(f, raw)
	if msg != "" {
		return msg
	}
	if inactive(f, val) {
		return "This choice is no longer offered."
	}
	return ""
}

// insert adds a record and returns its ID.
func (svc *Service) insert(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, ch change, p access.Person) (string, error) {
	if err := fits(t, ch); err != nil {
		return "", err
	}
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
	if err := svc.applySaveRules(ctx, tx, c, t, id, p, true); err != nil {
		return "", err
	}
	// The conditions of a rule are about the record as it would be.
	if yes, err := allowed(ctx, tx, c, t, id, p, tables.Create); err != nil || !yes {
		return "", errors.Join(err, map[bool]error{true: httpapi.Fail(http.StatusForbidden, "You can't create this record.")}[err == nil])
	}
	if t.Protected() {
		if err := logged(ctx, tx, c, t, []string{id}, history.RecordCreated, ch.values(), who); err != nil {
			return "", err
		}
	}
	return id, write(ctx, tx, id, ch.entries, who)
}

func (svc *Service) applySaveRules(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, isNew bool) error {
	if svc == nil || svc.Rules == nil {
		return nil
	}
	all, err := svc.Rules.LoadActiveForChain(ctx, tx, c, t)
	if err != nil || len(all) == 0 {
		return err
	}
	event := rules.WhenUpdate
	if isNew {
		event = rules.WhenCreate
	}

	var active []rules.Rule
	for _, rl := range all {
		if rl.When == rules.WhenBoth || rl.When == event {
			active = append(active, rl)
		}
	}
	if len(active) == 0 {
		return nil
	}

	matches := func(cond string) (bool, error) {
		if cond == "" {
			return true, nil
		}
		q, err := parse(cond)
		if err != nil {
			return false, err
		}
		b := newBuilder(c, t, p)
		b.strict = true
		w, err := b.where(q)
		if err != nil {
			return false, err
		}
		if w == "" {
			return true, nil
		}
		var ok bool
		sql := "SELECT EXISTS (SELECT" + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid AND (" + w + "))"
		if err := tx.QueryRow(ctx, sql, b.args...).Scan(&ok); err != nil {
			return false, err
		}
		return ok, nil
	}

	resolveVal := func(f *tables.Field, raw string) (string, error) {
		switch {
		case raw == tables.DefaultNow && f.Type == tables.DateTime:
			var now time.Time
			if err := tx.QueryRow(ctx, "SELECT date_trunc('second', now())").Scan(&now); err != nil {
				return "", err
			}
			return now.UTC().Format(time.RFC3339), nil
		case raw == tables.DefaultMe && f.Type == tables.Reference && f.Table == "sys_user":
			return p.ID, nil
		default:
			return raw, nil
		}
	}

	isEmpty := func(f *tables.Field) (bool, error) {
		var empty bool
		expr := fieldSQL(f, "a")
		var checkSQL string
		if f.Type == tables.Text || f.Type == tables.Choice {
			checkSQL = "(" + expr + " IS NULL OR " + expr + " = '')"
		} else {
			checkSQL = "(" + expr + " IS NULL)"
		}
		err := tx.QueryRow(ctx, "SELECT "+checkSQL+" FROM "+source(t, "a")+" WHERE a.id = $1::uuid", id).Scan(&empty)
		return empty, err
	}

	// Pass 1: default & set rules in deterministic order.
	for _, rl := range active {
		if rl.Action != rules.ActionDefault && rl.Action != rules.ActionSet {
			continue
		}
		ok, err := matches(rl.Condition)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if rl.Action == rules.ActionDefault {
			empty, err := isEmpty(rl.FieldRef)
			if err != nil {
				return err
			}
			if !empty {
				continue
			}
		}
		val, err := resolveVal(rl.FieldRef, rl.Value)
		if err != nil {
			return err
		}
		s := set{field: rl.FieldRef, value: &val}
		if _, err := tx.Exec(ctx, "UPDATE "+rl.FieldRef.Owner().SQL()+" SET "+rl.FieldRef.Column()+" = "+s.sql("$2")+" WHERE id = $1::uuid", id, val); err != nil {
			return explain(err, rl.FieldRef.Owner())
		}
	}

	// Pass 2: require rules evaluated against the post-default/set record state.
	missing := map[string]string{}
	for _, rl := range active {
		if rl.Action != rules.ActionRequire {
			continue
		}
		ok, err := matches(rl.Condition)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		empty, err := isEmpty(rl.FieldRef)
		if err != nil {
			return err
		}
		if empty {
			missing[rl.FieldRef.Name] = "Enter a value."
		}
	}
	if len(missing) > 0 {
		return httpapi.Invalid(missing)
	}
	return nil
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
func (svc *Service) update(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, ch change, p access.Person) (fields []string, err error) {
	who := p.Email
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
	different := make([]bool, len(compare))
	var old, now []*string // the values as text, for the history
	if len(compare) > 0 {
		err := tx.QueryRow(ctx, "SELECT ARRAY["+strings.Join(compare, ", ")+"], ARRAY["+strings.Join(before, ", ")+"], ARRAY["+strings.Join(after, ", ")+
			"] FROM "+source(t, "a")+" WHERE a.id = $1::uuid", args...).Scan(&different, &old, &now)
		if err != nil {
			return nil, explain(err, t)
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
	for i, s := range ch.sets {
		if different[i] {
			if err := remember(ctx, tx, id, version, s.field, old[i], now[i], who); err != nil {
				return nil, err
			}
		}
	}
	if len(changed.sets) > 0 && t.Protected() {
		if err := logged(ctx, tx, c, t, []string{id}, history.RecordChanged, changed.values(), who); err != nil {
			return nil, err
		}
	}
	if err := svc.applySaveRules(ctx, tx, c, t, id, p, false); err != nil {
		return nil, err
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
	who := p.Email
	if err := lock(ctx, tx, t, id, "UPDATE"); err != nil {
		return err
	}
	if err := may(ctx, tx, c, t, id, p, tables.Delete); err != nil {
		return err
	}
	return erase(ctx, tx, c, t, []string{id}, who)
}

// erase deletes records of t, or of tables above and below it, with everything
// that belongs to them. It doesn't check whether the person may.
func erase(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, ids []string, who string) error {
	top := t.Chain()[0]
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
	changed := map[*tables.Table]map[string]bool{} // by topmost table: one change for each record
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
					if err := erase(ctx, tx, c, other, links, who); err != nil {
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
					changed[root] = map[string]bool{}
				}
				changed[root][id] = true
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
	for _, table := range []string{"journal_entries", "record_history"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE record_id = ANY($1::text[]::uuid[])", ids); err != nil {
			return err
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
