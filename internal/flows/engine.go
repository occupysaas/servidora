package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

type flowDepthKey struct{}

func flowDepth(ctx context.Context) int {
	if n, ok := ctx.Value(flowDepthKey{}).(int); ok {
		return n
	}
	return 0
}

func withFlowDepth(ctx context.Context, depth int) context.Context {
	return context.WithValue(ctx, flowDepthKey{}, depth)
}

func systemPerson(by string) access.Person {
	p := access.System
	if by != "" {
		p.Email = by
	}
	return p
}

// stepRef locates a nested step list inside a condition step.
type stepRef struct {
	Index  int    `json:"index"`
	Branch string `json:"branch"` // "then" or "else"
}

// frame is one execution level on the durable cursor stack.
type frame struct {
	Path  []stepRef `json:"path,omitempty"`
	Index int       `json:"index"`
}

func resolveList(root []Step, path []stepRef) ([]Step, error) {
	cur := root
	for _, ref := range path {
		if ref.Index < 0 || ref.Index >= len(cur) {
			return nil, fmt.Errorf("invalid flow cursor index %d", ref.Index)
		}
		step := cur[ref.Index]
		switch ref.Branch {
		case "then":
			cur = step.ThenSteps
		case "else":
			cur = step.ElseSteps
		default:
			return nil, fmt.Errorf("invalid flow cursor branch %q", ref.Branch)
		}
	}
	return cur, nil
}

var templateToken = regexp.MustCompile(`\{\{([a-z0-9_.]+)\}\}`)

// extractTemplateFields returns all {{field}} names referenced in texts.
func extractTemplateFields(texts ...string) []string {
	var names []string
	for _, text := range texts {
		for _, m := range templateToken.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
	}
	return names
}

// interpolateTemplate replaces {{field}} tokens using values; unknown fields
// become empty strings. No expressions or scripting are evaluated.
func interpolateTemplate(text string, values map[string]string) string {
	return templateToken.ReplaceAllStringFunc(text, func(match string) string {
		key := match[2 : len(match)-2]
		return values[key]
	})
}

type runState struct {
	id              string
	flowID          string
	tableID         int
	recordID        string
	status          string
	steps           []Step
	cursor          []frame
	waitingKind     string
	waitingStepID   string
	waitingCond     string
	waitingRoundID  string
	waitingTaskID   string
	waitingOnReject string
	resumeAt        *time.Time
	lastApproval    string
	lastTaskState   string
	stepsExecuted   int
	triggeredBy     string
	triggeredByID   string
}

// lockRun locks the record of a run and then the run. Everything takes these
// locks in this order: a change of the record first, then an approval round, then
// the run. So nobody changes the record while the run looks at it.
func lockRun(ctx context.Context, tx pgx.Tx, c *tables.Catalog, runID string) (*runState, error) {
	var tableID int
	var recordID string
	err := tx.QueryRow(ctx, "SELECT table_id, replace(record_id::text, '-', '') FROM flow_runs WHERE id = $1::uuid", runID).Scan(&tableID, &recordID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRun
	} else if err != nil {
		return nil, err
	}
	if t := c.OfID(tableID); t != nil {
		if _, err := records.Lock(ctx, tx, t, recordID); err != nil {
			return nil, err
		}
	}
	return loadRunForUpdate(ctx, tx, runID)
}

