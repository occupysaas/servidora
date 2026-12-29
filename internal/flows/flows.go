// Package flows provides a declarative, multi-step workflow engine built on
// Servidora's tables, encoded-query conditions, Q3 approvals, and tasks.
package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

// Trigger events.
const (
	TriggerCreate = "create"
	TriggerUpdate = "update"
	TriggerBoth   = "both"
)

// Declarative step kinds. Scripting is intentionally out of scope.
const (
	StepUpdateRecord = "update_record"
	StepCreateTask   = "create_task"
	StepApproval     = "approval"
	StepCondition    = "condition"
	StepWait         = "wait"
)

// Wait kinds, condition checks, and approval rejection behaviors.
const (
	WaitCondition = "condition"
	WaitDuration  = "duration"

	CheckRecord       = "record"
	CheckLastApproval = "last_approval"

	RejectStop     = "stop"
	RejectContinue = "continue"
)

// Flow run statuses.
const (
	StatusRunning   = "running"
	StatusWaiting   = "waiting"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// Guardrails for static definitions and runtime execution.
const (
	maxName            = 100
	maxDescription     = 1000
	maxCondition       = 2000
	maxShortDesc       = 255
	maxTaskDesc        = 4000
	maxStepID          = 64
	maxSteps           = 50
	maxNestDepth       = 5
	maxDurationMinutes = 365 * 24 * 60 // 1 year
	maxPage            = 100
	maxFlowDepth       = 5
	maxStepsExecuted   = 200
	// maxChain is how many steps of all flows together can follow from one change.
	maxChain = 1000
	// taskDeleted is the state of a task that a run waited for until someone deleted it.
	taskDeleted = "deleted"
)

var (
	validID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	validStep = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	errNoFlow = httpapi.Fail(http.StatusNotFound, "There is no such flow.")
	errNoRun  = httpapi.Fail(http.StatusNotFound, "There is no such flow run.")
	errStale  = httpapi.Fail(http.StatusConflict, "Someone else has changed this flow meanwhile. Reload it and try again.")
)

// Service manages flow definitions and executes them on record changes.
type Service struct {
	Tables    *tables.Service
	Auth      *auth.Service
	Approvals *approvals.Service
	Records   *records.Service
}

// Step is one declarative action, branch, wait, approval, or task in a flow.
type Step struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`

	// update_record
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`

	// create_task
	TaskTable           string `json:"taskTable,omitempty"`
	ShortDescription    string `json:"shortDescription,omitempty"`
	Description         string `json:"description,omitempty"`
	AssignmentGroup     string `json:"assignmentGroup,omitempty"`
	AssignmentGroupName string `json:"assignmentGroupName,omitempty"`
	AssignedTo          string `json:"assignedTo,omitempty"`
	AssignedToName      string `json:"assignedToName,omitempty"`
	Priority            string `json:"priority,omitempty"`
	WaitForClose        bool   `json:"waitForClose,omitempty"`

	// approval
	Approval *approvals.Rule `json:"approval,omitempty"`
	OnReject string          `json:"onReject,omitempty"`

	// condition & wait (condition)
	Check           string `json:"check,omitempty"`
	Condition       string `json:"condition,omitempty"`
	ApprovalOutcome string `json:"approvalOutcome,omitempty"`
	ThenSteps       []Step `json:"thenSteps,omitempty"`
	ElseSteps       []Step `json:"elseSteps,omitempty"`

	// wait
	WaitKind        string `json:"waitKind,omitempty"`
	DurationMinutes int    `json:"durationMinutes,omitempty"`
}

// Flow is a declarative workflow attached to a table.
type Flow struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	Table            string    `json:"table"`
	TableLabel       string    `json:"tableLabel,omitempty"`
	TriggerEvent     string    `json:"triggerEvent"`
	TriggerCondition string    `json:"triggerCondition,omitempty"`
	Steps            []Step    `json:"steps"`
	Active           bool      `json:"active"`
	Revision         int       `json:"revision"`
	CreatedAt        time.Time `json:"createdAt"`
	CreatedBy        string    `json:"createdBy"`
	UpdatedAt        time.Time `json:"updatedAt"`
	UpdatedBy        string    `json:"updatedBy"`
}

