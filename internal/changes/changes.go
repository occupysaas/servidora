// Package changes takes a change of an IT system through its states: from the
// plan over the approvals to the review.
package changes

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	changeTable = "change_request"
	taskTable   = "change_task"
)

// The states of a change.
const (
	planned   = "-5" // "New"
	assess    = "-4"
	authorize = "-3"
	scheduled = "-2"
	implement = "-1"
	review    = "0"
	done      = "3"
	cancelled = "4"
)

// The types of a change.
const (
	normal    = "normal"
	standard  = "standard"
	emergency = "emergency"
)

// steps are the states of each type, in order.
var steps = map[string][]string{
	normal:    {planned, assess, authorize, scheduled, implement, review, done},
	standard:  {planned, scheduled, implement, review, done},
	emergency: {planned, authorize, scheduled, implement, review, done},
}

// fromTemplate are the fields that a standard change has from its template.
var fromTemplate = []string{"risk", "justification", "implementation_plan", "risk_impact_analysis", "backout_plan", "test_plan"}

// plan is what people approve. After that it stays as it is.
var plan = append([]string{"type", "standard_change_template", "requested_by", "opened_by", "short_description", "description", "assignment_group", "start_date", "end_date"}, fromTemplate...)

// Service takes changes through their states.
type Service struct {
	Tables    *tables.Service
	Auth      *auth.Service
	Approvals *approvals.Service
}

type change struct {
	stage, state, kind, template, group, risk string
	openedBy, requestedBy, closeCode, notes   string
	title, implementation, backout            string
	active                                    bool
	start, end, workStart, workEnd, closedAt  *time.Time
}

func text(column string) string {
	return "coalesce(replace(" + column + "::text, '-', ''), '')"
}

// load reads a change that nobody else changes from now on. It is nil if the
// task isn't a change.
func load(ctx context.Context, tx pgx.Tx, id string) (*change, error) {
	// First the lock, because a query that waits for it can see older values of
	// the other table.
	if _, err := tx.Exec(ctx, "SELECT FROM records.task WHERE id = $1::uuid FOR NO KEY UPDATE", id); err != nil {
		return nil, err
	}
	var g change
	err := tx.QueryRow(ctx, `SELECT c.stage, coalesce(t.state, ''), coalesce(c.type, ''), `+text("c.standard_change_template")+`, `+text("t.assignment_group")+`, coalesce(c.risk, ''),
		`+text("t.opened_by")+`, `+text("c.requested_by")+`, coalesce(c.close_code, ''), coalesce(c.close_notes, ''),
		coalesce(t.short_description, ''), coalesce(c.implementation_plan, ''), coalesce(c.backout_plan, ''), t.active, c.start_date, c.end_date, c.work_start, c.work_end, t.closed_at
		FROM records.change_request c JOIN records.task t ON t.id = c.id WHERE c.id = $1::uuid`, id).
		Scan(&g.stage, &g.state, &g.kind, &g.template, &g.group, &g.risk, &g.openedBy, &g.requestedBy, &g.closeCode, &g.notes,
			&g.title, &g.implementation, &g.backout, &g.active, &g.start, &g.end, &g.workStart, &g.workEnd, &g.closedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &g, err
}

func conflict(message string) error { return httpapi.Fail(http.StatusConflict, message) }

// Changed goes on with a change after someone made it or changed its fields, or
// those of one of its tasks. It is part of the same change.
func (s *Service) Changed(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
	if len(fields) == 0 {
		return nil
	}
	g, err := load(ctx, tx, id)
	if err != nil {
		return err
	}
	if g == nil {
		return s.taskChanged(ctx, tx, c, id, fields, isNew, p)
	}
	touches := func(names []string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(fields, name) })
	}
	if (g.start == nil) != (g.end == nil) || g.start != nil && !g.end.After(*g.start) {
		return httpapi.Invalid(map[string]string{"end_date": "Enter a start and an end after it."})
	}
	if isNew && g.state != planned {
		return httpapi.Invalid(map[string]string{"state": "A change starts as new."})
	}
	if !isNew && g.stage != planned && touches(plan) {
		return conflict("What was planned can't change any more. Set the change back to New first. It then needs its approvals again.")
	}
	if err := s.useTemplate(ctx, tx, c, id, g, isNew || touches([]string{"type", "standard_change_template"}), touches(fromTemplate), p); err != nil {
		return err
	}
	if g.state != g.stage {
		return s.move(ctx, tx, c, id, g, p)
	}
	if g.state == done {
		if err := g.result(); err != nil {
			return err
		}
	}
	if ended := g.state == done || g.state == cancelled; g.active == ended {
		return conflict("Change the state instead of Active.")
	}
	return nil
}

