// Package access decides what a person may do with records. Everything that
// reads or changes records for someone asks it: the API, lists, search, reports
// and email.
package access

import (
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/tables"
)

// Person is someone with their roles and groups at this moment.
type Person struct {
	auth.User
	Groups []string // IDs
	roles  map[string]bool
	system bool
}

// System is Servidora itself, which may do everything.
var System = Person{system: true}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Load finds out which roles and groups a person has. A role can come from a group.
func Load(ctx context.Context, db *pgxpool.Pool, u auth.User) (Person, error) {
	return loadFrom(ctx, db, u)
}

// LoadTx is Load inside an existing transaction.
func LoadTx(ctx context.Context, tx pgx.Tx, u auth.User) (Person, error) {
	return loadFrom(ctx, tx, u)
}

func loadFrom(ctx context.Context, q querier, u auth.User) (Person, error) {
	p := Person{User: u, roles: map[string]bool{}}
	rows, err := q.Query(ctx, `SELECT replace(group_id::text, '-', ''), false FROM records.sys_user_grmember m
			JOIN records.sys_user_group g ON g.id = m.group_id AND g.active WHERE user_id = $1::uuid
		UNION SELECT replace(role_id::text, '-', ''), true FROM records.sys_user_has_role WHERE user_id = $1::uuid
		UNION SELECT replace(r.role_id::text, '-', ''), true FROM records.sys_group_has_role r
			JOIN records.sys_user_grmember m ON m.group_id = r.group_id
			JOIN records.sys_user_group g ON g.id = m.group_id AND g.active WHERE m.user_id = $1::uuid`, u.ID)
	if err != nil {
		return p, err
	}
	var id string
	var role bool
	_, err = pgx.ForEachRow(rows, []any{&id, &role}, func() error {
		if role {
			p.roles[id] = true
		} else {
			p.Groups = append(p.Groups, id)
		}
		return nil
	})
	return p, err
}

// Unlimited is the same person without any limits. Use it for what follows from
// a change that the person may make, so that the history still names them.
func (p Person) Unlimited() Person {
	p.system = true
	return p
}

// Everything says whether no rule limits the person.
func (p Person) Everything() bool { return p.system || p.Administrator }

func (p Person) has(r tables.Rule) bool { return r.RoleID == "" || p.roles[r.RoleID] }

// Roles are the IDs of the roles that the person has, also through a group.
func (p Person) Roles() []string { return slices.Collect(maps.Keys(p.roles)) }

// Records says which records of exactly the table t the person may read, create,
// write or delete: all, or those that fit any of the conditions. The conditions
// are about fields of the table from.
//
// The rules are those of t, or else of the nearest table above it that has any
// for this action. Without a rule that fits, it is none.
func (p Person) Records(t *tables.Table, action string) (all bool, conditions []string, from *tables.Table) {
	if p.Everything() {
		return true, nil, t
	}
	if action != tables.Read && t.Protected() {
		return false, nil, t
	}
	chain := t.Chain()
	for i := len(chain) - 1; i >= 0; i-- {
		found := false
		for _, r := range chain[i].Rules {
			if r.Action != action || r.Field != "" {
				continue
			}
			found = true
			if !p.has(r) {
				continue
			}
			if r.Condition == "" {
				return true, nil, chain[i]
			}
			conditions = append(conditions, r.Condition)
		}
		if found {
			return false, conditions, chain[i]
		}
	}
	return false, nil, t
}

// Field says whether the person may read or write a field of the records that
// they may read or write.
func (p Person) Field(f *tables.Field, action string) bool {
	if p.Everything() {
		return true
	}
	free := true
	for _, r := range f.Owner().Rules {
		if r.Field == f.Name && r.Action == action {
			if p.has(r) {
				return true
			}
			free = false
		}
	}
	return free
}
