package requests

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/catalog"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

// The states of tasks. Others that someone adds count as open.
const (
	stateOpen      = "1"
	stateWork      = "2"
	stateDone      = "3"
	stateCancelled = "4"
)

func closed(state string) bool { return state == stateDone || state == stateCancelled }

// openStep opens the nth task of an item, counted from 1.
func openStep(ctx context.Context, tx pgx.Tx, c *tables.Catalog, item string, steps []catalog.Step, n int, all access.Person) error {
	step := steps[n-1]
	values := map[string]any{"short_description": step.ShortDescription, "description": step.Description, "request_item": item, "step": strconv.Itoa(n)}
	if step.Group != "" {
		// The group can be gone since the request was sent.
		if yes, err := records.Readable(ctx, tx, c, "sys_user_group", step.Group, all); err != nil {
			return err
		} else if yes {
			values["assignment_group"] = step.Group
		}
	}
	_, err := records.Create(ctx, tx, c, taskTable, values, all)
	return err
}

// progress is one change with everything that follows from it.
type progress struct {
	tx        pgx.Tx
	c         *tables.Catalog
	all       access.Person // who changed it, without limits
	approvals *approvals.Service
}

// Changed goes on with a request after someone changed a record of a table that
// extends task, or made one. It is part of the same change.
func (s *Service) Changed(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
	has := func(name string) bool { return slices.Contains(fields, name) }
	moved := !isNew && (has("request") || has("request_item"))
	if !moved && !has("step") && !has("state") && !has("active") {
		return nil
	}
	var name string
	if err := tx.QueryRow(ctx, "SELECT t.name FROM records.task a JOIN tables t ON t.id = a.class WHERE a.id = $1::uuid", id).Scan(&name); err != nil {
		return err
	}
	kind := ""
	for _, level := range c.Table(name).Chain() {
		if slices.Contains([]string{requestTable, itemTable, taskTable}, level.Name) {
			kind = level.Name
		}
	}
	switch {
	case kind == "":
		return nil
	case moved && kind != requestTable:
		return httpapi.Fail(http.StatusConflict, "This can't move to another request. Cancel it and make a new one there.")
	case has("step") && kind == taskTable:
		return httpapi.Fail(http.StatusConflict, "Only the catalog gives tasks a step.")
	case !has("state") && !has("active"):
		return nil
	}
	g := progress{tx, c, p.Unlimited(), s.Approvals}
	state, err := g.settle(ctx, kind, id, has("state"))
	if err != nil {
		return err
	}
	switch kind {
	case taskTable:
		return g.task(ctx, id, state)
	case itemTable:
		return g.item(ctx, id, state)
	}
	if closed(state) {
		return g.cancelItems(ctx, id)
	}
	return nil
}

// settle makes the other fields fit the state, and returns it. If only active
// was changed, the state follows that.
func (g progress) settle(ctx context.Context, table, id string, byState bool) (string, error) {
	var state string
	var active, dated bool
	if err := g.tx.QueryRow(ctx, "SELECT coalesce(state, ''), active, closed_at IS NOT NULL FROM records.task WHERE id = $1::uuid", id).Scan(&state, &active, &dated); err != nil {
		return "", err
	}
	if !byState && active == closed(state) {
		state = map[bool]string{true: stateOpen, false: stateDone}[active]
	}
	return state, g.set(ctx, table, id, state, dated)
}

// set gives a record a state with everything that belongs to it.
func (g progress) set(ctx context.Context, table, id, state string, dated bool) error {
	values := map[string]any{"state": state, "active": "true"}
	if closed(state) {
		values["active"] = "false"
		if !dated {
			values["closed_at"], values["closed_by"] = time.Now().UTC().Format(time.RFC3339), g.all.ID
		}
	} else if dated {
		values["closed_at"], values["closed_by"] = "", ""
	}
	return records.Change(ctx, g.tx, g.c, table, id, values, g.all)
}

// lock reads the state of a record that nobody else changes from now on.
func (g progress) lock(ctx context.Context, id string) (state string, active bool, err error) {
	err = g.tx.QueryRow(ctx, "SELECT coalesce(state, ''), active FROM records.task WHERE id = $1::uuid FOR NO KEY UPDATE", id).Scan(&state, &active)
	return state, active, err
}

// above returns the record that a field points to, or nothing.
func (g progress) above(ctx context.Context, sql, id string) (string, error) {
	var above string
	err := g.tx.QueryRow(ctx, sql, id).Scan(&above)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return above, err
}

// task goes on after a task was closed or opened again.
func (g progress) task(ctx context.Context, id, state string) error {
	item, err := g.above(ctx, "SELECT coalesce(replace(request_item::text, '-', ''), '') FROM records.sc_task WHERE id = $1::uuid", id)
	if err != nil || item == "" {
		return err
	}
	now, active, err := g.lock(ctx, item)
	if err != nil {
		return err
	}
	if closed(state) {
		if !active {
			return g.corrected(ctx, item, now)
		}
		return g.next(ctx, item)
	}
	if may, err := g.free(ctx, item); err != nil {
		return err
	} else if !may {
		return httpapi.Fail(http.StatusConflict, "The item has to be approved before anyone works on it. If it was refused, open the item again to ask again.")
	}
	if active && (now != stateOpen || state == stateOpen) {
		return nil
	}
	if err := g.set(ctx, itemTable, item, stateWork, !active); err != nil {
		return err
	}
	return g.request(ctx, item)
}