// Summary is one row in the flow list.
type Summary struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	Table            string    `json:"table"`
	TableLabel       string    `json:"tableLabel"`
	TriggerEvent     string    `json:"triggerEvent"`
	TriggerCondition string    `json:"triggerCondition,omitempty"`
	Active           bool      `json:"active"`
	StepCount        int       `json:"stepCount"`
	Revision         int       `json:"revision"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// RunSummary is one row in a flow's run list.
type RunSummary struct {
	ID               string     `json:"id"`
	FlowID           string     `json:"flowId"`
	FlowName         string     `json:"flowName"`
	FlowRevision     int        `json:"flowRevision"`
	Table            string     `json:"table"`
	RecordID         string     `json:"recordId"`
	Status           string     `json:"status"`
	WaitingKind      string     `json:"waitingKind,omitempty"`
	WaitingStepID    string     `json:"waitingStepId,omitempty"`
	WaitingCondition string     `json:"waitingCondition,omitempty"`
	WaitingTaskID    string     `json:"waitingTaskId,omitempty"`
	ResumeAt         *time.Time `json:"resumeAt,omitempty"`
	LastApproval     string     `json:"lastApproval,omitempty"`
	LastTaskState    string     `json:"lastTaskState,omitempty"`
	StepsExecuted    int        `json:"stepsExecuted"`
	TriggeredBy      string     `json:"triggeredBy"`
	ErrorMessage     string     `json:"errorMessage,omitempty"`
	StartedAt        time.Time  `json:"startedAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	FinishedAt       *time.Time `json:"finishedAt,omitempty"`
}

// RunStep is one entry in a flow run's audit log.
type RunStep struct {
	ID       int64           `json:"id"`
	StepID   string          `json:"stepId"`
	StepName string          `json:"stepName"`
	StepKind string          `json:"stepKind"`
	Status   string          `json:"status"`
	Detail   json.RawMessage `json:"detail"`
	At       time.Time       `json:"at"`
}

// Run is one flow execution with its step audit log.
type Run struct {
	RunSummary
	Steps []RunStep `json:"steps"`
}

// FlowInput is the payload for creating or updating a flow.
type FlowInput struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	Table            string `json:"table"`
	TriggerEvent     string `json:"triggerEvent"`
	TriggerCondition string `json:"triggerCondition"`
	Steps            []Step `json:"steps"`
	Active           *bool  `json:"active"`
	Revision         *int   `json:"revision,omitempty"`
}

// countSteps returns the total number of steps in a nested step tree.
func countSteps(steps []Step) int {
	total := 0
	for _, s := range steps {
		total++
		if s.Kind == StepCondition {
			total += countSteps(s.ThenSteps) + countSteps(s.ElseSteps)
		}
	}
	return total
}

type stepValidator struct {
	ctx   context.Context
	tx    pgx.Tx
	c     *tables.Catalog
	t     *tables.Table
	wrong map[string]string
	seen  map[string]bool
	total int
	seq   int
}

func (v *stepValidator) nextID() string {
	for {
		v.seq++
		id := fmt.Sprintf("step_%d", v.seq)
		if !v.seen[id] {
			return id
		}
	}
}