func loadRunForUpdate(ctx context.Context, tx pgx.Tx, runID string) (*runState, error) {
	var r runState
	var rawSteps, rawCursor []byte
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), replace(flow_id::text, '-', ''), table_id, replace(record_id::text, '-', ''),
		status, steps_snapshot, cursor, waiting_kind, waiting_step_id, waiting_condition,
		coalesce(waiting_round_id::text, ''), coalesce(replace(waiting_task_id::text, '-', ''), ''),
		waiting_on_reject, resume_at, last_approval, last_task_state, steps_executed, triggered_by,
		coalesce(replace(triggered_by_id::text, '-', ''), '')
		FROM flow_runs WHERE id = $1::uuid FOR UPDATE`, runID).
		Scan(&r.id, &r.flowID, &r.tableID, &r.recordID, &r.status, &rawSteps, &rawCursor,
			&r.waitingKind, &r.waitingStepID, &r.waitingCond, &r.waitingRoundID, &r.waitingTaskID,
			&r.waitingOnReject, &r.resumeAt, &r.lastApproval, &r.lastTaskState, &r.stepsExecuted,
			&r.triggeredBy, &r.triggeredByID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRun
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(rawSteps, &r.steps); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(rawCursor, &r.cursor); err != nil {
		return nil, err
	}
	return &r, nil
}

func saveRun(ctx context.Context, tx pgx.Tx, r *runState, errMsg string) error {
	cursorJSON, err := json.Marshal(r.cursor)
	if err != nil {
		return err
	}
	var finished *time.Time
	if r.status == StatusCompleted || r.status == StatusFailed || r.status == StatusCancelled {
		now := time.Now().UTC().Truncate(time.Second)
		finished = &now
	}
	_, err = tx.Exec(ctx, `UPDATE flow_runs
		SET status = $2, cursor = $3::text::jsonb, waiting_kind = $4, waiting_step_id = $5,
		    waiting_condition = $6, waiting_round_id = nullif($7, '')::uuid,
		    waiting_task_id = nullif($8, '')::uuid, waiting_on_reject = $9,
		    resume_at = $10, last_approval = $11, last_task_state = $12,
		    steps_executed = $13, error_message = $14,
		    updated_at = greatest(updated_at, date_trunc('second', clock_timestamp())),
		    finished_at = coalesce($15, finished_at)
		WHERE id = $1::uuid`,
		r.id, r.status, string(cursorJSON), r.waitingKind, r.waitingStepID,
		r.waitingCond, r.waitingRoundID, r.waitingTaskID, r.waitingOnReject,
		r.resumeAt, r.lastApproval, r.lastTaskState, r.stepsExecuted, errMsg, finished)
	return err
}

func logStep(ctx context.Context, tx pgx.Tx, runID, stepID, stepName, stepKind, status string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	data, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO flow_run_steps (run_id, step_id, step_name, step_kind, status, detail)
		VALUES ($1::uuid, $2, $3, $4, $5, $6::text::jsonb)`,
		runID, stepID, stepName, stepKind, status, string(data))
	return err
}