// useTemplate gives a standard change the plan of its template. Nobody approves
// it, so it has to be one that was agreed on before.
func (s *Service) useTemplate(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, g *change, chosen, edited bool, p access.Person) error {
	if g.kind != standard {
		if g.template != "" {
			return httpapi.Invalid(map[string]string{"standard_change_template": "Only standard changes have a template."})
		}
		return nil
	}
	if !chosen {
		if edited {
			return conflict("The plan of a standard change comes from its template.")
		}
		return nil
	}
	values, named := map[string]any{}, make([]string, len(fromTemplate))
	into := make([]any, len(fromTemplate))
	for i := range named {
		into[i] = &named[i]
	}
	columns := "coalesce(" + strings.Join(fromTemplate, ", ''), coalesce(") + ", '')"
	err := tx.QueryRow(ctx, "SELECT "+columns+" FROM records.standard_change_template WHERE id = nullif($1, '')::uuid AND active", g.template).Scan(into...)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.Invalid(map[string]string{"standard_change_template": "Choose a template that is active."})
	} else if err != nil {
		return err
	}
	for i, name := range fromTemplate {
		values[name] = named[i]
	}
	return records.Change(ctx, tx, c, changeTable, id, values, p.Unlimited())
}

// Next are the states that a person can choose now.
func next(kind, stage string) []string {
	var to []string
	order := steps[kind]
	if i := slices.Index(order, stage); i >= 0 && i+1 < len(order) && stage != assess && stage != authorize {
		to = append(to, order[i+1])
	}
	if slices.Contains([]string{assess, authorize, scheduled}, stage) {
		to = append(to, planned)
	}
	if stage != done && stage != cancelled {
		to = append(to, cancelled)
	}
	return to
}

// move takes a change to the state that someone chose.
func (s *Service) move(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, g *change, p access.Person) error {
	if !slices.Contains(next(g.kind, g.stage), g.state) {
		if g.stage == assess || g.stage == authorize {
			return conflict("The change has to be approved first. You can also set it back to New or cancel it.")
		}
		return conflict("The change can't go to this state from the one that it has.")
	}
	// Also after the approval, because the group can be deleted by then.
	if (g.stage == planned || g.stage == scheduled) && g.state != planned && g.state != cancelled {
		if err := g.ready(); err != nil {
			return err
		}
	}
	if g.state == planned || g.state == cancelled {
		if err := s.Approvals.Cancel(ctx, tx, c, id, p); err != nil {
			return err
		}
	}
	switch g.state {
	case cancelled:
		if err := endTasks(ctx, tx, c, id, p); err != nil {
			return err
		}
	case review, done:
		var open bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM records.change_task k JOIN records.task t ON t.id = k.id WHERE k.change_request = $1::uuid AND t.active)", id).Scan(&open); err != nil {
			return err
		}
		if open {
			return conflict("Close the tasks of the change first.")
		}
		if g.state == done {
			if err := g.result(); err != nil {
				return err
			}
		}
	}
	return s.enter(ctx, tx, c, id, g, g.state, p)
}

