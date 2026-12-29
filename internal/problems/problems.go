// Package problems handles the problem lifecycle: propagating resolutions and
// workarounds to linked incidents while keeping problems ordinary records on
// the table engine.
package problems

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	problemTable  = "problem"
	incidentTable = "incident"
	changeTable   = "change_request"
)

// The states of a problem.
const (
	stateNew      = "101"
	stateAssess   = "102"
	stateRCA      = "103"
	stateFix      = "104"
	stateResolved = "106"
	stateClosed   = "107"
)

// Service handles problem workflow actions and incident propagation.
type Service struct {
	Tables *tables.Service
	Auth   *auth.Service
}

type problem struct {
	number         string
	state          string
	mirror         string // problem_state
	stage          string
	resolutionCode string
	fixNotes       string
	workaround     string
}

// settlesIncidents says whether incidents that wait for the problem are over with
// it. A duplicate or a cancelled one doesn't help their callers.
func settlesIncidents(resolutionCode string) bool {
	return resolutionCode != "duplicate" && resolutionCode != "canceled"
}

func isSolved(state string) bool {
	return state == stateResolved || state == stateClosed
}

// next returns the workflow states a person can move a problem to from state.
func next(state string) []string {
	switch state {
	case stateNew:
		return []string{stateAssess}
	case stateAssess:
		return []string{stateRCA, stateResolved}
	case stateRCA:
		return []string{stateFix, stateResolved}
	case stateFix:
		return []string{stateResolved}
	case stateResolved:
		return []string{stateClosed, stateAssess}
	case stateClosed:
		return []string{stateAssess}
	default:
		return nil
	}
}

// load reads a problem and keeps it from changing. Other records are nil.
func load(ctx context.Context, tx pgx.Tx, id string) (*problem, error) {
	var prb problem
	err := tx.QueryRow(ctx, `SELECT coalesce(t.number, ''), coalesce(t.state, ''), coalesce(p.problem_state, ''), p.stage, coalesce(p.resolution_code, ''),
		coalesce(p.fix_notes, ''), coalesce(p.workaround, '')
		FROM records.problem p JOIN records.task t ON t.id = p.id WHERE p.id = $1::uuid FOR NO KEY UPDATE OF t, p`, id).
		Scan(&prb.number, &prb.state, &prb.mirror, &prb.stage, &prb.resolutionCode, &prb.fixNotes, &prb.workaround)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &prb, err
}

// Changed reacts after a problem is created or updated in the same transaction.
// When a problem enters Resolved or Closed from an unsolved state, linked open
// incidents receive updates according to their hold state and the resolution code.
func (s *Service) Changed(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
	// Most changes of tasks end here, without a query.
	if !isNew && !slices.Contains(fields, "state") && !slices.Contains(fields, "problem_state") {
		return nil
	}
	prb, err := load(ctx, tx, id)
	if err != nil || prb == nil {
		return err
	}
	if prb.state == "" {
		return httpapi.Invalid(map[string]string{"state": "A problem always has a state."})
	}
	if prb.mirror == "" {
		return httpapi.Invalid(map[string]string{"problem_state": "A problem always has a state."})
	}
	if prb.state == prb.stage {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE records.problem SET stage = $2 WHERE id = $1::uuid", id, prb.state); err != nil {
		return err
	}
	if !isNew && !isSolved(prb.stage) && isSolved(prb.state) {
		return propagateResolution(ctx, tx, c, id, prb, p)
	}
	return nil
}

type openIncident struct {
	ID           string
	State        string
	HoldReason   string
	CloseNotes   string
	NoResolvedAt bool
	NoResolvedBy bool
}

// lockLinked waits for whoever changes the open incidents of a problem now, and
// keeps others from doing it. Every change locks the row in the topmost table
// first, so that is enough. What someone linked elsewhere meanwhile isn't one of
// these any more, which only a query after this one sees.
func lockLinked(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `SELECT FROM records.task t JOIN records.incident i ON i.id = t.id
		WHERE i.problem_id = $1::uuid AND t.state IN ('1', '2', '3') ORDER BY t.id FOR NO KEY UPDATE OF t`, id)
	return err
}

