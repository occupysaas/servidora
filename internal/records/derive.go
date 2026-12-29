package records

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// maxRounds is how often lookups and rules can set each other off. More only
// happens if rules contradict each other.
const maxRounds = 10

// derived is a record while Servidora fills in fields by itself.
type derived struct {
	ctx context.Context
	tx  pgx.Tx
	c   *tables.Catalog
	own *tables.Table // the record's own table, also if it was saved through one above
	id  string
	p   access.Person
	at  time.Time                 // the same for all rules
	was map[*tables.Field]*string // what was there before
	now map[*tables.Field]*string // what is there, as far as it is known
}

// different is a field that Servidora changed by itself.
type different struct {
	field    *tables.Field
	old, now *string
}

// derive does what the lookups and save rules of a record's table say, after
// someone saved it, and returns what is different then. The person needn't be
// allowed to change or read those fields: administrators made the rules. changed
// are the fields that got a value, and given are those of them that the person
// chose, which lookups leave alone.
func derive(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, isNew bool, changed, given []string, p access.Person) ([]different, error) {
	top := t.Chain()[0]
	if !slices.ContainsFunc(c.Tables, func(o *tables.Table) bool {
		return len(o.SaveRules)+len(o.Lookups)+len(o.AssignmentRules) > 0 && o.Chain()[0] == top
	}) {
		return nil, nil
	}
	var class int
	if err := tx.QueryRow(ctx, "SELECT class FROM "+top.SQL()+" WHERE id = $1::uuid", id).Scan(&class); err != nil {
		return nil, err
	}
	d := &derived{ctx: ctx, tx: tx, c: c, own: c.OfID(class), id: id, p: p, at: time.Now(), was: map[*tables.Field]*string{}, now: map[*tables.Field]*string{}}
	if d.own == nil {
		return nil, fmt.Errorf("no table has the number %d", class)
	}
	var err error
	rules, lookups := d.own.AllSaveRules(isNew), d.own.AllLookups()
	done, chosen, assigned := map[string]bool{}, given, false
	if isNew {
		// What the person chose counts more than the defaults.
		if err := d.look(lookups, given, given, done); err != nil {
			return nil, err
		}
	}
	for round := 0; round == 0 || len(changed) > 0; round++ {
		if round == maxRounds {
			slog.Warn("save rules contradict each other", "table", d.own.Name)
			break
		}
		if err := d.look(lookups, changed, given, done); err != nil {
			return nil, err
		}
		before := maps.Clone(d.now)
		for _, r := range rules {
			if r.Action == tables.ActionRequire {
				continue
			}
			f := d.own.Field(r.Field)
			old, err := d.value(f)
			if err != nil {
				return nil, err
			}
			if _, ok := before[f]; !ok {
				before[f] = old
			}
			if err := d.fill(r); err != nil {
				return nil, err
			}
		}
		changed = nil
		for f, old := range before {
			if now, err := d.value(f); err != nil {
				return nil, err
			} else if !same(old, now) {
				changed = append(changed, f.Name)
			}
		}
		// Who gets it depends on what the rest came out as.
		if len(changed) == 0 && !assigned {
			assigned = true
			if changed, err = d.assign(isNew, chosen); err != nil {
				return nil, err
			}
			round = 0 // what follows from the group has as many rounds again
		}
		// A rule comes after the person, also where fields have to fit together.
		for _, l := range lookups {
			if l.Firm {
				given = slices.DeleteFunc(slices.Clone(given), func(name string) bool { _, ok := l.Match[name]; return ok })
			}
		}
		done = map[string]bool{}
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

// look goes through the lookups in their order. A field that one of them
// changed can set off later ones. The first that fits decides about a field, and
// done has those for which one did.
func (d *derived) look(lookups []tables.Lookup, changed, given []string, done map[string]bool) error {
	touched := map[string]bool{}
	for _, name := range changed {
		touched[name] = true
	}
	for _, l := range lookups {
		f := d.own.Field(l.Target)
		if f == nil || done[l.Target] || !l.Firm && slices.Contains(given, l.Target) || f.Type == tables.Choice && (!hasChoice(f, l.Value) || inactive(f, l.Value)) {
			continue
		}
		if !slices.ContainsFunc(slices.Collect(maps.Keys(l.Match)), func(name string) bool { return touched[name] }) {
			continue
		}
		fits := true
		for name, want := range l.Match {
			by := d.own.Field(name)
			if by == nil {
				fits = false
				break
			}
			value, err := d.value(by)
			if err != nil {
				return err
			}
			fits = fits && value != nil && *value == want
		}
		if !fits {
			continue
		}
		done[l.Target] = true
		if different, err := d.set(f, l.Value); err != nil {
			return err
		} else if different {
			touched[l.Target] = true
		}
	}
	return nil
}

// fill carries out a rule that gives a field a value.
func (d *derived) fill(r tables.SaveRule) error {
	f, value := d.own.Field(r.Field), r.Value
	if f.Type == tables.Choice && value != "" && (!hasChoice(f, value) || inactive(f, value)) {
		return nil // the table has other choices than the one with the rule, or no longer offers it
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
		value = d.at.UTC().Format(time.RFC3339)
	case value == tables.DefaultMe && f.Type == tables.Reference:
		value = d.p.ID
	}
	_, err := d.set(f, value)
	return err
}

// set gives a field a value, or empties it, and says whether it was different.
func (d *derived) set(f *tables.Field, value string) (bool, error) {
	old, err := d.value(f)
	if err != nil {
		return false, err
	}
	if old == nil && value == "" || old != nil && *old == value {
		return false, nil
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
	// The other fields that lookups need come along, so that it is one query.
	fields := []*tables.Field{f}
	for _, l := range d.own.AllLookups() {
		for name := range l.Match {
			if other := d.own.Field(name); other != nil && !slices.Contains(fields, other) {
				if _, ok := d.now[other]; !ok {
					fields = append(fields, other)
				}
			}
		}
	}
	columns := make([]string, len(fields))
	for i, f := range fields {
		columns[i] = column{sql: fieldSQL(f, "a"), kind: f.Type}.value() + "::text"
	}
	var values []*string
	if err := d.tx.QueryRow(d.ctx, "SELECT ARRAY["+strings.Join(columns, ", ")+"] FROM "+source(d.own, "a")+" WHERE a.id = $1::uuid", d.id).Scan(&values); err != nil {
		return nil, err
	}
	for i, f := range fields {
		d.now[f] = values[i]
	}
	return values[0], nil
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
