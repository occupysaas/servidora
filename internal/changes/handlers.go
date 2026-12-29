package changes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

// In one answer.
const (
	maxClashes = 50
	maxTasks   = 100
)

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Routes adds the operations. Changes themselves are records.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/changes/{id}", s.person(s.get))
	mux.HandleFunc("GET "+auth.Path+"/change-settings", s.person(s.settings))
	mux.HandleFunc("PUT "+auth.Path+"/change-settings", s.person(s.setSettings))
}

func (s *Service) person(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.Tables.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

type step struct {
	State string `json:"state"`
	Label string `json:"label"`
}

type clash struct {
	ID     string    `json:"id"`
	Number string    `json:"number"`
	Name   string    `json:"name"`
	State  string    `json:"state"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	// Same says that the same group or person would do both.
	Same bool `json:"same"`
}

type taskView struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Active bool   `json:"active"`
}

type view struct {
	State string `json:"state"`
	// Next are the states that the person can choose now.
	Next      []step             `json:"next"`
	Approvals []approvals.Answer `json:"approvals"`
	Tasks     []taskView         `json:"tasks"`
	MoreTasks bool               `json:"moreTasks"`
	// Clashes are other changes that are planned for the same time.
	Clashes []clash `json:"clashes"`
	More    bool    `json:"more"` // clashes than these
}

func label(t *tables.Table, state string) string {
	for _, o := range t.Field("state").Choices {
		if o.Value == state {
			return o.Label
		}
	}
	return state
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	missing := httpapi.Fail(http.StatusNotFound, "This change doesn't exist, or you may not see it.")
	if !validID.MatchString(id) {
		return missing
	}
	t := c.Table(changeTable)
	v := view{Next: []step{}, Tasks: []taskView{}, Clashes: []clash{}}
	err = pgx.BeginFunc(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		var kind, stage string
		var isChange, may bool
		err := tx.QueryRow(ctx, "SELECT count(*) > 0, coalesce(max(type), ''), coalesce(max(stage), '') FROM records.change_request WHERE id = $1::uuid", id).Scan(&isChange, &kind, &stage)
		if err != nil {
			return err
		}
		if !isChange {
			return missing
		}
		if may, err = records.Readable(ctx, tx, c, changeTable, id, p); err != nil || !may {
			return firstOf(err, missing)
		}
		v.State = p.Shown(t, "state", label(t, stage))
		if may, err = records.Writable(ctx, tx, c, changeTable, id, p); err != nil {
			return err
		} else if may && v.State != "" && p.Field(t.Field("state"), tables.Write) {
			for _, state := range next(kind, stage) {
				v.Next = append(v.Next, step{state, label(t, state)})
			}
		}
		if v.Approvals, err = approvals.Answers(ctx, tx, id); err != nil {
			return err
		}
		all, err := tasks(ctx, tx, c, id, p)
		if err != nil {
			return err
		}
		v.Tasks, v.MoreTasks = append(v.Tasks, all[:min(len(all), maxTasks)]...), len(all) > maxTasks
		return clashes(ctx, tx, c, id, p, &v)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, v)
	return nil
}

func firstOf(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func tasks(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person) ([]taskView, error) {
	t := c.Table(taskTable)
	if !p.Field(t.Field(changeTable), tables.Read) {
		return nil, nil // whose tasks they are
	}
	// An order by fields that they can't read would tell what is in them.
	active := p.Field(t.Field("active"), tables.Read)
	visible, args, err := records.Visible(c, taskTable, p, id, maxTasks+1, active, p.Field(t.Field("planned_start_date"), tables.Read))
	if err != nil {
		return nil, err
	}
	// The open ones first, because the change waits for them.
	rows, err := tx.Query(ctx, `SELECT replace(k.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''), coalesce(t.state, ''), t.active
		FROM records.change_task k JOIN records.task t ON t.id = k.id WHERE k.change_request = $1::uuid AND k.id IN (`+visible+`)
		ORDER BY CASE WHEN $3 THEN t.active END DESC, CASE WHEN $4 THEN k.planned_start_date END NULLS LAST, k.id LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[taskView])
	for i := range all {
		k := &all[i]
		k.Number, k.Name = p.Shown(t, "number", k.Number), p.Shown(t, "short_description", k.Name)
		k.State = p.Shown(t, "state", label(t, k.State))
		k.Active = k.Active || !active
	}
	return all, err
}