func propagateResolution(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, prb *problem, p access.Person) error {
	if err := lockLinked(ctx, tx, id); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT replace(i.id::text, '-', ''), coalesce(t.state, ''), coalesce(i.hold_reason, ''),
		coalesce(i.close_notes, ''), i.resolved_at IS NULL, i.resolved_by IS NULL
		FROM records.incident i JOIN records.task t ON t.id = i.id
		WHERE i.problem_id = $1::uuid AND t.state IN ('1', '2', '3')
		ORDER BY i.id`, id)
	if err != nil {
		return err
	}
	linked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[openIncident])
	if err != nil || len(linked) == 0 {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	summary := resolutionSummary(prb)
	for _, inc := range linked {
		if !settlesIncidents(prb.resolutionCode) {
			if err := records.Change(ctx, tx, c, incidentTable, inc.ID, map[string]any{"work_notes": closedNote(prb)}, p.Unlimited()); err != nil {
				return err
			}
			continue
		}
		if inc.State == "3" && inc.HoldReason == "awaiting_problem" {
			values := map[string]any{
				"state":          "6",
				"incident_state": "6",
				"active":         "true",
				"hold_reason":    "",
				"comments":       callerResolutionNote(prb),
				"work_notes":     agentResolutionNote(prb, true),
				"close_code":     incidentCloseCode(prb),
			}
			if inc.NoResolvedAt {
				values["resolved_at"] = now
			}
			if inc.NoResolvedBy {
				values["resolved_by"] = p.ID
			}
			if inc.CloseNotes == "" {
				if summary != "" {
					values["close_notes"] = summary
				} else {
					values["close_notes"] = fmt.Sprintf("Resolved by problem %s.", problemName(prb))
				}
			}
			if err := records.Change(ctx, tx, c, incidentTable, inc.ID, values, p.Unlimited()); err != nil {
				return err
			}
			continue
		}
		if err := records.Change(ctx, tx, c, incidentTable, inc.ID, map[string]any{"work_notes": agentResolutionNote(prb, false)}, p.Unlimited()); err != nil {
			return err
		}
	}
	return nil
}

func problemName(prb *problem) string {
	if prb.number != "" {
		return prb.number
	}
	return "linked problem"
}

func resolutionSummary(prb *problem) string {
	if s := strings.TrimSpace(prb.fixNotes); s != "" {
		return s
	}
	return strings.TrimSpace(prb.workaround)
}

func incidentCloseCode(prb *problem) string {
	if prb.resolutionCode == "risk_accepted" || (strings.TrimSpace(prb.fixNotes) == "" && strings.TrimSpace(prb.workaround) != "") {
		return "solved_workaround"
	}
	return "solved_permanently"
}

func callerResolutionNote(prb *problem) string {
	head := fmt.Sprintf("Resolved by problem %s.", problemName(prb))
	if summary := resolutionSummary(prb); summary != "" {
		return head + "\n\n" + summary
	}
	return head
}

func agentResolutionNote(prb *problem, autoResolved bool) string {
	var head string
	if autoResolved {
		head = fmt.Sprintf("Automatically resolved when linked problem %s was solved.", problemName(prb))
	} else {
		head = fmt.Sprintf("Linked problem %s was solved.", problemName(prb))
	}
	if summary := resolutionSummary(prb); summary != "" {
		return head + "\n\n" + summary
	}
	return head
}

func closedNote(prb *problem) string {
	head := fmt.Sprintf("Linked problem %s was closed (%s).", problemName(prb), prb.resolutionCode)
	if summary := resolutionSummary(prb); summary != "" {
		return head + "\n\n" + summary
	}
	return head
}

func workaroundNote(number, workaround string) string {
	name := number
	if name == "" {
		name = "linked problem"
	}
	return fmt.Sprintf("Workaround from problem %s:\n\n%s", name, strings.TrimSpace(workaround))
}