func (v *stepValidator) checkFlow(in *FlowInput) (*tables.Table, bool, error) {
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > maxName {
		v.wrong["name"] = fmt.Sprintf("Enter a name of 1 to %d characters.", maxName)
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > maxDescription {
		v.wrong["description"] = fmt.Sprintf("Enter at most %d characters.", maxDescription)
	}
	t := v.c.Table(in.Table)
	switch {
	case t == nil:
		v.wrong["table"] = "There is no such table."
	case t.Protected() || t.Chain()[0].Name == "sysapproval_approver":
		v.wrong["table"] = "This table can't have flows, because it decides who can do what."
	}
	if in.TriggerEvent == "" {
		in.TriggerEvent = TriggerCreate
	}
	if !slices.Contains([]string{TriggerCreate, TriggerUpdate, TriggerBoth}, in.TriggerEvent) {
		v.wrong["triggerEvent"] = "Choose create, update or both."
	}
	in.TriggerCondition = strings.TrimSpace(in.TriggerCondition)
	if len(in.TriggerCondition) > maxCondition {
		v.wrong["triggerCondition"] = fmt.Sprintf("Enter at most %d characters.", maxCondition)
	} else if t != nil && in.TriggerCondition != "" {
		if err := records.CheckCondition(v.c, t, in.TriggerCondition); err != nil {
			v.wrong["triggerCondition"] = err.Error()
		}
	}
	if in.Steps == nil {
		in.Steps = []Step{}
	}
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	v.t = t
	if t != nil {
		if err := v.checkSteps(in.Steps, "steps", 1); err != nil {
			return nil, false, err
		}
	}
	if len(v.wrong) > 0 {
		return nil, false, httpapi.Invalid(v.wrong)
	}
	return t, active, nil
}

func (v *stepValidator) checkSteps(steps []Step, prefix string, depth int) error {
	for i := range steps {
		v.total++
		if v.total > maxSteps {
			v.wrong[prefix] = fmt.Sprintf("A flow can't have more than %d steps.", maxSteps)
			return nil
		}
		if err := v.checkStep(&steps[i], fmt.Sprintf("%s.%d", prefix, i), depth); err != nil {
			return err
		}
	}
	return nil
}

func (v *stepValidator) checkStep(s *Step, at string, depth int) error {
	bad := func(part, msg string) { v.wrong[at+"."+part] = msg }
	s.ID = strings.TrimSpace(s.ID)
	if s.ID == "" {
		s.ID = v.nextID()
	} else if !validStep.MatchString(s.ID) {
		bad("id", fmt.Sprintf("Step ID must use letters, digits, - or _ (up to %d characters).", maxStepID))
	} else if v.seen[s.ID] {
		bad("id", "Each step must have a unique ID.")
	}
	v.seen[s.ID] = true

	s.Name = strings.TrimSpace(s.Name)
	if n := utf8.RuneCountInString(s.Name); n == 0 || n > maxName {
		bad("name", fmt.Sprintf("Enter a name of 1 to %d characters.", maxName))
	}

	// Clear unrelated fields so stored JSON is canonical.
	switch s.Kind {
	case StepUpdateRecord:
		s.TaskTable, s.ShortDescription, s.Description, s.AssignmentGroup, s.AssignmentGroupName, s.AssignedTo, s.AssignedToName, s.Priority, s.WaitForClose = "", "", "", "", "", "", "", "", false
		s.Approval, s.OnReject = nil, ""
		s.Check, s.Condition, s.ApprovalOutcome, s.ThenSteps, s.ElseSteps = "", "", "", nil, nil
		s.WaitKind, s.DurationMinutes = "", 0
		f := v.t.Field(s.Field)
		switch {
		case f == nil:
			bad("field", "The table has no field with this name.")
		case f.Type == tables.Journal:
			bad("field", "A flow step can't set a journal field directly.")
		case s.Value == "" && (f.Mandatory || f.Type == tables.YesNo):
			bad("value", "Enter a value.")
		case s.Value == "" || s.Value == tables.DefaultNow && f.Type == tables.DateTime || s.Value == tables.DefaultMe && f.Type == tables.Reference && f.Table == "sys_user":
		default:
			val, text := records.CheckValue(f, s.Value)
			if text != "" {
				bad("value", text)
			} else {
				s.Value = val
			}
		}

	case StepCreateTask:
		s.Field, s.Value = "", ""
		s.Approval, s.OnReject = nil, ""
		s.Check, s.Condition, s.ApprovalOutcome, s.ThenSteps, s.ElseSteps = "", "", "", nil, nil
		s.WaitKind, s.DurationMinutes = "", 0
		s.AssignmentGroupName, s.AssignedToName = "", ""
		if s.TaskTable == "" {
			s.TaskTable = "task"
		}
		target := v.c.Table(s.TaskTable)
		if target == nil || target.Protected() || target.Chain()[0].Name != "task" {
			bad("taskTable", "Choose task or a table that extends task.")
		}
		s.ShortDescription = strings.TrimSpace(s.ShortDescription)
		if n := utf8.RuneCountInString(s.ShortDescription); n == 0 || n > maxShortDesc {
			bad("shortDescription", fmt.Sprintf("Enter a short description of 1 to %d characters.", maxShortDesc))
		}
		s.Description = strings.TrimSpace(s.Description)
		if utf8.RuneCountInString(s.Description) > maxTaskDesc {
			bad("description", fmt.Sprintf("Enter at most %d characters.", maxTaskDesc))
		}
		if s.AssignmentGroup != "" {
			if !validID.MatchString(s.AssignmentGroup) {
				bad("assignmentGroup", "Choose an active group.")
			} else if v.tx != nil {
				var name string
				err := v.tx.QueryRow(v.ctx, "SELECT coalesce(name, '') FROM records.sys_user_group WHERE id = $1::uuid AND active", s.AssignmentGroup).Scan(&name)
				if errors.Is(err, pgx.ErrNoRows) {
					bad("assignmentGroup", "Choose an active group.")
				} else if err != nil {
					return err
				} else {
					s.AssignmentGroupName = name
				}
			}
		}
		if s.AssignedTo != "" {
			if !validID.MatchString(s.AssignedTo) {
				bad("assignedTo", "Choose someone active.")
			} else if v.tx != nil {
				var name string
				err := v.tx.QueryRow(v.ctx, "SELECT coalesce(name, '') FROM users WHERE id = $1::uuid AND active", s.AssignedTo).Scan(&name)
				if errors.Is(err, pgx.ErrNoRows) {
					bad("assignedTo", "Choose someone active.")
				} else if err != nil {
					return err
				} else {
					s.AssignedToName = name
				}
			}
		}
		if s.Priority != "" && target != nil {
			if pf := target.Field("priority"); pf != nil {
				val, text := records.CheckValue(pf, s.Priority)
				if text != "" {
					bad("priority", text)
				} else {
					s.Priority = val
				}
			}
		}

	case StepApproval:
		s.Field, s.Value = "", ""
		s.TaskTable, s.ShortDescription, s.Description, s.AssignmentGroup, s.AssignmentGroupName, s.AssignedTo, s.AssignedToName, s.Priority, s.WaitForClose = "", "", "", "", "", "", "", "", false
		s.Check, s.Condition, s.ApprovalOutcome, s.ThenSteps, s.ElseSteps = "", "", "", nil, nil
		s.WaitKind, s.DurationMinutes = "", 0
		if v.t.Chain()[0].Name != "task" {
			bad("kind", "Approval steps only work on tables that extend task.")
		}
		if s.OnReject == "" {
			s.OnReject = RejectStop
		}
		if !slices.Contains([]string{RejectStop, RejectContinue}, s.OnReject) {
			bad("onReject", "Choose stop or continue.")
		}
		if s.Approval == nil {
			bad("approval", "Choose who approves.")
		} else if v.tx != nil {
			if err := s.Approval.Check(v.ctx, v.tx); err != nil {
				var apiErr *httpapi.Error
				if errors.As(err, &apiErr) && len(apiErr.Fields) > 0 {
					for k, msg := range apiErr.Fields {
						bad("approval."+k, msg)
					}
				} else if errors.As(err, &apiErr) {
					bad("approval", apiErr.Message)
				} else {
					return err
				}
			}
		}

	case StepCondition:
		if depth > maxNestDepth {
			bad("kind", fmt.Sprintf("Conditions can be nested at most %d levels deep.", maxNestDepth))
			return nil
		}
		s.Field, s.Value = "", ""
		s.TaskTable, s.ShortDescription, s.Description, s.AssignmentGroup, s.AssignmentGroupName, s.AssignedTo, s.AssignedToName, s.Priority, s.WaitForClose = "", "", "", "", "", "", "", "", false
		s.Approval, s.OnReject = nil, ""
		s.WaitKind, s.DurationMinutes = "", 0
		if s.Check == "" {
			s.Check = CheckRecord
		}
		switch s.Check {
		case CheckRecord:
			s.ApprovalOutcome = ""
			s.Condition = strings.TrimSpace(s.Condition)
			if s.Condition == "" {
				bad("condition", "Enter a condition.")
			} else if len(s.Condition) > maxCondition {
				bad("condition", fmt.Sprintf("Enter at most %d characters.", maxCondition))
			} else if err := records.CheckCondition(v.c, v.t, s.Condition); err != nil {
				bad("condition", err.Error())
			}
		case CheckLastApproval:
			s.Condition = ""
			if !slices.Contains([]string{approvals.Approved, approvals.Rejected}, s.ApprovalOutcome) {
				bad("approvalOutcome", "Choose approved or rejected.")
			}
		default:
			bad("check", "Choose record or last_approval.")
		}
		if s.ThenSteps == nil {
			s.ThenSteps = []Step{}
		}
		if s.ElseSteps == nil {
			s.ElseSteps = []Step{}
		}
		if err := v.checkSteps(s.ThenSteps, at+".thenSteps", depth+1); err != nil {
			return err
		}
		if err := v.checkSteps(s.ElseSteps, at+".elseSteps", depth+1); err != nil {
			return err
		}

	case StepWait:
		s.Field, s.Value = "", ""
		s.TaskTable, s.ShortDescription, s.Description, s.AssignmentGroup, s.AssignmentGroupName, s.AssignedTo, s.AssignedToName, s.Priority, s.WaitForClose = "", "", "", "", "", "", "", "", false
		s.Approval, s.OnReject = nil, ""
		s.Check, s.ApprovalOutcome, s.ThenSteps, s.ElseSteps = "", "", nil, nil
		switch s.WaitKind {
		case WaitCondition:
			s.DurationMinutes = 0
			s.Condition = strings.TrimSpace(s.Condition)
			if s.Condition == "" {
				bad("condition", "Enter a condition to wait for.")
			} else if len(s.Condition) > maxCondition {
				bad("condition", fmt.Sprintf("Enter at most %d characters.", maxCondition))
			} else if err := records.CheckCondition(v.c, v.t, s.Condition); err != nil {
				bad("condition", err.Error())
			}
		case WaitDuration:
			s.Condition = ""
			if s.DurationMinutes < 1 || s.DurationMinutes > maxDurationMinutes {
				bad("durationMinutes", fmt.Sprintf("Enter a whole number from 1 to %d minutes.", maxDurationMinutes))
			}
		default:
			bad("waitKind", "Choose condition or duration.")
		}

	default:
		bad("kind", "Choose update_record, create_task, approval, condition or wait.")
	}
	return nil
}

// Create stores a validated flow definition and records it in the admin log.
func (s *Service) Create(ctx context.Context, by string, in FlowInput) (Flow, error) {
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return Flow{}, err
	}
	var out Flow
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		v := &stepValidator{ctx: ctx, tx: tx, c: c, wrong: map[string]string{}, seen: map[string]bool{}}
		t, active, err := v.checkFlow(&in)
		if err != nil {
			return err
		}
		stepsJSON, err := json.Marshal(in.Steps)
		if err != nil {
			return err
		}
		var id string
		err = tx.QueryRow(ctx, `INSERT INTO flows (name, description, table_id, trigger_event, trigger_condition, steps, active, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6::text::jsonb, $7, $8, $8)
			RETURNING replace(id::text, '-', ''), created_at, updated_at`,
			in.Name, in.Description, t.ID, in.TriggerEvent, in.TriggerCondition, string(stepsJSON), active, by).
			Scan(&id, &out.CreatedAt, &out.UpdatedAt)
		if err != nil {
			return err
		}
		out = Flow{
			ID: id, Name: in.Name, Description: in.Description, Table: t.Name, TableLabel: t.Label,
			TriggerEvent: in.TriggerEvent, TriggerCondition: in.TriggerCondition, Steps: in.Steps,
			Active: active, Revision: 1, CreatedAt: out.CreatedAt, CreatedBy: by, UpdatedAt: out.UpdatedAt, UpdatedBy: by,
		}
		return history.Log(ctx, tx, by, history.FlowCreated, t.Name, id, map[string]any{
			"name": out.Name, "new": out,
		})
	})
	return out, err
}