// clashes finds other changes that aren't over and are planned for the same
// time, those of the same people first.
func clashes(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person, v *view) error {
	t := c.Table(changeTable)
	reads := func(field string) bool { return p.Field(t.Field(field), tables.Read) }
	if !reads("start_date") || !reads("end_date") {
		return nil // that they clash tells when they are
	}
	visible, args, err := records.Visible(c, changeTable, p, id, maxClashes+1, reads("assignment_group"), reads("assigned_to"))
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT replace(o.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''), o.stage, o.start_date, o.end_date,
			$3 AND coalesce(t.assignment_group = mt.assignment_group, false) OR $4 AND coalesce(t.assigned_to = mt.assigned_to, false) AS same
		FROM records.change_request m JOIN records.task mt ON mt.id = m.id
		JOIN records.change_request o ON o.end_date > m.start_date AND o.start_date < m.end_date AND o.id <> m.id JOIN records.task t ON t.id = o.id
		WHERE m.id = $1::uuid AND mt.active AND m.stage <> '0' AND t.active AND o.stage <> '0' AND o.id IN (`+visible+`)
		ORDER BY same DESC, o.start_date, o.id LIMIT $2`, args...)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[clash])
	if err != nil {
		return err
	}
	v.More = len(all) > maxClashes
	for _, o := range all[:min(len(all), maxClashes)] {
		o.Number, o.Name = p.Shown(t, "number", o.Number), p.Shown(t, "short_description", o.Name)
		o.State = p.Shown(t, "state", label(t, o.State))
		v.Clashes = append(v.Clashes, o)
	}
	return nil
}

// Describe adds the plan to what an approver sees.
func Describe(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, about *approvals.Subject) error {
	t := c.Table(changeTable)
	names := slices.Concat([]string{"type", "risk", "start_date", "end_date"}, fromTemplate[1:])
	var kind, risk, reason, implementation, analysis, backout, test string
	var start, end *time.Time
	var requested string
	err := tx.QueryRow(ctx, `SELECT coalesce(c.type, ''), coalesce(c.risk, ''), c.start_date, c.end_date, coalesce(justification, ''), coalesce(implementation_plan, ''),
		coalesce(risk_impact_analysis, ''), coalesce(backout_plan, ''), coalesce(test_plan, ''), coalesce(u.name, '')
		FROM records.change_request c LEFT JOIN users u ON u.id = c.requested_by WHERE c.id = $1::uuid`, id).
		Scan(&kind, &risk, &start, &end, &reason, &implementation, &analysis, &backout, &test, &requested)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04:05")
	}
	about.RequestedFor = requested
	for i, value := range []string{kind, risk, at(start), at(end), reason, implementation, analysis, backout, test} {
		if value == "" {
			continue
		}
		f := t.Field(names[i])
		shown := value
		for _, o := range f.Choices {
			if o.Value == value {
				shown = o.Label
			}
		}
		about.Facts = append(about.Facts, approvals.Fact{Label: f.Label, Type: f.Type, Value: value, Shown: shown})
	}
	return nil
}

func (s *Service) settings(w http.ResponseWriter, r *http.Request, p access.Person) error {
	if !p.Administrator {
		return httpapi.Fail(http.StatusForbidden, "Only administrators can see this.")
	}
	var rule *approvals.Rule
	err := pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) (err error) {
		rule, err = settings(r.Context(), tx)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"authorize": rule})
	return nil
}

func (s *Service) setSettings(w http.ResponseWriter, r *http.Request, p access.Person) error {
	if !p.Administrator {
		return httpapi.Fail(http.StatusForbidden, "Only administrators can change this.")
	}
	in, err := httpapi.Read[struct {
		// Authorize is null for administrators.
		Authorize json.RawMessage `json:"authorize"`
	}](w, r)
	if err != nil {
		return err
	}
	var rule *approvals.Rule
	if len(in.Authorize) == 0 || json.Unmarshal(in.Authorize, &rule) != nil {
		return httpapi.Invalid(map[string]string{"authorize": "Send a rule, or null for administrators."})
	}
	err = records.Writing(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
		// One after the other, so that the log is right.
		if _, err := tx.Exec(r.Context(), "LOCK TABLE change_settings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if rule != nil {
			if err := rule.Check(r.Context(), tx); err != nil {
				return err
			}
		}
		old, err := settings(r.Context(), tx)
		if err != nil || old == rule || old != nil && rule != nil && *old == *rule {
			return err
		}
		if _, err := tx.Exec(r.Context(), "DELETE FROM change_settings"); err != nil {
			return err
		}
		if rule != nil {
			if _, err := tx.Exec(r.Context(), "INSERT INTO change_settings (rule) VALUES ($1)", rule); err != nil {
				return err
			}
		}
		return history.Log(r.Context(), tx, p.Email, history.ApprovalChanged, changeTable, "", map[string]any{"name": "", "old": old, "new": rule})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"authorize": rule})
	return nil
}
