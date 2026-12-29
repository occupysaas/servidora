package records

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// derived is a record while Servidora fills in fields by itself.
type derived struct {
	ctx context.Context
	tx  pgx.Tx
	c   *tables.Catalog
	own *tables.Table // the record's own table, also if it was saved through one above
	id  string
	p   access.Person
	was map[*tables.Field]*string // what was there before
	now map[*tables.Field]*string // what is there, as far as it is known
}

// different is a field that Servidora changed by itself.
type different struct {
	field    *tables.Field
	old, now *string
}

// derive does what the save rules of a record's table say, after someone saved
// it, and returns what is different then. The person needn't be allowed to
// change or read those fields: administrators made the rules.
func derive(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, isNew bool, p access.Person) ([]different, error) {
	top := t.Chain()[0]
	if !slices.ContainsFunc(c.Tables, func(o *tables.Table) bool { return len(o.SaveRules) > 0 && o.Chain()[0] == top }) {
		return nil, nil
	}
	var class int
	if err := tx.QueryRow(ctx, "SELECT class FROM "+top.SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
		return nil, err
	}
	d := &derived{ctx: ctx, tx: tx, c: c, own: c.OfID(class), id: id, p: p, was: map[*tables.Field]*string{}, now: map[*tables.Field]*string{}}
	if d.own == nil {
		return nil, fmt.Errorf("no table has the number %d", class)
	}
	rules := d.own.AllSaveRules(isNew)
	for _, r := range rules {
		if r.Action != tables.ActionRequire {
			if _, err := d.fill(r); err != nil {
				return nil, err
			}
		}
	}
	// Only now, because a rule can also fill in what another one needs.
	missing := map[string]string{}
	for _, r := range rules {
		f := d.own.Field(r.Field)
		if r.Action == tables.ActionRequire {
			if yes, err := d.fits(r.Condition); err != nil {
				return nil, err
			} else if !yes {
				continue
			}
		} else if !f.Mandatory {
			continue
		}
		if value, err := d.value(f); err != nil {
			return nil, err
		} else if value == nil || *value == "" {
			missing[r.Field] = "Enter a value."
		}
	}
	if len(missing) > 0 {
		return nil, httpapi.Invalid(missing)
	}
	var all []different
	for _, f := range slices.SortedFunc(maps.Keys(d.was), func(a, b *tables.Field) int { return a.ID - b.ID }) {
		now, err := d.value(f)
		if err != nil {
			return nil, err
		}
		if !same(d.was[f], now) {
			all = append(all, different{f, d.was[f], now})
		}
	}
	return all, nil
}

func same(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

// fill carries out a rule that gives a field a value, and says whether that was
// another one.
func (d *derived) fill(r tables.SaveRule) (bool, error) {
	f, value := d.own.Field(r.Field), r.Value
	if f.Type == tables.Choice && value != "" && (!hasChoice(f, value) || inactive(f, value)) {
		return false, nil // the table has other choices than the one with the rule, or no longer offers it
	}
	if yes, err := d.fits(r.Condition); err != nil || !yes {
		return false, err
	}
	if r.Action == tables.ActionDefault {
		if now, err := d.value(f); err != nil || now != nil && *now != "" {
			return false, err
		}
	}
	switch {
	case value == tables.DefaultNow && f.Type == tables.DateTime:
		value = time.Now().UTC().Format(time.RFC3339)
	case value == tables.DefaultMe && f.Type == tables.Reference:
		value = d.p.ID
	}
	return d.set(f, value)
}

// set gives a field a value, or empties it, and says whether it was different.
func (d *derived) set(f *tables.Field, value string) (bool, error) {
	old, err := d.value(f)
	if err != nil {
		return false, err
	}
	s := set{field: f}
	if value != "" {
		s.value = &value
	}
	if _, err := d.tx.Exec(d.ctx, "UPDATE "+f.Owner().SQL()+" SET "+f.Column()+" = "+s.sql("$2")+" WHERE id = $1::uuid", d.id, s.value); err != nil {
		return false, explain(err, f.Owner())
	}
	delete(d.now, f)
	now, err := d.value(f)
	if err != nil || same(old, now) {
		return false, err
	}
	if _, ok := d.was[f]; !ok {
		d.was[f] = old
	}
	return true, nil
}

// value is what a field has now, as text for the history.
func (d *derived) value(f *tables.Field) (*string, error) {
	if value, ok := d.now[f]; ok {
		return value, nil
	}
	var value *string
	err := d.tx.QueryRow(d.ctx, "SELECT "+column{sql: fieldSQL(f, "a"), kind: f.Type}.value()+"::text FROM "+source(d.own, "a")+" WHERE a.id = $1::uuid", d.id).Scan(&value)
	if err == nil {
		d.now[f] = value
	}
	return value, err
}

func (d *derived) fits(condition string) (yes bool, err error) {
	if condition == "" {
		return true, nil
	}
	b := newBuilder(d.c, d.own, access.System)
	b.me, b.strict = d.p, true
	where, err := b.condition1(condition)
	if err != nil {
		return false, err
	}
	sql := "SELECT EXISTS (SELECT" + b.from() + " WHERE a.id = " + b.arg(d.id) + "::uuid AND (" + where + "))"
	err = d.tx.QueryRow(d.ctx, sql, b.args...).Scan(&yes)
	return yes, err
}