// Update replaces a flow definition with optimistic revision checks.
func (s *Service) Update(ctx context.Context, by, id string, in FlowInput) (Flow, error) {
	if !validID.MatchString(id) {
		return Flow{}, errNoFlow
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return Flow{}, err
	}
	var out Flow
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		old, err := loadFlow(ctx, tx, c, id, true)
		if err != nil {
			return err
		}
		if in.Revision != nil && *in.Revision != old.Revision {
			return errStale
		}
		v := &stepValidator{ctx: ctx, tx: tx, c: c, wrong: map[string]string{}, seen: map[string]bool{}}
		t, active, err := v.checkFlow(&in)
		if err != nil {
			return err
		}
		stepsJSON, err := json.Marshal(in.Steps)
		if err != nil {
			return err
		}
		var rev int
		var updatedAt time.Time
		err = tx.QueryRow(ctx, `UPDATE flows
			SET name = $2, description = $3, table_id = $4, trigger_event = $5, trigger_condition = $6,
			    steps = $7::text::jsonb, active = $8, revision = revision + 1,
			    updated_at = greatest(updated_at, date_trunc('second', clock_timestamp())), updated_by = $9
			WHERE id = $1::uuid
			RETURNING revision, updated_at`,
			id, in.Name, in.Description, t.ID, in.TriggerEvent, in.TriggerCondition, string(stepsJSON), active, by).
			Scan(&rev, &updatedAt)
		if err != nil {
			return err
		}
		out = Flow{
			ID: id, Name: in.Name, Description: in.Description, Table: t.Name, TableLabel: t.Label,
			TriggerEvent: in.TriggerEvent, TriggerCondition: in.TriggerCondition, Steps: in.Steps,
			Active: active, Revision: rev, CreatedAt: old.CreatedAt, CreatedBy: old.CreatedBy, UpdatedAt: updatedAt, UpdatedBy: by,
		}
		return history.Log(ctx, tx, by, history.FlowChanged, t.Name, id, map[string]any{
			"name": out.Name, "old": old, "new": out, "revision": rev,
		})
	})
	return out, err
}

