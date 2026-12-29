package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// Routes registers the administrator flow builder and execution log endpoints.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/flows", s.Auth.RequireAdministrator(s.list))
	mux.HandleFunc("POST "+auth.Path+"/flows", s.Auth.RequireAdministrator(s.create))
	mux.HandleFunc("GET "+auth.Path+"/flows/{id}", s.Auth.RequireAdministrator(s.get))
	mux.HandleFunc("PUT "+auth.Path+"/flows/{id}", s.Auth.RequireAdministrator(s.update))
	mux.HandleFunc("DELETE "+auth.Path+"/flows/{id}", s.Auth.RequireAdministrator(s.delete))
	mux.HandleFunc("GET "+auth.Path+"/flows/{id}/runs", s.Auth.RequireAdministrator(s.listRuns))
	mux.HandleFunc("GET "+auth.Path+"/flow-runs/{id}", s.Auth.RequireAdministrator(s.getRun))
	mux.HandleFunc("POST "+auth.Path+"/flow-runs/{id}/cancel", s.Auth.RequireAdministrator(s.cancelRun))
}

func paging(r *http.Request) (offset, limit int, err error) {
	q := r.URL.Query()
	offset, limit = 0, maxPage
	wrong := map[string]string{}
	for _, p := range []struct {
		name  string
		to    *int
		least int
		most  int
	}{{"offset", &offset, 0, 1 << 30}, {"limit", &limit, 1, maxPage}} {
		if !q.Has(p.name) {
			continue
		}
		n, convErr := strconv.Atoi(q.Get(p.name))
		if convErr != nil || n < p.least || n > p.most {
			wrong[p.name] = "Enter a whole number from " + strconv.Itoa(p.least) + " to " + strconv.Itoa(p.most) + "."
			continue
		}
		*p.to = n
	}
	if len(wrong) > 0 {
		return 0, 0, httpapi.Invalid(wrong)
	}
	return offset, limit, nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	offset, limit, err := paging(r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	q := r.URL.Query()
	search := strings.ToLower(strings.TrimSpace(q.Get("search")))
	tableFilter := strings.TrimSpace(q.Get("table"))
	var tableID *int
	if tableFilter != "" {
		t := c.Table(tableFilter)
		if t == nil {
			httpapi.JSON(w, http.StatusOK, map[string]any{"flows": []Summary{}, "total": 0})
			return nil
		}
		tableID = &t.ID
	}

	rows, err := s.Tables.DB.Query(r.Context(), `SELECT replace(id::text, '-', ''), name, description, table_id, trigger_event, trigger_condition, steps, active, revision, updated_at
		FROM flows WHERE ($1::int IS NULL OR table_id = $1) ORDER BY lower(name), id`, tableID)
	if err != nil {
		return err
	}
	defer rows.Close()

	found := []Summary{}
	total := 0
	for rows.Next() {
		var item Summary
		var tid int
		var raw []byte
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &tid, &item.TriggerEvent, &item.TriggerCondition, &raw, &item.Active, &item.Revision, &item.UpdatedAt); err != nil {
			return err
		}
		if t := c.OfID(tid); t != nil {
			item.Table, item.TableLabel = t.Name, t.Label
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(item.Name), search) &&
			!strings.Contains(strings.ToLower(item.Table), search) &&
			!strings.Contains(strings.ToLower(item.TableLabel), search) {
			continue
		}
		if total >= offset && len(found) < limit {
			var steps []Step
			if err := json.Unmarshal(raw, &steps); err != nil {
				return err
			}
			item.StepCount = countSteps(steps)
			found = append(found, item)
		}
		total++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"flows": found, "total": total})
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[FlowInput](w, r)
	if err != nil {
		return err
	}
	flow, err := s.Create(r.Context(), u.Email, in)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, flow)
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		return errNoFlow
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var flow Flow
	err = pgx.BeginTxFunc(r.Context(), s.Tables.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		flow, err = loadFlow(r.Context(), tx, c, id, false)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, flow)
	return nil
}

func (s *Service) update(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[FlowInput](w, r)
	if err != nil {
		return err
	}
	flow, err := s.Update(r.Context(), u.Email, r.PathValue("id"), in)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, flow)
	return nil
}

