package problems

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const maxLinked = 50

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Routes registers problem workflow endpoints. Problems themselves are records.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/problems/{id}", s.person(s.get))
	mux.HandleFunc("POST "+auth.Path+"/problems/{id}/workaround", s.person(s.shareWorkaround))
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

type linkedTask struct {
	ID         string `json:"id"`
	Number     string `json:"number"`
	Name       string `json:"name"`
	State      string `json:"state"`
	StateValue string `json:"stateValue"`
	HoldReason string `json:"holdReason,omitempty"`
	Active     bool   `json:"active"`
}

type view struct {
	State         string       `json:"state"`
	StateValue    string       `json:"stateValue"`
	KnownError    bool         `json:"knownError"`
	Workaround    string       `json:"workaround"`
	Write         bool         `json:"write"`
	Next          []step       `json:"next"`
	Incidents     []linkedTask `json:"incidents"`
	MoreIncidents bool         `json:"moreIncidents"`
	OpenIncidents int          `json:"openIncidents"`
	AwaitingCount int          `json:"awaitingCount"`
	Changes       []linkedTask `json:"changes"`
	MoreChanges   bool         `json:"moreChanges"`
	// Whether the person can add an incident or a change for the problem.
	NewIncident bool `json:"newIncident"`
	NewChange   bool `json:"newChange"`
}

func choiceLabel(t *tables.Table, field, value string) string {
	if t == nil {
		return value
	}
	f := t.Field(field)
	if f == nil {
		return value
	}
	for _, o := range f.Choices {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}

func firstOf(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	missing := httpapi.Fail(http.StatusNotFound, "This problem doesn't exist, or you may not see it.")
	if !validID.MatchString(id) {
		return missing
	}
	t := c.Table(problemTable)
	v := view{Next: []step{}, Incidents: []linkedTask{}, Changes: []linkedTask{}}
	err = pgx.BeginTxFunc(ctx, s.Tables.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var exists bool
		var state, workaround, rfc string
		var knownError bool
		err := tx.QueryRow(ctx, `SELECT count(*) > 0, coalesce(max(t.state), ''), coalesce(bool_or(p.known_error), false), coalesce(max(p.workaround), ''), coalesce(max(replace(p.rfc::text, '-', '')), '')
			FROM records.problem p JOIN records.task t ON t.id = p.id WHERE p.id = $1::uuid`, id).
			Scan(&exists, &state, &knownError, &workaround, &rfc)
		if err != nil {
			return err
		}
		if !exists {
			return missing
		}
		if may, err := records.Readable(ctx, tx, c, problemTable, id, p); err != nil || !may {
			return firstOf(err, missing)
		}
		seesState := p.Field(t.Field("state"), tables.Read)
		if seesState {
			v.State, v.StateValue = choiceLabel(t, "state", state), state
		}
		if p.Field(t.Field("known_error"), tables.Read) {
			v.KnownError = knownError
		}
		if p.Field(t.Field("workaround"), tables.Read) {
			v.Workaround = strings.TrimSpace(workaround)
		}
		if may, err := records.Writable(ctx, tx, c, problemTable, id, p); err != nil {
			return err
		} else if may {
			v.Write = true
			if seesState && p.Field(t.Field("state"), tables.Write) {
				for _, st := range next(state) {
					v.Next = append(v.Next, step{State: st, Label: choiceLabel(t, "state", st)})
				}
			}
			v.NewIncident, v.NewChange = linkable(c.Table(incidentTable), p), linkable(c.Table(changeTable), p)
		}
		if err := linkedIncidents(ctx, tx, c, id, p, &v); err != nil {
			return err
		}
		if !p.Field(t.Field("rfc"), tables.Read) {
			rfc = ""
		}
		return linkedChanges(ctx, tx, c, id, rfc, p, &v)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, v)
	return nil
}

// linked reads tasks of the table t, without what the person can't read of them.
func linked(ctx context.Context, tx pgx.Tx, t *tables.Table, p access.Person, sql string, args []any) (found []linkedTask, more bool, err error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, false, err
	}
	found, err = pgx.AppendRows([]linkedTask{}, rows, pgx.RowToStructByPos[linkedTask])
	if err != nil {
		return nil, false, err
	}
	if len(found) > maxLinked {
		found, more = found[:maxLinked], true
	}
	hidden := func(name string) bool {
		f := t.Field(name)
		return f == nil || !p.Field(f, tables.Read)
	}
	number, name, state, hold, active := hidden("number"), hidden("short_description"), hidden("state"), hidden("hold_reason"), hidden("active")
	for i := range found {
		item := &found[i]
		item.State = choiceLabel(t, "state", item.StateValue)
		if number {
			item.Number = ""
		}
		if name {
			item.Name = ""
		}
		if state {
			item.State, item.StateValue = "", ""
		}
		if hold {
			item.HoldReason = ""
		}
		item.Active = item.Active || active
	}
	return found, more, nil
}