// corrected makes a closed item fit its tasks after one of them turned out to be
// done or cancelled after all.
func (g progress) corrected(ctx context.Context, item, now string) error {
	var done bool
	if err := g.tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM records.sc_task s JOIN records.task a ON a.id = s.id WHERE s.request_item = $1::uuid AND a.state = $2)", item, stateDone).Scan(&done); err != nil {
		return err
	}
	state := map[bool]string{true: stateDone, false: stateCancelled}[done]
	if state == now {
		return nil
	}
	if err := g.set(ctx, itemTable, item, state, true); err != nil {
		return err
	}
	return g.request(ctx, item)
}

// next opens the next task of an active item, or closes the item after the last.
func (g progress) next(ctx context.Context, item string) error {
	if yes, err := g.approved(ctx, item); err != nil {
		return err
	} else if !yes {
		return g.request(ctx, item)
	}
	var open, done, all, last int
	if err := g.tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE a.active), count(*) FILTER (WHERE a.state = $2), count(*), coalesce(max(s.step), 0)::int
		FROM records.sc_task s JOIN records.task a ON a.id = s.id WHERE s.request_item = $1::uuid`, item, stateDone).Scan(&open, &done, &all, &last); err != nil {
		return err
	}
	var steps []catalog.Step
	if err := g.tx.QueryRow(ctx, "SELECT coalesce((SELECT steps FROM request_details WHERE item_id = $1::uuid), '[]')", item).Scan(&steps); err != nil {
		return err
	}
	state := stateWork
	switch {
	case open > 0:
	case last < len(steps):
		if err := openStep(ctx, g.tx, g.c, item, steps, max(last, 0)+1, g.all); err != nil {
			return err
		}
	case all == 0: // someone closes it by hand
		return nil
	case done > 0:
		state = stateDone
	default:
		state = stateCancelled
	}
	if err := g.set(ctx, itemTable, item, state, false); err != nil {
		return err
	}
	return g.request(ctx, item)
}

// item goes on after someone closed an item or opened it again by hand.
func (g progress) item(ctx context.Context, id, state string) error {
	if closed(state) {
		if err := g.cancelBelow(ctx, id); err != nil {
			return err
		}
		return g.request(ctx, id)
	}
	if yes, err := g.approved(ctx, id); err != nil {
		return err
	} else if !yes {
		return g.request(ctx, id)
	}
	var waiting bool
	if err := g.tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM records.sc_task s JOIN records.task a ON a.id = s.id WHERE s.request_item = $1::uuid AND a.active)
		AND coalesce((SELECT jsonb_array_length(steps) FROM request_details WHERE item_id = $1::uuid), 0) > coalesce((SELECT max(step) FROM records.sc_task WHERE request_item = $1::uuid), 0)`, id).Scan(&waiting); err != nil {
		return err
	}
	if waiting {
		return g.next(ctx, id)
	}
	return g.request(ctx, id)
}

// request makes the request of an item fit its items.
func (g progress) request(ctx context.Context, item string) error {
	id, err := g.above(ctx, "SELECT coalesce(replace(request::text, '-', ''), '') FROM records.sc_req_item WHERE id = $1::uuid", item)
	if err != nil || id == "" {
		return err
	}
	now, active, err := g.lock(ctx, id)
	if err != nil {
		return err
	}
	var open, begun, done int
	if err := g.tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE a.active), count(*) FILTER (WHERE a.state IS DISTINCT FROM $2), count(*) FILTER (WHERE a.state = $3)
		FROM records.sc_req_item i JOIN records.task a ON a.id = i.id WHERE i.request = $1::uuid`, id, stateOpen, stateDone).Scan(&open, &begun, &done); err != nil {
		return err
	}
	state := now
	switch {
	case open == 0 && done > 0:
		state = stateDone
	case open == 0:
		state = stateCancelled
	case !active || begun > 0 && now == stateOpen:
		state = stateWork
	default:
		return nil
	}
	if state == now && active == !closed(state) {
		return nil
	}
	return g.set(ctx, requestTable, id, state, !active)
}

func (g progress) cancelItems(ctx context.Context, request string) error {
	return g.cancel(ctx, itemTable, "SELECT replace(a.id::text, '-', '') FROM records.sc_req_item i JOIN records.task a ON a.id = i.id WHERE i.request = $1::uuid AND a.active ORDER BY a.id FOR NO KEY UPDATE OF a", request, g.cancelBelow)
}

// cancelBelow ends everything that an item waits for.
func (g progress) cancelBelow(ctx context.Context, item string) error {
	if err := g.approvals.Cancel(ctx, g.tx, g.c, item, g.all); err != nil {
		return err
	}
	return g.cancelTasks(ctx, item)
}

func (g progress) cancelTasks(ctx context.Context, item string) error {
	return g.cancel(ctx, taskTable, "SELECT replace(a.id::text, '-', '') FROM records.sc_task s JOIN records.task a ON a.id = s.id WHERE s.request_item = $1::uuid AND a.active ORDER BY a.id FOR NO KEY UPDATE OF a", item, nil)
}

func (g progress) cancel(ctx context.Context, table, sql, of string, below func(context.Context, string) error) error {
	rows, err := g.tx.Query(ctx, sql, of)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := g.set(ctx, table, id, stateCancelled, false); err != nil {
			return err
		}
		if below != nil {
			if err := below(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}