// AfterChange resumes waiting flow runs and triggers matching active flows
// inside the same transaction as the record write.
func (s *Service) AfterChange(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, isNew bool, p access.Person) error {
	if t.Protected() || t.Chain()[0].Name == "sysapproval_approver" {
		return nil
	}
	own, err := records.Class(ctx, tx, c, t, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}

	// A run that this change lets finish doesn't start again because of it.
	rows, err := tx.Query(ctx, "SELECT replace(flow_id::text, '-', '') FROM flow_runs WHERE record_id = $1::uuid AND status IN ('running', 'waiting')", id)
	if err != nil {
		return err
	}
	busy, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}

	// 1. Resume any runs waiting on a condition for this record.
	if err := s.resumeConditionWaits(ctx, tx, c, own, id, p); err != nil {
		return err
	}

	// 2. If this is a closed task, resume any runs waiting on this task.
	if own.Chain()[0].Name == "task" {
		if err := s.resumeTaskWaits(ctx, tx, c, id, p); err != nil {
			return err
		}
	}

	// 3. Trigger matching active flows attached to own or any parent table in its chain.
	event := TriggerUpdate
	if isNew {
		event = TriggerCreate
	}
	chainIDs := make([]int, len(own.Chain()))
	for i, level := range own.Chain() {
		chainIDs[i] = level.ID
	}
	rows, err = tx.Query(ctx, `SELECT replace(id::text, '-', ''), name, trigger_condition, steps, revision
		FROM flows WHERE active AND table_id = ANY($1) AND trigger_event IN ($2, 'both') ORDER BY id`, chainIDs, event)
	if err != nil {
		return err
	}
	type candidate struct {
		ID, Name, Condition string
		Steps               []byte
		Revision            int
	}
	candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return err
	}
	depth := flowDepth(ctx)
	for _, f := range candidates {
		if slices.Contains(busy, f.ID) {
			continue
		}
		fits, err := records.MatchesCondition(ctx, tx, c, own, id, f.Condition, p)
		if err != nil {
			slog.Warn("flow trigger condition failed", "flow", f.ID, "error", err)
			continue
		}
		if !fits {
			continue
		}
		var activeExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM flow_runs WHERE flow_id = $1::uuid AND record_id = $2::uuid AND status IN ('running', 'waiting'))`, f.ID, id).Scan(&activeExists); err != nil {
			return err
		}
		if activeExists {
			continue
		}
		if depth >= maxFlowDepth {
			msg := fmt.Sprintf("Flow stopped after reaching the maximum nesting depth (%d) to prevent a cycle.", maxFlowDepth)
			var runID string
			if err := tx.QueryRow(ctx, `INSERT INTO flow_runs (flow_id, flow_revision, table_id, record_id, status, steps_snapshot, cursor, triggered_by, triggered_by_id, error_message, finished_at)
				VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6::text::jsonb, '[]'::jsonb, $7, nullif($8, '')::uuid, $9, date_trunc('second', now()))
				RETURNING replace(id::text, '-', '')`,
				f.ID, f.Revision, own.ID, id, StatusFailed, string(f.Steps), p.Email, p.ID, msg).Scan(&runID); err != nil {
				return err
			}
			if err := logStep(ctx, tx, runID, "trigger", f.Name, "trigger", StatusFailed, map[string]any{"error": msg, "depth": depth}); err != nil {
				return err
			}
			continue
		}
		cursorJSON, _ := json.Marshal([]frame{{Index: 0}})
		var runID string
		if err := tx.QueryRow(ctx, `INSERT INTO flow_runs (flow_id, flow_revision, table_id, record_id, status, steps_snapshot, cursor, triggered_by, triggered_by_id)
			VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6::text::jsonb, $7::text::jsonb, $8, nullif($9, '')::uuid)
			RETURNING replace(id::text, '-', '')`,
			f.ID, f.Revision, own.ID, id, StatusRunning, string(f.Steps), string(cursorJSON), p.Email, p.ID).Scan(&runID); err != nil {
			return err
		}
		if err := s.advance(withFlowDepth(ctx, depth+1), tx, c, runID, p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resumeConditionWaits(ctx context.Context, tx pgx.Tx, c *tables.Catalog, own *tables.Table, id string, p access.Person) error {
	rows, err := tx.Query(ctx, `SELECT replace(id::text, '-', ''), waiting_condition, waiting_step_id
		FROM flow_runs WHERE record_id = $1::uuid AND status = 'waiting' AND waiting_kind = 'condition' ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	type waiter struct{ ID, Cond, StepID string }
	waiters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waiter])
	if err != nil {
		return err
	}
	for _, w := range waiters {
		fits, err := records.MatchesCondition(ctx, tx, c, own, id, w.Cond, p)
		if err != nil {
			slog.Warn("flow wait condition failed", "run", w.ID, "error", err)
			continue
		}
		if !fits {
			continue
		}
		r, err := loadRunForUpdate(ctx, tx, w.ID)
		if err != nil {
			return err
		}
		if r.status != StatusWaiting || r.waitingKind != WaitCondition {
			continue
		}
		r.status = StatusRunning
		r.waitingKind, r.waitingStepID, r.waitingCond = "", "", ""
		if err := saveRun(ctx, tx, r, ""); err != nil {
			return err
		}
		if err := logStep(ctx, tx, r.id, w.StepID, findStepName(r.steps, w.StepID), StepWait, StatusCompleted, map[string]any{"waitKind": WaitCondition, "resumedBy": p.Email}); err != nil {
			return err
		}
		if err := s.advance(withFlowDepth(ctx, flowDepth(ctx)+1), tx, c, r.id, p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resumeTaskWaits(ctx context.Context, tx pgx.Tx, c *tables.Catalog, taskID string, p access.Person) error {
	var state string
	var active bool
	if err := tx.QueryRow(ctx, "SELECT coalesce(state, ''), active FROM records.task WHERE id = $1::uuid", taskID).Scan(&state, &active); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if active && state != "3" && state != "4" {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT replace(id::text, '-', ''), waiting_step_id
		FROM flow_runs WHERE waiting_task_id = $1::uuid AND status = 'waiting' AND waiting_kind = 'task' ORDER BY id`, taskID)
	if err != nil {
		return err
	}
	type waiter struct{ ID, StepID string }
	waiters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waiter])
	if err != nil {
		return err
	}
	for _, w := range waiters {
		r, err := lockRun(ctx, tx, c, w.ID)
		if errors.Is(err, errNoRun) {
			continue // its flow was deleted meanwhile
		} else if err != nil {
			return err
		}
		if r.status != StatusWaiting || r.waitingKind != "task" || r.waitingTaskID != taskID {
			continue
		}
		r.status = StatusRunning
		r.lastTaskState = state
		r.waitingKind, r.waitingStepID, r.waitingTaskID = "", "", ""
		if err := saveRun(ctx, tx, r, ""); err != nil {
			return err
		}
		if err := logStep(ctx, tx, r.id, w.StepID, findStepName(r.steps, w.StepID), StepCreateTask, StatusCompleted, map[string]any{"taskId": taskID, "taskState": state}); err != nil {
			return err
		}
		if err := s.advance(withFlowDepth(ctx, flowDepth(ctx)+1), tx, c, r.id, p); err != nil {
			return err
		}
	}
	return nil
}

// Settled resumes the flow run that waits for an approval round.
func (s *Service) Settled(ctx context.Context, tx pgx.Tx, c *tables.Catalog, round string, approved bool, p access.Person) error {
	var runID string
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', '') FROM flow_runs
		WHERE waiting_round_id = $1::uuid AND status = 'waiting' AND waiting_kind = 'approval' FOR UPDATE`, round).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	r, err := loadRunForUpdate(ctx, tx, runID)
	if err != nil {
		return err
	}
	outcome := approvals.Rejected
	if approved {
		outcome = approvals.Approved
	}
	stepID := r.waitingStepID
	onReject := r.waitingOnReject
	r.lastApproval = outcome
	r.waitingKind, r.waitingStepID, r.waitingRoundID, r.waitingOnReject = "", "", "", ""
	if err := logStep(ctx, tx, r.id, stepID, findStepName(r.steps, stepID), StepApproval, StatusCompleted, map[string]any{
		"outcome": outcome, "decidedBy": p.Email,
	}); err != nil {
		return err
	}
	if !approved && onReject != RejectContinue {
		r.status = StatusCompleted
		r.cursor = []frame{}
		return saveRun(ctx, tx, r, "")
	}
	r.status = StatusRunning
	if err := saveRun(ctx, tx, r, ""); err != nil {
		return err
	}
	return s.advance(withFlowDepth(ctx, flowDepth(ctx)+1), tx, c, r.id, p)
}

// Describe adds the name of the flow that asks in a round, if one does.
func (s *Service) Describe(ctx context.Context, tx pgx.Tx, round string, about *approvals.Subject) error {
	var flowName string
	err := tx.QueryRow(ctx, "SELECT f.name FROM flow_runs r JOIN flows f ON f.id = r.flow_id WHERE r.waiting_round_id = nullif($1, '')::uuid LIMIT 1", round).Scan(&flowName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	about.Facts = append(about.Facts, approvals.Fact{Label: "Flow", Type: tables.Text, Value: flowName})
	return nil
}

// Gone ends the runs of records that are about to be deleted.
func (s *Service) Gone(ctx context.Context, tx pgx.Tx, ids []string) error {
	_, err := tx.Exec(ctx, `UPDATE flow_runs SET status = 'cancelled', cursor = '[]', waiting_kind = '', waiting_step_id = '', waiting_condition = '',
		waiting_round_id = NULL, waiting_task_id = NULL, waiting_on_reject = '', resume_at = NULL, error_message = 'Trigger record was deleted.',
		updated_at = date_trunc('second', clock_timestamp()), finished_at = date_trunc('second', clock_timestamp())
		WHERE record_id = ANY($1::text[]::uuid[]) AND status IN ('running', 'waiting')`, ids)
	return err
}

// CancelRun cancels a waiting flow run and any open approval round it started.
func (s *Service) CancelRun(ctx context.Context, by, runID string) (Run, error) {
	if !validID.MatchString(runID) {
		return Run{}, errNoRun
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return Run{}, err
	}
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		r, err := lockRun(ctx, tx, c, runID)
		if err != nil {
			return err
		}
		if r.status != StatusWaiting && r.status != StatusRunning {
			return httpapi.Fail(http.StatusConflict, "Only a running or waiting flow run can be cancelled.")
		}
		if r.waitingKind == "approval" && s.Approvals != nil {
			if err := s.Approvals.CancelRound(ctx, tx, c, r.waitingRoundID, systemPerson(by)); err != nil {
				return err
			}
		}
		stepID := r.waitingStepID
		r.status = StatusCancelled
		r.cursor = []frame{}
		r.waitingKind, r.waitingStepID, r.waitingCond, r.waitingRoundID, r.waitingTaskID, r.waitingOnReject, r.resumeAt = "", "", "", "", "", "", nil
		if err := saveRun(ctx, tx, r, "Cancelled by "+by+"."); err != nil {
			return err
		}
		return logStep(ctx, tx, r.id, stepID, findStepName(r.steps, stepID), "cancel", StatusCancelled, map[string]any{"by": by})
	})
	if err != nil {
		return Run{}, err
	}
	return s.GetRun(ctx, runID)
}

// ResumeDue resumes all duration-waiting flow runs whose resume_at has passed.
// Safe to call concurrently from multiple servers and directly from tests.
func (s *Service) ResumeDue(ctx context.Context) (int, error) {
	resumed := 0
	for {
		did, err := s.resumeOneDue(ctx)
		if err != nil {
			return resumed, err
		}
		if !did {
			return resumed, nil
		}
		resumed++
	}
}

func (s *Service) resumeOneDue(ctx context.Context) (bool, error) {
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return false, err
	}
	did := false
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		var runID string
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', '') FROM flow_runs
			WHERE status = 'waiting' AND (waiting_kind = 'duration' AND resume_at <= now() OR waiting_kind = 'task' AND waiting_task_id IS NULL)
			ORDER BY resume_at, id LIMIT 1`).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		did = true
		r, err := lockRun(ctx, tx, c, runID)
		if errors.Is(err, errNoRun) {
			return nil // its flow was deleted meanwhile
		} else if err != nil {
			return err
		}
		// Another server or a person may have been first.
		if due := r.waitingKind == WaitDuration && r.resumeAt != nil && !r.resumeAt.After(time.Now()) || r.waitingKind == "task" && r.waitingTaskID == ""; r.status != StatusWaiting || !due {
			return nil
		}
		p := systemPerson(r.triggeredBy)
		if r.triggeredByID != "" {
			var u auth.User
			if err := tx.QueryRow(ctx, "SELECT replace(id::text, '-', ''), email, name, administrator FROM users WHERE id = $1::uuid AND active", r.triggeredByID).
				Scan(&u.ID, &u.Email, &u.Name, &u.Administrator); err == nil {
				if p, err = access.Load(ctx, tx, u); err != nil {
					return err
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		stepID, kind, detail := r.waitingStepID, StepWait, map[string]any{"waitKind": WaitDuration}
		if r.waitingKind == "task" {
			// Someone deleted the task, so nothing is left to wait for.
			kind, detail, r.lastTaskState = StepCreateTask, map[string]any{"taskState": taskDeleted}, taskDeleted
		}
		r.waitingKind, r.waitingStepID, r.resumeAt = "", "", nil
		t := c.OfID(r.tableID)
		if t == nil {
			r.status = StatusCancelled
			r.cursor = []frame{}
			return saveRun(ctx, tx, r, "The table no longer exists.")
		}
		exists, err := records.WithID(ctx, tx, t, r.recordID)
		if err != nil {
			return err
		}
		if !exists {
			r.status = StatusCancelled
			r.cursor = []frame{}
			if err := logStep(ctx, tx, r.id, stepID, findStepName(r.steps, stepID), kind, StatusCancelled, map[string]any{"reason": "Trigger record was deleted."}); err != nil {
				return err
			}
			return saveRun(ctx, tx, r, "Trigger record was deleted.")
		}
		r.status = StatusRunning
		if err := saveRun(ctx, tx, r, ""); err != nil {
			return err
		}
		if err := logStep(ctx, tx, r.id, stepID, findStepName(r.steps, stepID), kind, StatusCompleted, detail); err != nil {
			return err
		}
		return s.advance(withFlowDepth(ctx, 1), tx, c, r.id, p)
	})
	return did, err
}

// Run goes on with runs whose time has come, until ctx ends. Several servers can
// do it safely.
func (s *Service) Run(ctx context.Context) {
	every := time.NewTicker(5 * time.Second)
	defer every.Stop()
	for {
		if _, err := s.ResumeDue(ctx); err != nil && ctx.Err() == nil {
			slog.Error("resume waiting flows", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// advance steps a running flow forward until it completes, pauses on a wait /
// approval / task, or fails safely inside a savepoint.
func (s *Service) advance(ctx context.Context, tx pgx.Tx, c *tables.Catalog, runID string, p access.Person) error {
	r, err := loadRunForUpdate(ctx, tx, runID)
	if err != nil {
		return err
	}
	if r.status != StatusRunning {
		return nil
	}
	t := c.OfID(r.tableID)
	if t == nil {
		r.status = StatusFailed
		r.cursor = []frame{}
		return saveRun(ctx, tx, r, "The table no longer exists.")
	}
	exists, err := records.WithID(ctx, tx, t, r.recordID)
	if err != nil {
		return err
	}
	if !exists {
		r.status = StatusCancelled
		r.cursor = []frame{}
		return saveRun(ctx, tx, r, "Trigger record was deleted.")
	}
	own, err := records.Class(ctx, tx, c, t, r.recordID)
	if err != nil {
		return err
	}

	failRun := func(step *Step, cause error) error {
		msg := cause.Error()
		r.status = StatusFailed
		r.cursor = []frame{}
		r.waitingKind, r.waitingStepID, r.waitingCond, r.waitingRoundID, r.waitingTaskID, r.waitingOnReject, r.resumeAt = "", "", "", "", "", "", nil
		if step != nil {
			if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusFailed, map[string]any{"error": msg}); err != nil {
				return err
			}
		}
		return saveRun(ctx, tx, r, msg)
	}

	for len(r.cursor) > 0 {
		top := r.cursor[len(r.cursor)-1]
		r.cursor = r.cursor[:len(r.cursor)-1]

		list, err := resolveList(r.steps, top.Path)
		if err != nil {
			return failRun(nil, err)
		}
		if top.Index >= len(list) {
			continue
		}

		r.stepsExecuted++
		if r.stepsExecuted > maxStepsExecuted {
			return failRun(nil, fmt.Errorf("flow stopped after exceeding the step limit (%d)", maxStepsExecuted))
		}

		if records.Spend(tx) > maxChain {
			return failRun(nil, fmt.Errorf("flow stopped because one change led to more than %d steps", maxChain))
		}

		step := list[top.Index]
		// Push continuation for the next step in this block.
		r.cursor = append(r.cursor, frame{Path: top.Path, Index: top.Index + 1})

		// Execute step inside a savepoint so a step-level error never corrupts the
		// triggering record transaction and is cleanly recorded in flow_run_steps.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		paused, nextFrame, stepErr := s.execStep(ctx, sp, c, own, r, step, p)
		if stepErr != nil {
			if err := sp.Rollback(ctx); err != nil {
				return err
			}
			// Nothing is wrong with the flow then. The whole change is tried again.
			var pg *pgconn.PgError
			if ctx.Err() != nil || errors.As(stepErr, &pg) && (pg.Code == "40P01" || pg.Code == "40001") {
				return stepErr
			}
			return failRun(&step, stepErr)
		}
		if err := sp.Commit(ctx); err != nil {
			return err
		}
		if nextFrame != nil {
			r.cursor = append(r.cursor, *nextFrame)
		}
		if paused {
			if err := saveRun(ctx, tx, r, ""); err != nil {
				return err
			}
			return records.Follow(ctx, tx)
		}
		if step.Kind == StepUpdateRecord || step.Kind == StepCreateTask {
			if err := saveRun(ctx, tx, r, ""); err != nil {
				return err
			}
			if err := records.Follow(ctx, tx); err != nil {
				return err
			}
		}
	}

	r.status = StatusCompleted
	r.waitingKind, r.waitingStepID, r.waitingCond, r.waitingRoundID, r.waitingTaskID, r.waitingOnReject, r.resumeAt = "", "", "", "", "", "", nil
	return saveRun(ctx, tx, r, "")
}

func (s *Service) execStep(ctx context.Context, tx pgx.Tx, c *tables.Catalog, own *tables.Table, r *runState, step Step, p access.Person) (paused bool, next *frame, err error) {
	all := p.Unlimited()
	if all.Email == "" {
		all.Email = r.triggeredBy
	}
	switch step.Kind {
	case StepUpdateRecord:
		f := own.Field(step.Field)
		if f == nil {
			return false, nil, fmt.Errorf("field %q does not exist on %s", step.Field, own.Name)
		}
		val := step.Value
		switch {
		case val == tables.DefaultNow && f.Type == tables.DateTime:
			val = time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
		case val == tables.DefaultMe && f.Type == tables.Reference:
			val = p.ID
		}
		if _, err := s.Records.Step(ctx, tx, c, own, r.recordID, map[string]any{step.Field: val}, all); err != nil {
			return false, nil, err
		}
		if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusCompleted, map[string]any{"field": step.Field, "value": val}); err != nil {
			return false, nil, err
		}
		return false, nil, nil

	case StepCreateTask:
		targetName := step.TaskTable
		if targetName == "" {
			targetName = "task"
		}
		target := c.Table(targetName)
		if target == nil || target.Protected() || target.Chain()[0].Name != "task" {
			return false, nil, fmt.Errorf("invalid task table %q", targetName)
		}
		tokens := extractTemplateFields(step.ShortDescription, step.Description)
		vals, err := records.ReadValues(ctx, tx, c, own, r.recordID, tokens)
		if err != nil {
			return false, nil, err
		}
		shortDesc := interpolateTemplate(step.ShortDescription, vals)
		desc := interpolateTemplate(step.Description, vals)
		if len([]rune(shortDesc)) > maxShortDesc {
			shortDesc = string([]rune(shortDesc)[:maxShortDesc])
		}
		fields := map[string]any{"short_description": shortDesc}
		if desc != "" {
			fields["description"] = desc
		}
		if step.Priority != "" {
			fields["priority"] = step.Priority
		}
		if own.Chain()[0].Name == "task" {
			fields["parent"] = r.recordID
		}
		if step.AssignmentGroup != "" {
			if ok, err := records.Readable(ctx, tx, c, "sys_user_group", step.AssignmentGroup, all); err != nil {
				return false, nil, err
			} else if ok {
				fields["assignment_group"] = step.AssignmentGroup
			}
		}
		if step.AssignedTo != "" {
			if ok, err := records.Readable(ctx, tx, c, "sys_user", step.AssignedTo, all); err != nil {
				return false, nil, err
			} else if ok {
				fields["assigned_to"] = step.AssignedTo
			}
		}
		taskID, err := s.Records.Step(ctx, tx, c, target, "", fields, all)
		if err != nil {
			return false, nil, err
		}
		detail := map[string]any{"taskId": taskID, "taskTable": target.Name, "shortDescription": shortDesc, "waitForClose": step.WaitForClose}
		if step.WaitForClose {
			r.status = StatusWaiting
			r.waitingKind = "task"
			r.waitingStepID = step.ID
			r.waitingTaskID = taskID
			if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusWaiting, detail); err != nil {
				return false, nil, err
			}
			return true, nil, nil
		}
		if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusCompleted, detail); err != nil {
			return false, nil, err
		}
		return false, nil, nil

	case StepApproval:
		if s.Approvals == nil {
			return false, nil, errors.New("approvals service is not configured")
		}
		if own.Chain()[0].Name != "task" {
			return false, nil, errors.New("approval steps only work on tables that extend task")
		}
		if step.Approval == nil {
			return false, nil, errors.New("approval rule is missing")
		}
		by, person, err := approvalSubjectUsers(ctx, tx, r.recordID)
		if err != nil {
			return false, nil, err
		}
		roundID, err := s.Approvals.AskInFlow(ctx, tx, c, r.recordID, *step.Approval, by, person, all)
		if err != nil {
			return false, nil, err
		}
		onReject := step.OnReject
		if onReject == "" {
			onReject = RejectStop
		}
		r.status = StatusWaiting
		r.waitingKind = "approval"
		r.waitingStepID = step.ID
		r.waitingRoundID = roundID
		r.waitingOnReject = onReject
		if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusWaiting, map[string]any{
			"roundId": roundID, "who": step.Approval.Who, "onReject": onReject,
		}); err != nil {
			return false, nil, err
		}
		return true, nil, nil

	case StepCondition:
		var matched bool
		check := step.Check
		if check == "" {
			check = CheckRecord
		}
		switch check {
		case CheckLastApproval:
			matched = r.lastApproval == step.ApprovalOutcome
		default:
			matched, err = records.MatchesCondition(ctx, tx, c, own, r.recordID, step.Condition, p)
			if err != nil {
				return false, nil, err
			}
		}
		branch := "else"
		branchSteps := step.ElseSteps
		if matched {
			branch = "then"
			branchSteps = step.ThenSteps
		}
		if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusCompleted, map[string]any{
			"check": check, "matched": matched, "branch": branch,
		}); err != nil {
			return false, nil, err
		}
		if len(branchSteps) > 0 {
			// Parent continuation frame was already pushed as the top of r.cursor with Index = current + 1.
			parent := r.cursor[len(r.cursor)-1]
			childPath := append(slices.Clone(parent.Path), stepRef{Index: parent.Index - 1, Branch: branch})
			return false, &frame{Path: childPath, Index: 0}, nil
		}
		return false, nil, nil

	case StepWait:
		switch step.WaitKind {
		case WaitCondition:
			matched, err := records.MatchesCondition(ctx, tx, c, own, r.recordID, step.Condition, p)
			if err != nil {
				return false, nil, err
			}
			if matched {
				if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusCompleted, map[string]any{
					"waitKind": WaitCondition, "matchedImmediately": true,
				}); err != nil {
					return false, nil, err
				}
				return false, nil, nil
			}
			r.status = StatusWaiting
			r.waitingKind = WaitCondition
			r.waitingStepID = step.ID
			r.waitingCond = step.Condition
			if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusWaiting, map[string]any{
				"waitKind": WaitCondition, "condition": step.Condition,
			}); err != nil {
				return false, nil, err
			}
			return true, nil, nil

		case WaitDuration:
			var resumeAt time.Time
			if err := tx.QueryRow(ctx, "SELECT date_trunc('second', now()) + make_interval(mins => $1)", step.DurationMinutes).Scan(&resumeAt); err != nil {
				return false, nil, err
			}
			r.status = StatusWaiting
			r.waitingKind = WaitDuration
			r.waitingStepID = step.ID
			r.resumeAt = &resumeAt
			if err := logStep(ctx, tx, r.id, step.ID, step.Name, step.Kind, StatusWaiting, map[string]any{
				"waitKind": WaitDuration, "durationMinutes": step.DurationMinutes, "resumeAt": resumeAt.UTC().Format(time.RFC3339),
			}); err != nil {
				return false, nil, err
			}
			return true, nil, nil
		default:
			return false, nil, fmt.Errorf("unknown wait kind %q", step.WaitKind)
		}

	default:
		return false, nil, fmt.Errorf("unknown step kind %q", step.Kind)
	}
}

func approvalSubjectUsers(ctx context.Context, tx pgx.Tx, taskID string) (by, person string, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(replace(t.opened_by::text, '-', ''), ''),
		coalesce(
			replace(q.requested_for::text, '-', ''),
			replace(qr.requested_for::text, '-', ''),
			replace(ch.requested_by::text, '-', ''),
			replace(t.opened_by::text, '-', ''),
			''
		)
		FROM records.task t
		LEFT JOIN records.sc_req_item i ON i.id = t.id
		LEFT JOIN records.sc_request q ON q.id = i.request
		LEFT JOIN records.sc_request qr ON qr.id = t.id
		LEFT JOIN records.change_request ch ON ch.id = t.id
		WHERE t.id = $1::uuid`, taskID).Scan(&by, &person)
	return by, person, err
}

func findStepName(steps []Step, id string) string {
	if name := lookupStepName(steps, id); name != "" {
		return name
	}
	return id
}

func lookupStepName(steps []Step, id string) string {
	for _, s := range steps {
		if s.ID == id {
			return s.Name
		}
		if s.Kind == StepCondition {
			if name := lookupStepName(s.ThenSteps, id); name != "" {
				return name
			}
			if name := lookupStepName(s.ElseSteps, id); name != "" {
				return name
			}
		}
	}
	return ""
}