func (s *Service) delete(w http.ResponseWriter, r *http.Request, u auth.User) error {
	if err := s.Delete(r.Context(), u.Email, r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) listRuns(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		return errNoFlow
	}
	offset, limit, err := paging(r)
	if err != nil {
		return err
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !slices.Contains([]string{StatusRunning, StatusWaiting, StatusCompleted, StatusFailed, StatusCancelled}, status) {
		return httpapi.Invalid(map[string]string{"status": "Choose running, waiting, completed, failed or cancelled."})
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var flowName string
	if err := s.Tables.DB.QueryRow(r.Context(), "SELECT name FROM flows WHERE id = $1::uuid", id).Scan(&flowName); errors.Is(err, pgx.ErrNoRows) {
		return errNoFlow
	} else if err != nil {
		return err
	}
	var total int
	if err := s.Tables.DB.QueryRow(r.Context(), "SELECT count(*) FROM flow_runs WHERE flow_id = $1::uuid AND ($2 = '' OR status = $2)", id, status).Scan(&total); err != nil {
		return err
	}
	rows, err := s.Tables.DB.Query(r.Context(), `SELECT replace(id::text, '-', ''), replace(flow_id::text, '-', ''), flow_revision,
		table_id, replace(record_id::text, '-', ''), status, waiting_kind, waiting_step_id, waiting_condition,
		coalesce(replace(waiting_task_id::text, '-', ''), ''), resume_at, last_approval, last_task_state,
		steps_executed, triggered_by, error_message, started_at, updated_at, finished_at
		FROM flow_runs WHERE flow_id = $1::uuid AND ($2 = '' OR status = $2)
		ORDER BY id DESC LIMIT $3 OFFSET $4`, id, status, limit, offset)
	if err != nil {
		return err
	}
	defer rows.Close()
	runs := []RunSummary{}
	for rows.Next() {
		var rs RunSummary
		var tid int
		if err := rows.Scan(&rs.ID, &rs.FlowID, &rs.FlowRevision, &tid, &rs.RecordID, &rs.Status, &rs.WaitingKind,
			&rs.WaitingStepID, &rs.WaitingCondition, &rs.WaitingTaskID, &rs.ResumeAt, &rs.LastApproval,
			&rs.LastTaskState, &rs.StepsExecuted, &rs.TriggeredBy, &rs.ErrorMessage, &rs.StartedAt, &rs.UpdatedAt, &rs.FinishedAt); err != nil {
			return err
		}
		rs.FlowName = flowName
		if t := c.OfID(tid); t != nil {
			rs.Table = t.Name
		}
		runs = append(runs, rs)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"runs": runs, "total": total})
	return nil
}

// GetRun returns one flow run with its full step execution audit log.
func (s *Service) GetRun(ctx context.Context, runID string) (Run, error) {
	if !validID.MatchString(runID) {
		return Run{}, errNoRun
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return Run{}, err
	}
	var out Run
	var tid int
	err = s.Tables.DB.QueryRow(ctx, `SELECT replace(r.id::text, '-', ''), replace(r.flow_id::text, '-', ''), f.name, r.flow_revision,
		r.table_id, replace(r.record_id::text, '-', ''), r.status, r.waiting_kind, r.waiting_step_id, r.waiting_condition,
		coalesce(replace(r.waiting_task_id::text, '-', ''), ''), r.resume_at, r.last_approval, r.last_task_state,
		r.steps_executed, r.triggered_by, r.error_message, r.started_at, r.updated_at, r.finished_at
		FROM flow_runs r JOIN flows f ON f.id = r.flow_id WHERE r.id = $1::uuid`, runID).
		Scan(&out.ID, &out.FlowID, &out.FlowName, &out.FlowRevision, &tid, &out.RecordID, &out.Status, &out.WaitingKind,
			&out.WaitingStepID, &out.WaitingCondition, &out.WaitingTaskID, &out.ResumeAt, &out.LastApproval,
			&out.LastTaskState, &out.StepsExecuted, &out.TriggeredBy, &out.ErrorMessage, &out.StartedAt, &out.UpdatedAt, &out.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, errNoRun
	} else if err != nil {
		return out, err
	}
	if t := c.OfID(tid); t != nil {
		out.Table = t.Name
	}
	rows, err := s.Tables.DB.Query(ctx, `SELECT id, step_id, step_name, step_kind, status, detail, at
		FROM flow_run_steps WHERE run_id = $1::uuid ORDER BY id`, runID)
	if err != nil {
		return out, err
	}
	out.Steps, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RunStep])
	if out.Steps == nil {
		out.Steps = []RunStep{}
	}
	return out, err
}

func (s *Service) getRun(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	run, err := s.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, run)
	return nil
}

func (s *Service) cancelRun(w http.ResponseWriter, r *http.Request, u auth.User) error {
	run, err := s.CancelRun(r.Context(), u.Email, r.PathValue("id"))
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, run)
	return nil
}
