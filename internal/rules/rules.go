// Package rules manages deterministic save-time rules (default, set, require)
// evaluated whenever a record is created or updated.
package rules

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	WhenCreate = "create"
	WhenUpdate = "update"
	WhenBoth   = "both"

	ActionRequire = "require"
	ActionDefault = "default"
	ActionSet     = "set"

	maxRulesPerTable = 200
	maxConditionLen  = 2000
	maxNameLen       = 100
)

// Rule is one deterministic save rule on a table.
type Rule struct {
	ID        int64  `json:"id,omitempty"`
	Name      string `json:"name"`
	When      string `json:"when"`
	Condition string `json:"condition,omitempty"`
	Action    string `json:"action"`
	Field     string `json:"field"`
	Value     string `json:"value,omitempty"`
	Active    bool   `json:"active"`

	FieldRef *tables.Field `json:"-"`
	TableID  int           `json:"-"`
}

// Service manages save rules and exposes admin-only HTTP endpoints.
type Service struct {
	DB             *pgxpool.Pool
	Tables         *tables.Service
	CheckCondition func(c *tables.Catalog, t *tables.Table, condition string) error
	CheckValue     func(f *tables.Field, value string) string
}

// Routes registers admin-only save-rule management endpoints.
func (s *Service) Routes(mux *http.ServeMux, a *auth.Service) {
	mux.HandleFunc("GET "+auth.Path+"/tables/{table}/save-rules", a.RequireAdministrator(s.list))
	mux.HandleFunc("PUT "+auth.Path+"/tables/{table}/save-rules", a.RequireAdministrator(s.replace))
}

type ruleEnvelope struct {
	Rules []Rule `json:"rules"`
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no table with this name.")
	}
	list, err := s.loadForTables(r.Context(), s.DB, c, []*tables.Table{t}, false)
	if err != nil {
		return err
	}
	if list == nil {
		list = []Rule{}
	}
	httpapi.JSON(w, http.StatusOK, ruleEnvelope{Rules: list})
	return nil
}

func (s *Service) replace(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	in, err := httpapi.Read[ruleEnvelope](w, r)
	if err != nil {
		return err
	}
	if in.Rules == nil {
		return httpapi.Invalid(map[string]string{"rules": "Send all save rules of the table, or an empty list."})
	}
	if len(in.Rules) > maxRulesPerTable {
		return httpapi.Invalid(map[string]string{"rules": fmt.Sprintf("There can't be more than %d save rules on one table.", maxRulesPerTable)})
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no table with this name.")
	}
	if t.Protected() {
		return httpapi.Invalid(map[string]string{"rules": "Save rules can't be added to this table."})
	}

	resolved := make([]Rule, len(in.Rules))
	wrong := map[string]string{}
	for i, rl := range in.Rules {
		key := fmt.Sprintf("rules.%d", i)
		rl.Name = strings.TrimSpace(rl.Name)
		if rl.Name == "" || utf8.RuneCountInString(rl.Name) > maxNameLen {
			wrong[key+".name"] = fmt.Sprintf("Enter a name of up to %d characters.", maxNameLen)
		}
		if rl.When == "" {
			rl.When = WhenBoth
		}
		switch rl.When {
		case WhenCreate, WhenUpdate, WhenBoth:
		default:
			wrong[key+".when"] = "Use create, update, or both."
		}
		switch rl.Action {
		case ActionRequire, ActionDefault, ActionSet:
		default:
			wrong[key+".action"] = "Use require, default, or set."
		}
		f := t.Field(rl.Field)
		if f == nil {
			wrong[key+".field"] = "There is no field with this name on this table."
		} else if f.Type == tables.Journal {
			wrong[key+".field"] = "Save rules can't target a journal field."
		} else {
			rl.FieldRef = f
		}
		if len(rl.Condition) > maxConditionLen {
			wrong[key+".condition"] = fmt.Sprintf("A condition can have up to %d characters.", maxConditionLen)
		} else if rl.Condition != "" && s.CheckCondition != nil {
			if err := s.CheckCondition(c, t, rl.Condition); err != nil {
				wrong[key+".condition"] = err.Error()
			}
		}
		if f != nil && f.Type != tables.Journal {
			switch rl.Action {
			case ActionDefault, ActionSet:
				if rl.Value == "" {
					wrong[key+".value"] = "Enter a value for default or set rules."
				} else if !isSpecialValue(f, rl.Value) && s.CheckValue != nil {
					if msg := s.CheckValue(f, rl.Value); msg != "" {
						wrong[key+".value"] = msg
					}
				}
			case ActionRequire:
				rl.Value = ""
			}
		}
		resolved[i] = rl
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), "DELETE FROM save_rules WHERE table_id = $1", t.ID); err != nil {
			return err
		}
		for i, rl := range resolved {
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO save_rules (table_id, name, when_event, condition, action, field_id, value, position, active)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			`, t.ID, rl.Name, rl.When, rl.Condition, rl.Action, rl.FieldRef.ID, rl.Value, i, rl.Active); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	list, err := s.loadForTables(r.Context(), s.DB, c, []*tables.Table{t}, false)
	if err != nil {
		return err
	}
	if list == nil {
		list = []Rule{}
	}
	httpapi.JSON(w, http.StatusOK, ruleEnvelope{Rules: list})
	return nil
}

// isSpecialValue reports whether value is one of the dynamic tokens ("now" or "me")
// valid for field f.
func isSpecialValue(f *tables.Field, value string) bool {
	if value == tables.DefaultNow && f.Type == tables.DateTime {
		return true
	}
	if value == tables.DefaultMe && f.Type == tables.Reference && f.Table == "sys_user" {
		return true
	}
	return false
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// LoadActiveForChain returns all active save rules along t.Chain() (parent table
// rules first, then child table rules, ordered by position and id).
func (s *Service) LoadActiveForChain(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table) ([]Rule, error) {
	if s == nil {
		return nil, nil
	}
	return s.loadForTables(ctx, tx, c, t.Chain(), true)
}

func (s *Service) loadForTables(ctx context.Context, q querier, c *tables.Catalog, chain []*tables.Table, activeOnly bool) ([]Rule, error) {
	ids := make([]int, len(chain))
	depth := make(map[int]int, len(chain))
	fieldByID := map[int]*tables.Field{}
	for i, t := range chain {
		ids[i] = t.ID
		depth[t.ID] = i
		for _, f := range t.All() {
			fieldByID[f.ID] = f
		}
	}
	sql := `SELECT id, table_id, name, when_event, condition, action, field_id, value, active
		FROM save_rules WHERE table_id = ANY($1)`
	if activeOnly {
		sql += ` AND active`
	}
	sql += ` ORDER BY position, id`
	rows, err := q.Query(ctx, sql, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byDepth := make([][]Rule, len(chain))
	for rows.Next() {
		var rl Rule
		var fieldID int
		if err := rows.Scan(&rl.ID, &rl.TableID, &rl.Name, &rl.When, &rl.Condition, &rl.Action, &fieldID, &rl.Value, &rl.Active); err != nil {
			return nil, err
		}
		f := fieldByID[fieldID]
		if f == nil {
			continue
		}
		rl.Field = f.Name
		rl.FieldRef = f
		d := depth[rl.TableID]
		byDepth[d] = append(byDepth[d], rl)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Rule
	for _, group := range byDepth {
		out = append(out, group...)
	}
	return out, nil
}
