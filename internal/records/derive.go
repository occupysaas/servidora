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
}

// derive does what the save rules of a record's table say, after someone saved
// it, and returns the names of the fields that it changed. The person needn't
// be allowed to change or read them: administrators made the rules.
func derive(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, version int, isNew bool, p access.Person) ([]string, error) {
	top := t.Chain()[0]
	if !slices.ContainsFunc(c.Tables, func(o *tables.Table) bool { return len(o.SaveRules) > 0 && o.Chain()[0] == top }) {
		return nil, nil
	}
	var class int
	if err := tx.QueryRow(ctx, "SELECT class FROM "+top.SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
		return nil, err
	}
	d := &derived{ctx: ctx, tx: tx, c: c, own: c.OfID(class), id: id, p: p, was: map[*tables.Field]*string{}}
	if d.own == nil {
		return nil, fmt.Errorf("no table has the number %d", class)
	}
	rules := d.own.AllSaveRules(isNew)
	for _, r := range rules {
		if r.Action == tables.ActionRequire {
			continue
		}
		if err := d.fill(r); err != nil {
			return nil, err
		}
	}
	// Only now, because a rule can also fill in what another one needs.
	missing := map[string]string{}
	for _, r := range rules {
		if r.Action != tables.ActionRequire {
			continue
		}
		if yes, err := d.fits(r.Condition); err != nil {
			return nil, err
		} else if !yes {
			continue
		}
		if value, err := d.value(d.own.Field(r.Field)); err != nil {
			return nil, err
		} else if value == nil || *value == "" {
			missing[r.Field] = "Enter a value."
		}
	}
	if len(missing) > 0 {
		return nil, httpapi.Invalid(missing)
	}
	var changed []string
	for _, f := range slices.SortedFunc(maps.Keys(d.was), func(a, b *tables.Field) int { return a.ID - b.ID }) {
		now, err := d.value(f)
		if err != nil {
			return nil, err
		}
		if old := d.was[f]; old == now || old != nil && now != nil && *old == *now {
			continue
		}
		changed = append(changed, f.Name)
		if !isNew {
			if err := remember(ctx, tx, id, version, f, d.was[f], now, p.Email); err != nil {
				return nil, err
			}
		}
	}
	return changed, nil
}

func (d *derived) fill(r tables.SaveRule) error {
	f, value := d.own.Field(r.Field), r.Value
	if f.Type == tables.Choice && value != "" && !hasChoice(f, value) {
		return nil // the table has other choices than the one with the rule
	}
	if yes, err := d.fits(r.Condition); err != nil || !yes {
		return err
	}
	if r.Action == tables.ActionDefault {
		if now, err := d.value(f); err != nil || now != nil && *now != "" {
			return err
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

// set gives a field a value, or empties it.
func (d *derived) set(f *tables.Field, value string) error {
	if _, ok := d.was[f]; !ok {
		old, err := d.value(f)
		if err != nil {
			return err
		}
		d.was[f] = old
	}
	s := set{field: f}
	if value != "" {
		s.value = &value
	}
	_, err := d.tx.Exec(d.ctx, "UPDATE "+f.Owner().SQL()+" SET "+f.Column()+" = "+s.sql("$2")+" WHERE id = $1::uuid", d.id, s.value)
	return explain(err, f.Owner())
}

// value is what a field has now, as text for the history.
func (d *derived) value(f *tables.Field) (value *string, err error) {
	err = d.tx.QueryRow(d.ctx, "SELECT "+column{sql: fieldSQL(f, "a"), kind: f.Type}.value()+"::text FROM "+source(d.own, "a")+" WHERE a.id = $1::uuid", d.id).Scan(&value)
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
