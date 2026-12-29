package records

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/tables"
)

// assign gives an active task that nobody has to whom the first assignment rule
// that fits says, and returns the fields that it filled in. If the person has
// just taken it away from someone, it stays that way. Rules for groups and people
// who aren't active any more are skipped.
func (d *derived) assign(isNew bool, given []string) ([]string, error) {
	rules := d.own.AllAssignmentRules()
	if len(rules) == 0 || !isNew && (slices.Contains(given, tables.AssignedGroup) || slices.Contains(given, tables.AssignedPerson)) {
		return nil, nil
	}
	group, person := d.own.Field(tables.AssignedGroup), d.own.Field(tables.AssignedPerson)
	for _, f := range []*tables.Field{group, person} {
		if now, err := d.value(f); err != nil || now != nil && *now != "" {
			return nil, err
		}
	}
	if yes, err := d.fits("active=true"); err != nil || !yes {
		return nil, err
	}
	if open, err := d.unplanned(isNew); err != nil || !open {
		return nil, err
	}
	there, err := d.available(rules)
	if err != nil {
		return nil, err
	}
	rules = slices.DeleteFunc(rules, func(r tables.AssignmentRule) bool { return !there[r.Group] && !there[r.Person] })
	at, err := d.first(rules)
	if err != nil || at < 0 {
		return nil, err
	}
	var filled []string
	for _, one := range []struct {
		field *tables.Field
		id    string
	}{{group, rules[at].Group}, {person, rules[at].Person}} {
		if !there[one.id] {
			continue
		}
		if _, err := d.set(one.field, one.id); err != nil {
			return nil, err
		}
		filled = append(filled, one.field.Name)
	}
	return filled, nil
}

// unplanned says whether the group can still change by itself. That of a change
// is part of its plan, which stays as it is once the change isn't new any more.
func (d *derived) unplanned(isNew bool) (yes bool, err error) {
	if isNew || !slices.ContainsFunc(d.own.Chain(), func(t *tables.Table) bool { return t.Name == "change_request" }) {
		return true, nil
	}
	err = d.tx.QueryRow(d.ctx, "SELECT stage = '-5' FROM records.change_request WHERE id = $1::uuid", d.id).Scan(&yes)
	return yes, err
}

// available has the groups and people of the rules that are there and active.
func (d *derived) available(rules []tables.AssignmentRule) (map[string]bool, error) {
	groups, people := []string{}, []string{}
	for _, r := range rules {
		if r.Group != "" {
			groups = append(groups, r.Group)
		}
		if r.Person != "" {
			people = append(people, r.Person)
		}
	}
	rows, err := d.tx.Query(d.ctx, `SELECT replace(id::text, '-', '') FROM records.sys_user_group WHERE id = ANY($1::text[]::uuid[]) AND active
		UNION ALL SELECT replace(id::text, '-', '') FROM users WHERE id = ANY($2::text[]::uuid[]) AND active`, groups, people)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	there := map[string]bool{}
	for _, id := range ids {
		there[id] = true
	}
	return there, err
}

// first is the place of the first rule that fits, or -1. It is one query for all
// of them, and the database stops at the first.
func (d *derived) first(rules []tables.AssignmentRule) (at int, err error) {
	if len(rules) == 0 {
		return -1, nil
	}
	args := []any{d.id}
	var cases strings.Builder
	for i, r := range rules {
		if r.Condition == "" {
			fmt.Fprintf(&cases, " WHEN TRUE THEN %d", i)
			break
		}
		b := newBuilder(d.c, d.own, access.System)
		b.me, b.strict, b.args = d.p, true, args
		where, err := b.condition1(r.Condition)
		if err != nil {
			return -1, err
		}
		fmt.Fprintf(&cases, " WHEN EXISTS (SELECT%s WHERE a.id = $1::uuid AND (%s)) THEN %d", b.from(), where, i)
		args = b.args
	}
	// The first case is never true. It tells the type of the ID if no rule uses it.
	err = d.tx.QueryRow(d.ctx, "SELECT CASE WHEN $1::uuid IS NULL THEN -1"+cases.String()+" ELSE -1 END", args...).Scan(&at)
	return at, err
}