// Delete removes a flow definition after cancelling any open approval rounds
// owned by its waiting runs.
func (s *Service) Delete(ctx context.Context, by, id string) error {
	if !validID.MatchString(id) {
		return errNoFlow
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	return records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		// The records first, like everything that ends a run.
		rows, err := tx.Query(ctx, "SELECT table_id, replace(record_id::text, '-', '') FROM flow_runs WHERE flow_id = $1::uuid AND status IN ('running', 'waiting') ORDER BY record_id", id)
		if err != nil {
			return err
		}
		type about struct {
			Table int
			ID    string
		}
		of, err := pgx.CollectRows(rows, pgx.RowToStructByPos[about])
		if err != nil {
			return err
		}
		for _, r := range of {
			if t := c.OfID(r.Table); t != nil {
				if _, err := records.Lock(ctx, tx, t, r.ID); err != nil {
					return err
				}
			}
		}
		// From now on, no run starts.
		old, err := loadFlow(ctx, tx, c, id, true)
		if err != nil {
			return err
		}
		if s.Approvals != nil {
			// All runs that go on, because one may start to ask right now.
			rows, err := tx.Query(ctx, "SELECT coalesce(waiting_round_id::text, '') FROM flow_runs WHERE flow_id = $1::uuid AND status IN ('running', 'waiting') ORDER BY id FOR UPDATE", id)
			if err != nil {
				return err
			}
			rounds, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, round := range rounds {
				if round == "" {
					continue
				}
				if err := s.Approvals.CancelRound(ctx, tx, c, round, systemPerson(by)); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM flows WHERE id = $1::uuid", id); err != nil {
			return err
		}
		return history.Log(ctx, tx, by, history.FlowDeleted, old.Table, id, map[string]any{
			"name": old.Name, "old": old,
		})
	})
}

func loadFlow(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, forUpdate bool) (Flow, error) {
	var f Flow
	var tableID int
	var raw []byte
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), name, description, table_id, trigger_event, trigger_condition,
		steps, active, revision, created_at, created_by, updated_at, updated_by
		FROM flows WHERE id = $1::uuid`+lock, id).
		Scan(&f.ID, &f.Name, &f.Description, &tableID, &f.TriggerEvent, &f.TriggerCondition,
			&raw, &f.Active, &f.Revision, &f.CreatedAt, &f.CreatedBy, &f.UpdatedAt, &f.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, errNoFlow
	} else if err != nil {
		return f, err
	}
	if t := c.OfID(tableID); t != nil {
		f.Table, f.TableLabel = t.Name, t.Label
	}
	if err := json.Unmarshal(raw, &f.Steps); err != nil {
		return f, err
	}
	if f.Steps == nil {
		f.Steps = []Step{}
	}
	return f, nil
}