// ready says what is missing before a change can go on from its plan.
func (g *change) ready() error {
	wrong := map[string]string{}
	need := func(name string, missing bool) {
		if missing {
			wrong[name] = "The change needs this before it can go on."
		}
	}
	need("short_description", g.title == "")
	need("assignment_group", g.group == "")
	need("start_date", g.start == nil)
	if g.kind == normal {
		need("risk", g.risk == "")
		need("implementation_plan", strings.TrimSpace(g.implementation) == "")
		need("backout_plan", strings.TrimSpace(g.backout) == "")
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
}

// result says what is missing of how a closed change went.
func (g *change) result() error {
	wrong := map[string]string{}
	if g.closeCode == "" {
		wrong["close_code"] = "Say how it went."
	}
	if strings.TrimSpace(g.notes) == "" {
		wrong["close_notes"] = "Say how it went."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
}

// enter gives a change a state with everything that belongs to it.
func (s *Service) enter(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, g *change, state string, p access.Person) error {
	now := time.Now().UTC().Format(time.RFC3339)
	values := map[string]any{"state": state, "active": "true"}
	if state == done || state == cancelled {
		values["active"], values["closed_at"], values["closed_by"] = "false", now, p.ID
	}
	if state == implement && g.workStart == nil {
		values["work_start"] = now
	}
	if state == review && g.workEnd == nil {
		values["work_end"] = now
	}
	if err := records.Change(ctx, tx, c, changeTable, id, values, p.Unlimited()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE records.change_request SET stage = $2 WHERE id = $1::uuid", id, state); err != nil {
		return err
	}
	switch state {
	case assess:
		return s.Approvals.Ask(ctx, tx, c, id, approvals.Rule{Who: approvals.Group, ID: g.group}, g.openedBy, g.requestedBy, p)
	case authorize:
		rule, err := settings(ctx, tx)
		if err != nil {
			return err
		}
		if rule == nil {
			// A group without members leads to the administrators.
			rule = &approvals.Rule{Who: approvals.Group}
		}
		return s.Approvals.Ask(ctx, tx, c, id, *rule, g.openedBy, g.requestedBy, p)
	}
	return nil
}

// Settled goes on with a change after its approval was given or refused.
func (s *Service) Settled(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, approved bool, p access.Person) error {
	g, err := load(ctx, tx, id)
	if err != nil || g == nil || g.stage != assess && g.stage != authorize {
		return err
	}
	if !approved {
		return s.enter(ctx, tx, c, id, g, planned, p)
	}
	order := steps[g.kind]
	return s.enter(ctx, tx, c, id, g, order[slices.Index(order, g.stage)+1], p)
}

// endTasks cancels the open tasks of a change.
func endTasks(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person) error {
	rows, err := tx.Query(ctx, "SELECT replace(k.id::text, '-', '') FROM records.change_task k JOIN records.task t ON t.id = k.id WHERE k.change_request = $1::uuid AND t.active ORDER BY k.id", id)
	if err != nil {
		return err
	}
	open, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, task := range open {
		if err := setTask(ctx, tx, c, task, "4", p); err != nil {
			return err
		}
	}
	return nil
}

// setTask closes a task or opens it again. Tasks have the usual states.
func setTask(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id, state string, p access.Person) error {
	values := map[string]any{"state": state, "active": "true", "closed_at": "", "closed_by": ""}
	if state == "3" || state == "4" {
		values = map[string]any{"state": state, "active": "false", "closed_at": time.Now().UTC().Format(time.RFC3339), "closed_by": p.ID}
	}
	return records.Change(ctx, tx, c, taskTable, id, values, p.Unlimited())
}

// taskChanged checks a task of a change, if the record is one.
func (s *Service) taskChanged(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
	var of, state string
	var active bool
	var start, end *time.Time
	err := tx.QueryRow(ctx, "SELECT "+text("k.change_request")+", coalesce(t.state, ''), t.active, k.planned_start_date, k.planned_end_date FROM records.change_task k JOIN records.task t ON t.id = k.id WHERE k.id = $1::uuid", id).
		Scan(&of, &state, &active, &start, &end)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if start != nil && end != nil && end.Before(*start) {
		return httpapi.Invalid(map[string]string{"planned_end_date": "The end is before the start."})
	}
	if !isNew && slices.Contains(fields, "change_request") {
		return conflict("A task can't move to another change. Cancel it and make a new one there.")
	}
	byState := slices.Contains(fields, "state")
	if !byState && slices.Contains(fields, "active") && active == (state == "3" || state == "4") {
		state, byState = map[bool]string{true: "1", false: "3"}[active], true
	}
	if !byState && !isNew {
		return nil
	}
	if state != "3" && state != "4" && of != "" {
		g, err := load(ctx, tx, of)
		if err != nil {
			return err
		}
		if g != nil && slices.Contains([]string{review, done, cancelled}, g.stage) {
			return conflict("The work on this change has ended, so it can't get open tasks any more.")
		}
	}
	return setTask(ctx, tx, c, id, state, p)
}

// settings says who authorizes changes. It is nil if nobody chose: then
// administrators do.
func settings(ctx context.Context, tx pgx.Tx) (*approvals.Rule, error) {
	var rule approvals.Rule
	err := tx.QueryRow(ctx, "SELECT rule FROM change_settings").Scan(&rule)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &rule, err
}
