package tables

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// The fields that assignment rules fill in.
const (
	AssignedGroup  = "assignment_group"
	AssignedPerson = "assigned_to"
)

// AssignmentRule gives a task that nobody has to a group, a person or both. The
// first rule that fits counts.
type AssignmentRule struct {
	Name      string `json:"name"`
	Condition string `json:"condition,omitempty"`
	Group     string `json:"group,omitempty"`
	Person    string `json:"person,omitempty"`
	Active    bool   `json:"active"`
}

func readAssignmentRules(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	rows, err := tx.Query(ctx, `SELECT table_id, name, condition, coalesce(replace(group_id::text, '-', ''), ''), coalesce(replace(user_id::text, '-', ''), ''), active
		FROM assignment_rules ORDER BY table_id, position, id`)
	if err != nil {
		return err
	}
	var table int
	var r AssignmentRule
	_, err = pgx.ForEachRow(rows, []any{&table, &r.Name, &r.Condition, &r.Group, &r.Person, &r.Active}, func() error {
		byID[table].AssignmentRules = append(byID[table].AssignmentRules, r)
		return nil
	})
	return err
}

// AllAssignmentRules are the active rules for records of t. Its own come first,
// because they know more about it than those of the tables above.
func (t *Table) AllAssignmentRules() []AssignmentRule {
	var all []AssignmentRule
	for _, level := range slices.Backward(t.Chain()) {
		for _, r := range level.AssignmentRules {
			if r.Active {
				all = append(all, r)
			}
		}
	}
	return all
}

// SetAssignmentRules replaces the assignment rules of a table. With was, it only
// does so if the table still has these.
func (s *Service) SetAssignmentRules(ctx context.Context, by, table string, rules []AssignmentRule, was *[]AssignmentRule) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		if t.Chain()[0].Name != "task" {
			return httpapi.Invalid(map[string]string{"rules": "Only tables of tasks can have assignment rules."})
		}
		if len(rules) > maxRules {
			return httpapi.Invalid(map[string]string{"rules": fmt.Sprintf("A table can't have more than %d assignment rules.", maxRules)})
		}
		if was != nil && !slices.Equal(*was, t.AssignmentRules) {
			return httpapi.Fail(http.StatusConflict, "Someone else has changed the rules meanwhile. Look at them and try again.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM assignment_rules WHERE table_id = $1", t.ID); err != nil {
			return err
		}
		wrong := map[string]string{}
		for i := range rules {
			r := &rules[i]
			before := len(wrong)
			if err := s.checkAssignmentRule(ctx, tx, c, t, r, func(part, text string) { wrong[fmt.Sprintf("rules.%d.%s", i, part)] = text }); err != nil {
				return err
			}
			if len(wrong) > before {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO assignment_rules (table_id, name, condition, group_id, user_id, position, active)
				VALUES ($1, $2, $3, nullif($4::text, '')::uuid, nullif($5::text, '')::uuid, $6, $7)`, t.ID, r.Name, r.Condition, r.Group, r.Person, i, r.Active); err != nil {
				return err
			}
		}
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
		old := t.AssignmentRules
		if old == nil {
			old = []AssignmentRule{}
		}
		if slices.Equal(old, rules) {
			return nil
		}
		return history.Log(ctx, tx, by, history.AssignmentRulesChanged, table, "", map[string]any{"old": old, "new": rules})
	})
}

// checkAssignmentRule says what is wrong with a rule. A group or person that the
// table's rules name already can have been deleted since.
func (s *Service) checkAssignmentRule(ctx context.Context, tx pgx.Tx, c *Catalog, t *Table, r *AssignmentRule, bad func(part, text string)) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > maxRuleName {
		bad("name", fmt.Sprintf("Enter a name of up to %d characters.", maxRuleName))
	}
	if len(r.Condition) > maxCondition {
		bad("condition", fmt.Sprintf("Enter at most %d characters.", maxCondition))
	} else if r.Condition != "" {
		if err := s.CheckCondition(c, t, r.Condition); err != nil {
			bad("condition", err.Error())
		}
	}
	if r.Group == "" && r.Person == "" {
		bad("group", "Choose a group, a person or both.")
	}
	for _, one := range []struct {
		part, field, from, none string
		value                   *string
		kept                    bool // a rule of the table names it already
	}{
		{"group", AssignedGroup, "records.sys_user_group", "There is no such active group.", &r.Group, slices.ContainsFunc(t.AssignmentRules, func(o AssignmentRule) bool { return o.Group == r.Group })},
		{"person", AssignedPerson, "users", "There is no such active person.", &r.Person, slices.ContainsFunc(t.AssignmentRules, func(o AssignmentRule) bool { return o.Person == r.Person })},
	} {
		if *one.value == "" || one.kept {
			continue
		}
		value, text := s.CheckValue(t.Field(one.field), *one.value)
		if text != "" {
			bad(one.part, text)
			continue
		}
		var there bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+one.from+" WHERE id = $1::uuid AND active)", value).Scan(&there); err != nil {
			return err
		}
		if !there {
			bad(one.part, one.none)
		}
		*one.value = strings.ReplaceAll(value, "-", "")
	}
	return nil
}

// assignmentRulesOf also has the names of the groups and people that are still
// there.
func (s *Service) assignmentRulesOf(ctx context.Context, t *Table) (map[string]any, error) {
	rules, ids := t.AssignmentRules, []string{}
	if rules == nil {
		rules = []AssignmentRule{}
	}
	for _, r := range rules {
		for _, id := range []string{r.Group, r.Person} {
			if id != "" {
				ids = append(ids, id)
			}
		}
	}
	names := map[string]string{}
	rows, err := s.DB.Query(ctx, `SELECT replace(id::text, '-', ''), coalesce(name, '') FROM records.sys_user_group WHERE id = ANY($1::text[]::uuid[])
		UNION ALL SELECT replace(id::text, '-', ''), name FROM users WHERE id = ANY($1::text[]::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		names[id] = name
		return nil
	}); err != nil {
		return nil, err
	}
	return map[string]any{"rules": rules, "names": names}, nil
}

func (s *Service) assignmentRules(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	c, err := s.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return errNoTable
	}
	return s.sendAssignmentRules(w, r, t)
}

func (s *Service) setAssignmentRules(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[struct {
		Rules []AssignmentRule  `json:"rules"`
		Was   *[]AssignmentRule `json:"was"`
	}](w, r)
	if err != nil {
		return err
	}
	if in.Rules == nil {
		return httpapi.Invalid(map[string]string{"rules": "Send all assignment rules of the table, or an empty list."})
	}
	t, err := s.SetAssignmentRules(r.Context(), u.Email, r.PathValue("table"), in.Rules, in.Was)
	if err != nil {
		return err
	}
	return s.sendAssignmentRules(w, r, t)
}

func (s *Service) sendAssignmentRules(w http.ResponseWriter, r *http.Request, t *Table) error {
	out, err := s.assignmentRulesOf(r.Context(), t)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}