func linkedIncidents(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person, v *view) error {
	t := c.Table(incidentTable)
	if !p.Field(t.Field("problem_id"), tables.Read) {
		return nil
	}
	// An order by fields that they can't read would tell what is in them.
	visible, args, err := records.Visible(c, incidentTable, p, id, maxLinked+1, p.Field(t.Field("active"), tables.Read), p.Field(t.Field("priority"), tables.Read))
	if err != nil {
		return err
	}
	v.Incidents, v.MoreIncidents, err = linked(ctx, tx, t, p, `SELECT replace(i.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''),
		'', coalesce(t.state, ''), coalesce(i.hold_reason, ''), t.active
		FROM records.incident i JOIN records.task t ON t.id = i.id
		WHERE i.problem_id = $1::uuid AND i.id IN (`+visible+`)
		ORDER BY CASE WHEN $3 THEN t.active END DESC, CASE WHEN $4 THEN t.priority END NULLS LAST, i.id LIMIT $2`, args)
	if err != nil || !p.Field(t.Field("state"), tables.Read) {
		return err
	}
	visible, args, err = records.Visible(c, incidentTable, p, id)
	if err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE t.state IN ('1', '2', '3')),
		count(*) FILTER (WHERE t.state = '3' AND i.hold_reason = 'awaiting_problem')
		FROM records.incident i JOIN records.task t ON t.id = i.id
		WHERE i.problem_id = $1::uuid AND i.id IN (`+visible+`)`, args...).
		Scan(&v.OpenIncidents, &v.AwaitingCount); err != nil {
		return err
	}
	if !p.Field(t.Field("hold_reason"), tables.Read) {
		v.AwaitingCount = 0
	}
	return nil
}

func linkedChanges(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id, rfc string, p access.Person, v *view) error {
	t := c.Table(changeTable)
	visible, args, err := records.Visible(c, changeTable, p, id, rfc, p.Field(t.Field("problem_id"), tables.Read), maxLinked+1,
		p.Field(t.Field("active"), tables.Read), p.Field(t.Field("start_date"), tables.Read))
	if err != nil {
		return err
	}
	v.Changes, v.MoreChanges, err = linked(ctx, tx, t, p, `SELECT replace(ch.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''),
		'', coalesce(t.state, ''), '', t.active
		FROM records.change_request ch JOIN records.task t ON t.id = ch.id
		WHERE ($3::boolean AND ch.problem_id = $1::uuid OR ch.id = nullif($2, '')::uuid) AND ch.id IN (`+visible+`)
		ORDER BY CASE WHEN $5 THEN t.active END DESC, CASE WHEN $6 THEN ch.start_date END NULLS LAST, ch.id LIMIT $4`, args)
	return err
}

// linkable says whether the person can add a record of the table t for a problem.
func linkable(t *tables.Table, p access.Person) bool {
	all, some, _ := p.Records(t, tables.Create)
	link := t.Field("problem_id")
	return (all || len(some) > 0) && p.Field(link, tables.Read) && p.Field(link, tables.Write)
}

// shareWorkaround posts the problem's workaround to all open linked incidents
// that the person may write, either as caller-visible comments or internal work notes.
func (s *Service) shareWorkaround(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	in, err := httpapi.Read[struct {
		Internal *bool `json:"internal"`
		// Workaround is the text that the person read and wants to post.
		Workaround string `json:"workaround"`
	}](w, r)
	if err != nil {
		return err
	}
	// Nothing goes to callers by mistake.
	if in.Internal == nil {
		return httpapi.Invalid(map[string]string{"internal": "Say whether only agents see it (true) or the callers too (false)."})
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	missing := httpapi.Fail(http.StatusNotFound, "This problem doesn't exist, or you may not see it.")
	if !validID.MatchString(id) {
		return missing
	}
	field := "comments"
	if *in.Internal {
		field = "work_notes"
	}
	incTable := c.Table(incidentTable)
	prbTable := c.Table(problemTable)
	if !p.Field(prbTable.Field("workaround"), tables.Read) {
		return httpapi.Fail(http.StatusForbidden, "You can't read workaround on problems.")
	}
	if !p.Field(incTable.Field(field), tables.Write) {
		return httpapi.Fail(http.StatusForbidden, "You can't write "+field+" on incidents.")
	}
	var updated int
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		updated = 0
		prb, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if prb == nil {
			return missing
		}
		if may, err := records.Readable(ctx, tx, c, problemTable, id, p); err != nil || !may {
			return firstOf(err, missing)
		}
		if may, err := records.Writable(ctx, tx, c, problemTable, id, p); err != nil {
			return err
		} else if !may {
			return httpapi.Fail(http.StatusForbidden, "You can't change this problem.")
		}
		if strings.TrimSpace(prb.workaround) == "" {
			return httpapi.Invalid(map[string]string{"workaround": "Enter a workaround before sharing it with incidents."})
		}
		if strings.TrimSpace(in.Workaround) != strings.TrimSpace(prb.workaround) {
			return httpapi.Fail(http.StatusConflict, "Someone changed the workaround. Read it again before you share it.")
		}
		if err := lockLinked(ctx, tx, id); err != nil {
			return err
		}
		visible, args, err := records.Visible(c, incidentTable, p, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT replace(i.id::text, '-', '')
			FROM records.incident i JOIN records.task t ON t.id = i.id
			WHERE i.problem_id = $1::uuid AND t.state IN ('1', '2', '3') AND i.id IN (`+visible+`)
			ORDER BY i.id`, args...)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		note := workaroundNote(prb.number, prb.workaround)
		for _, incID := range ids {
			may, err := records.Writable(ctx, tx, c, incidentTable, incID, p)
			if err != nil {
				return err
			}
			if !may {
				continue
			}
			if err := records.Change(ctx, tx, c, incidentTable, incID, map[string]any{field: note}, p); err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]int{"updated": updated})
	return nil
}
