// Package approvals asks people whether something may go on, and keeps their
// answers. It works for every kind of task.
package approvals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const approvalTable = "sysapproval_approver"

// The states of a round and of each approval in it.
const (
	Requested = "requested"
	Approved  = "approved"
	Rejected  = "rejected"
	Cancelled = "cancelled"
)

// Who can be asked.
const (
	Manager = "manager" // of the person that it is for
	Human   = "person"
	Group   = "group"
)

const maxAsked = 200 // people in one round

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Service asks people and takes their answers.
type Service struct {
	Tables *tables.Service
	Auth   *auth.Service
	// Email says whether people also get an email.
	Email bool
	// Settled goes on with a task after its approval was given or refused, in the
	// same transaction.
	Settled func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task string, approved bool, p access.Person) error
	// Describe returns what someone has to know about a task to answer.
	Describe func(ctx context.Context, tx pgx.Tx, task string) (Subject, error)
}

// Rule says who approves.
type Rule struct {
	Who string `json:"who"`
	// ID is that of the person or group. For a manager it is the group that is
	// asked if there is none. Without it, administrators are.
	ID string `json:"id,omitempty"`
	// Name is only for reading.
	Name string `json:"name,omitempty"`
	// Everyone means that all of them must approve. Otherwise the first answer counts.
	Everyone bool `json:"everyone,omitempty"`
}

