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

// When a save rule counts, and what it does.
const (
	WhenCreate = "create"
	WhenUpdate = "update"
	WhenBoth   = "both"

	ActionRequire = "require" // the field needs a value
	ActionDefault = "default" // an empty field gets the value
	ActionSet     = "set"     // the field gets the value, or becomes empty without one
)

const maxRuleName = 100

// SaveRule is something that happens whenever a record that fits the condition
// is saved. It counts for the tables that extend its table too.
type SaveRule struct {
	Name      string `json:"name"`
	When      string `json:"when"`
	Condition string `json:"condition,omitempty"`
	Action    string `json:"action"`
	Field     string `json:"field"`
	Value     string `json:"value,omitempty"`
	Active    bool   `json:"active"`
}

func readSaveRules(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	rows, err := tx.Query(ctx, `SELECT r.table_id, r.name, r.when_event, r.condition, r.action, f.name, r.value, r.active
		FROM save_rules r JOIN fields f ON f.id = r.field_id ORDER BY r.table_id, r.position, r.id`)
	if err != nil {
		return err
	}
	var table int
	var r SaveRule
	_, err = pgx.ForEachRow(rows, []any{&table, &r.Name, &r.When, &r.Condition, &r.Action, &r.Field, &r.Value, &r.Active}, func() error {
		byID[table].SaveRules = append(byID[table].SaveRules, r)
		return nil
	})
	return err
}

// AllSaveRules are the active rules for records of t, those of the topmost
// table first.
func (t *Table) AllSaveRules(isNew bool) []SaveRule {
	event := WhenUpdate
	if isNew {
		event = WhenCreate
	}
	var all []SaveRule
	for _, level := range t.Chain() {
		for _, r := range level.SaveRules {
			if r.Active && (r.When == WhenBoth || r.When == event) {
				all = append(all, r)
			}
		}
	}
	return all
}

// Fills says whether a rule can give a field a value.
func (t *Table) Fills(field string, isNew bool) bool {
	return slices.ContainsFunc(t.AllSaveRules(isNew), func(r SaveRule) bool { return r.Field == field && r.Action != ActionRequire && r.Value != "" })
}

// SetSaveRules replaces the save rules of a table. With was, it only does so if
// the table still has these.
func (s *Service) SetSaveRules(ctx context.Context, by, table string, rules []SaveRule, was *[]SaveRule) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		if t.Protected() || t.Chain()[0].Name == "sysapproval_approver" || t.Chain()[0].Name == "task_sla" {
			return httpapi.Invalid(map[string]string{"rules": "This table can't have save rules, because it decides who can do what."})
		}
		if len(rules) > maxRules {
			return httpapi.Invalid(map[string]string{"rules": fmt.Sprintf("A table can't have more than %d save rules.", maxRules)})
		}
		if was != nil && !slices.Equal(*was, t.SaveRules) {
			return httpapi.Fail(http.StatusConflict, "Someone else has changed the rules meanwhile. Look at them and try again.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM save_rules WHERE table_id = $1", t.ID); err != nil {
			return err
		}
		wrong := map[string]string{}
		for i := range rules {
			r := &rules[i]
			before := len(wrong)
			f := s.checkSaveRule(c, t, r, func(part, text string) { wrong[fmt.Sprintf("rules.%d.%s", i, part)] = text })
			if len(wrong) > before {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO save_rules (table_id, name, when_event, condition, action, field_id, value, position, active)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, t.ID, r.Name, r.When, r.Condition, r.Action, f.ID, r.Value, i, r.Active); err != nil {
				return err
			}
		}
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
		old := t.SaveRules
		if old == nil {
			old = []SaveRule{}
		}
		if slices.Equal(old, rules) {
			return nil
		}
		return history.Log(ctx, tx, by, history.SaveRulesChanged, table, "", map[string]any{"old": old, "new": rules})
	})
}

// checkSaveRule says what is wrong with a rule, and returns its field.
func (s *Service) checkSaveRule(c *Catalog, t *Table, r *SaveRule, bad func(part, text string)) *Field {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > maxRuleName {
		bad("name", fmt.Sprintf("Enter a name of up to %d characters.", maxRuleName))
	}
	if r.When == "" {
		r.When = WhenBoth
	}
	if !slices.Contains([]string{WhenCreate, WhenUpdate, WhenBoth}, r.When) {
		bad("when", "Choose create, update or both.")
	}
	if len(r.Condition) > maxCondition {
		bad("condition", fmt.Sprintf("Enter at most %d characters.", maxCondition))
	} else if r.Condition != "" {
		if err := s.CheckCondition(c, t, r.Condition); err != nil {
			bad("condition", err.Error())
		}
	}
	f := t.Field(r.Field)
	switch {
	case f == nil:
		bad("field", "The table has no field with this name.")
		return nil
	case f.Type == Journal:
		bad("field", "A save rule can't be about a journal.")
		return nil
	}
	switch r.Action {
	case ActionRequire:
		r.Value = ""
	case ActionDefault, ActionSet:
		switch {
		case r.Action == ActionDefault && f.Type == YesNo:
			bad("action", "A yes/no field is never empty. Choose set.")
		case r.Value == "" && (r.Action == ActionDefault || f.Mandatory || f.Type == YesNo):
			bad("value", "Enter a value.")
		case r.Value == "" || r.Value == DefaultNow && f.Type == DateTime || r.Value == DefaultMe && f.Type == Reference && f.Table == "sys_user":
		default:
			value, text := s.CheckValue(f, r.Value)
			if text != "" {
				bad("value", text)
			} else {
				r.Value = value
			}
		}
	default:
		bad("action", "Choose require, default or set.")
	}
	return f
}

func saveRulesOf(t *Table) map[string]any {
	if t.SaveRules == nil {
		return map[string]any{"rules": []SaveRule{}}
	}
	return map[string]any{"rules": t.SaveRules}
}

func (s *Service) saveRules(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	c, err := s.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return errNoTable
	}
	httpapi.JSON(w, http.StatusOK, saveRulesOf(t))
	return nil
}

func (s *Service) setSaveRules(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[struct {
		Rules []SaveRule  `json:"rules"`
		Was   *[]SaveRule `json:"was"`
	}](w, r)
	if err != nil {
		return err
	}
	if in.Rules == nil {
		return httpapi.Invalid(map[string]string{"rules": "Send all save rules of the table, or an empty list."})
	}
	t, err := s.SetSaveRules(r.Context(), u.Email, r.PathValue("table"), in.Rules, in.Was)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, saveRulesOf(t))
	return nil
}
