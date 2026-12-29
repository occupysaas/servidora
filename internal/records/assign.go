package records

import (
	"slices"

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
	for _, r := range rules {
		if yes, err := d.fits(r.Condition); err != nil {
			return nil, err
		} else if !yes {
			continue
		}
		var groupThere, personThere bool
		if err := d.tx.QueryRow(d.ctx, `SELECT EXISTS (SELECT FROM records.sys_user_group WHERE id = nullif($1::text, '')::uuid AND active),
			EXISTS (SELECT FROM users WHERE id = nullif($2::text, '')::uuid AND active)`, r.Group, r.Person).Scan(&groupThere, &personThere); err != nil {
			return nil, err
		}
		var filled []string
		for _, one := range []struct {
			field *tables.Field
			value string
			there bool
		}{{group, r.Group, groupThere}, {person, r.Person, personThere}} {
			if !one.there {
				continue
			}
			if _, err := d.set(one.field, one.value); err != nil {
				return nil, err
			}
			filled = append(filled, one.field.Name)
		}
		if len(filled) > 0 {
			return filled, nil
		}
	}
	return nil, nil
}