// Check cleans up a rule and fills in the name, or says what is wrong.
func (r *Rule) Check(ctx context.Context, tx pgx.Tx) error {
	r.Name = ""
	if r.Who != Group && (r.Who != Manager || r.ID == "") {
		r.Everyone = false // it is only one person
	}
	table := "records.sys_user_group"
	switch r.Who {
	case Manager:
		if r.ID == "" {
			return nil
		}
	case Group:
	case Human:
		table = "users"
	default:
		return httpapi.Invalid(map[string]string{"who": "Choose manager, person or group."})
	}
	if validID.MatchString(r.ID) {
		err := tx.QueryRow(ctx, "SELECT coalesce(name, '') FROM "+table+" WHERE id = $1::uuid AND active", r.ID).Scan(&r.Name)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return httpapi.Invalid(map[string]string{"id": "Choose someone active."})
}

// people finds who a rule means now, without those in not. It never returns nobody.
func (r Rule) people(ctx context.Context, tx pgx.Tx, person string, not []string) ([]string, error) {
	const (
		manager = "SELECT m.id FROM users u JOIN users m ON m.id = u.manager WHERE u.id = nullif($1, '')::uuid"
		human   = "SELECT nullif($1, '')::uuid"
		members = "SELECT m.user_id FROM records.sys_user_grmember m JOIN records.sys_user_group g ON g.id = m.group_id AND g.active WHERE m.group_id = nullif($1, '')::uuid"
		admins  = "SELECT id FROM users WHERE administrator AND $1 = ''"
	)
	type source struct {
		sql, id string
		not     []string
	}
	var sources []source
	switch r.Who {
	case Manager:
		sources = append(sources, source{manager, person, not}, source{members, r.ID, not})
	case Human:
		sources = append(sources, source{human, r.ID, not})
	case Group:
		sources = append(sources, source{members, r.ID, not})
	}
	// Someone has to answer, even if the only administrator asked for it.
	sources = append(sources, source{admins, "", not}, source{admins, "", []string{}})
	for _, s := range sources {
		rows, err := tx.Query(ctx, "SELECT replace(id::text, '-', '') FROM users WHERE active AND id IN ("+s.sql+") AND NOT id = ANY($2::text[]::uuid[]) ORDER BY id LIMIT $3", s.id, s.not, maxAsked+1)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		if len(ids) > maxAsked {
			return nil, httpapi.Fail(http.StatusConflict, fmt.Sprintf("More than %d people would have to approve this. Ask whoever manages the catalog to choose a smaller group.", maxAsked))
		}
		if len(ids) > 0 {
			return ids, nil
		}
	}
	return nil, httpapi.Fail(http.StatusConflict, "Nobody can approve this, because there is no active administrator.")
}

// away is the condition that the person u has a deputy d today.
const away = "d.id = u.deputy AND d.active AND u.away_until >= current_date"

// Ask starts a round about a task. person is who it is for. They and by can't
// answer themselves.
func (s *Service) Ask(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task string, r Rule, by, person string, p access.Person) error {
	not := []string{}
	for _, id := range []string{by, person} {
		if id != "" {
			not = append(not, id)
		}
	}
	people, err := r.people(ctx, tx, person, not)
	if err != nil {
		return err
	}
	var round string
	if err := tx.QueryRow(ctx, "INSERT INTO approval_rounds (task_id, everyone, asked_by) VALUES ($1::uuid, $2, $3::text[]::uuid[]) RETURNING id::text", task, r.Everyone, not).Scan(&round); err != nil {
		return err
	}
	for _, approver := range people {
		id, err := records.Create(ctx, tx, c, approvalTable, map[string]any{"sysapproval": task, "approver": approver}, p.Unlimited())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE records.sysapproval_approver SET round = $2::uuid WHERE id = $1::uuid", id, round); err != nil {
			return err
		}
		if !s.Email {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO approval_emails (approval_id, user_id)
			SELECT $1::uuid, $2::uuid UNION SELECT $1::uuid, d.id FROM users u JOIN users d ON `+away+` WHERE u.id = $2::uuid AND NOT d.id = ANY($3::text[]::uuid[])`, id, approver, not); err != nil {
			return err
		}
	}
	return nil
}

// State is that of the last round about a task, or empty if there was none.
func State(ctx context.Context, tx pgx.Tx, task string) (state string, err error) {
	err = tx.QueryRow(ctx, "SELECT state FROM approval_rounds WHERE task_id = $1::uuid ORDER BY id DESC LIMIT 1", task).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return state, err
}

// Cancel ends a round that nobody has to answer any more.
func (s *Service) Cancel(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task string, p access.Person) error {
	rows, err := tx.Query(ctx, "SELECT id::text FROM approval_rounds WHERE task_id = $1::uuid AND state = $2 ORDER BY id FOR UPDATE", task, Requested)
	if err != nil {
		return err
	}
	rounds, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, round := range rounds {
		if err := end(ctx, tx, c, round, Cancelled, p); err != nil {
			return err
		}
	}
	return nil
}

// end gives a round its last state and cancels what is still open in it.
func end(ctx context.Context, tx pgx.Tx, c *tables.Catalog, round, state string, p access.Person) error {
	if _, err := tx.Exec(ctx, "UPDATE approval_rounds SET state = $2 WHERE id = $1::uuid", round, state); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT replace(id::text, '-', '') FROM records.sysapproval_approver WHERE round = $1::uuid AND state = $2 ORDER BY id", round, Requested)
	if err != nil {
		return err
	}
	open, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range open {
		if err := records.Change(ctx, tx, c, approvalTable, id, map[string]any{"state": Cancelled}, p.Unlimited()); err != nil {
			return err
		}
	}
	for _, table := range []string{"approval_links", "approval_emails"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE approval_id IN (SELECT id FROM records.sysapproval_approver WHERE round = $1::uuid)", round); err != nil {
			return err
		}
	}
	return nil
}

var (
	errNoApproval = httpapi.Fail(http.StatusNotFound, "This approval doesn't exist, or it isn't for you.")
	errAnswered   = httpapi.Fail(http.StatusConflict, "This was answered or cancelled meanwhile.")
)

// may says whether someone may see an approval, and answer it. A deputy may while
// the approver is away. Administrators may always, but not for their own request.
func may(ctx context.Context, tx pgx.Tx, id string, p access.Person) (see, answer bool, err error) {
	var approver, deputy, own bool
	err = tx.QueryRow(ctx, `SELECT a.approver IS NOT DISTINCT FROM $2::uuid, EXISTS (SELECT FROM users u JOIN users d ON `+away+` WHERE u.id = a.approver AND d.id = $2::uuid),
		$2::uuid = ANY(r.asked_by) FROM records.sysapproval_approver a JOIN approval_rounds r ON r.id = a.round WHERE a.id = $1::uuid`, id, p.ID).Scan(&approver, &deputy, &own)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	other := deputy || p.Everything()
	return approver || other, approver || other && !own, err
}

// decide takes an answer.
func (s *Service) decide(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, approve bool, reason string, byEmail bool, p access.Person) error {
	see, answer, err := may(ctx, tx, id, p)
	if err != nil {
		return err
	}
	if !see {
		return errNoApproval
	}
	if !answer {
		return httpapi.Fail(http.StatusForbidden, "You can't approve your own request.")
	}
	// The task first, like every other change of it.
	var round, state string
	if _, err := tx.Exec(ctx, "SELECT FROM records.task WHERE id = (SELECT sysapproval FROM records.sysapproval_approver WHERE id = $1::uuid) FOR NO KEY UPDATE", id); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SELECT round::text, coalesce(state, '') FROM records.sysapproval_approver WHERE id = $1::uuid FOR NO KEY UPDATE", id).Scan(&round, &state); err != nil {
		return err
	}
	if state != Requested {
		return errAnswered
	}
	state = map[bool]string{true: Approved, false: Rejected}[approve]
	if err := records.Change(ctx, tx, c, approvalTable, id, map[string]any{"state": state, "comments": reason, "decided_by": p.ID,
		"decided_at": time.Now().UTC().Format(time.RFC3339), "by_email": fmt.Sprint(byEmail)}, p.Unlimited()); err != nil {
		return err
	}
	// A link works for one answer.
	if _, err := tx.Exec(ctx, "DELETE FROM approval_links WHERE approval_id = $1::uuid", id); err != nil {
		return err
	}
	return s.settle(ctx, tx, c, round, p)
}

// settle ends a round if its answers are enough.
func (s *Service) settle(ctx context.Context, tx pgx.Tx, c *tables.Catalog, round string, p access.Person) error {
	var task, state string
	var everyone bool
	if err := tx.QueryRow(ctx, "SELECT replace(task_id::text, '-', ''), everyone, state FROM approval_rounds WHERE id = $1::uuid FOR UPDATE", round).Scan(&task, &everyone, &state); err != nil {
		return err
	}
	if state != Requested {
		return nil
	}
	var open, yes, no int
	if err := tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE state = 'requested'), count(*) FILTER (WHERE state = 'approved'), count(*) FILTER (WHERE state = 'rejected') FROM records.sysapproval_approver WHERE round = $1::uuid", round).
		Scan(&open, &yes, &no); err != nil {
		return err
	}
	switch {
	case no > 0:
		state = Rejected
	case yes > 0 && (open == 0 || !everyone):
		state = Approved
	case open > 0:
		return nil
	default: // an administrator cancelled all of them
		state = Rejected
	}
	if err := end(ctx, tx, c, round, state, p); err != nil {
		return err
	}
	return s.Settled(ctx, tx, c, task, state == Approved, p)
}

// Changed goes on after an administrator changed an approval as a record.
func (s *Service) Changed(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, _ bool, p access.Person) error {
	if !slices.Contains(fields, "state") {
		return nil
	}
	var round *string
	if err := tx.QueryRow(ctx, "SELECT round::text FROM records.sysapproval_approver WHERE id = $1::uuid", id).Scan(&round); err != nil || round == nil {
		return err
	}
	return s.settle(ctx, tx, c, *round, p)
}
