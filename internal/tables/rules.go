package tables

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// What a rule can allow.
const (
	Read   = "read"
	Create = "create"
	Write  = "write"
	Delete = "delete"
)

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

const (
	maxRules     = 200 // for each table
	maxCondition = 2000
)

// Rule allows something that is otherwise only for administrators.
type Rule struct {
	Action string `json:"action"`
	// Field makes the rule one about that field. As soon as a field has a rule
	// for reading or writing, only who has such a rule can do it.
	Field string `json:"field,omitempty"`
	// Role is the name of the role that may. Without it, everyone signed in may.
	Role string `json:"role,omitempty"`
	// Condition is an encoded query that a record must fit. Fields have none.
	Condition string `json:"condition,omitempty"`

	// RoleID says which role it is even if roles get other names. If both are
	// sent, it counts.
	RoleID string `json:"roleId,omitempty"`
}

// Protected says whether records of t decide who can do what. Whoever could
// change them could make themselves an administrator of everything. Records of
// a table that extends one of these are records of it too.
func (t *Table) Protected() bool {
	return slices.ContainsFunc(t.Chain(), func(level *Table) bool {
		return slices.Contains([]string{"sys_user", "sys_user_group", "sys_user_role", "sys_user_has_role", "sys_group_has_role", "sys_user_grmember"}, level.Name)
	})
}

// Joins says whether f is one of the two references that a record of its table
// joins, so that nothing is left of the record without it. References that
// people add to such a table are like any other.
func (f *Field) Joins() bool { return f.owner.link && f.storage != "" }

func readRules(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	rows, err := tx.Query(ctx, `SELECT a.table_id, a.action, coalesce(f.name, ''), coalesce(r.name, ''), coalesce(replace(r.id::text, '-', ''), ''), a.condition
		FROM access_rules a LEFT JOIN fields f ON f.id = a.field_id LEFT JOIN records.sys_user_role r ON r.id = a.role_id ORDER BY a.id`)
	if err != nil {
		return err
	}
	var table int
	var r Rule
	_, err = pgx.ForEachRow(rows, []any{&table, &r.Action, &r.Field, &r.Role, &r.RoleID, &r.Condition}, func() error {
		byID[table].Rules = append(byID[table].Rules, r)
		return nil
	})
	return err
}

// SetRules replaces the rules of a table. With was, it only does so if the table
// still has these, so that nobody undoes the change of someone else unknowingly.
func (s *Service) SetRules(ctx context.Context, by, table string, rules []Rule, was *[]Rule) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		if len(rules) > maxRules {
			return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("A table can't have more than %d rules.", maxRules))
		}
		if was != nil && !slices.Equal(*was, t.Rules) {
			return httpapi.Fail(http.StatusConflict, "Someone else has changed the rules meanwhile. Look at them and try again.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM access_rules WHERE table_id = $1", t.ID); err != nil {
			return err
		}
		wrong := map[string]string{}
		for i, r := range rules {
			bad := func(part, text string) { wrong[fmt.Sprintf("rules.%d.%s", i, part)] = text }
			var field *int
			var role *string
			switch r.Action {
			case Create, Write, Delete:
				if t.Protected() {
					bad("action", "Only administrators can change this table, because it decides who can do what.")
				}
			case Read:
			default:
				bad("action", "Choose read, create, write or delete.")
			}
			if r.Field != "" {
				f := t.Field(r.Field)
				switch {
				case f == nil:
					bad("field", "The table has no field with this name.")
				case f.owner != t:
					bad("field", fmt.Sprintf("The field belongs to the table %q. Make the rule there.", f.owner.Name))
				case r.Action != Read && r.Action != Write:
					bad("action", "Fields can only be read and written.")
				case r.Condition != "":
					bad("condition", "A rule for a field can't have a condition.")
				default:
					field = &f.ID
				}
			}
			if r.RoleID != "" && !validID.MatchString(r.RoleID) {
				bad("role", "There is no such role any more.")
			} else if r.Role != "" || r.RoleID != "" {
				var id string
				err := tx.QueryRow(ctx, "SELECT replace(id::text, '-', ''), name FROM records.sys_user_role WHERE CASE WHEN $2 = '' THEN name = $1 ELSE id = nullif($2, '')::uuid END", r.Role, r.RoleID).
					Scan(&rules[i].RoleID, &rules[i].Role)
				id = rules[i].RoleID
				if errors.Is(err, pgx.ErrNoRows) {
					bad("role", "There is no such role.")
				} else if err != nil {
					return err
				}
				role = &id
			}
			if len(r.Condition) > maxCondition {
				bad("condition", fmt.Sprintf("Enter at most %d characters.", maxCondition))
			} else if r.Condition != "" && r.Field == "" {
				if err := s.CheckCondition(c, t, r.Condition); err != nil {
					bad("condition", err.Error())
				}
			}
			if len(wrong) > 0 {
				continue
			}
			if _, err := tx.Exec(ctx, "INSERT INTO access_rules (table_id, field_id, action, role_id, condition) VALUES ($1, $2, $3, $4::text::uuid, $5)", t.ID, field, r.Action, role, r.Condition); err != nil {
				return err
			}
		}
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
		old := t.Rules
		if old == nil {
			old = []Rule{}
		}
		if slices.Equal(old, rules) {
			return nil
		}
		return history.Log(ctx, tx, by, history.RulesChanged, table, "", map[string]any{"old": old, "new": rules})
	})
}
