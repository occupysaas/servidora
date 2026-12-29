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
	HasWorkaround bool         `json:"hasWorkaround"`
	Write         bool         `json:"write"`
	Next          []step       `json:"next"`
	Incidents     []linkedTask `json:"incidents"`
	MoreIncidents bool         `json:"moreIncidents"`
	OpenIncidents int          `json:"openIncidents"`
	AwaitingCount int          `json:"awaitingCount"`
	Changes       []linkedTask `json:"changes"`
	MoreChanges   bool         `json:"moreChanges"`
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
		v.State = choiceLabel(t, "state", state)
		v.StateValue = state
		if p.Field(t.Field("known_error"), tables.Read) {
			v.KnownError = knownError
		}
		if p.Field(t.Field("workaround"), tables.Read) {
			v.HasWorkaround = strings.TrimSpace(workaround) != ""
		}
		if may, err := records.Writable(ctx, tx, c, problemTable, id, p); err != nil {
			return err
		} else if may {
			v.Write = true
			for _, st := range next(state) {
				v.Next = append(v.Next, step{State: st, Label: choiceLabel(t, "state", st)})
			}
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

func linkedIncidents(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person, v *view) error {
	visible, args, err := records.Visible(c, incidentTable, p, id, maxLinked+1)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT replace(i.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''),
		coalesce(t.state, ''), coalesce(t.state, ''), coalesce(i.hold_reason, ''), t.active
		FROM records.incident i JOIN records.task t ON t.id = i.id
		WHERE i.problem_id = $1::uuid AND i.id IN (`+visible+`)
		ORDER BY t.active DESC, t.priority NULLS LAST, i.id LIMIT $2`, args...)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkedTask])
	if err != nil {
		return err
	}
	incTable := c.Table(incidentTable)
	canReadHold := p.Field(incTable.Field("hold_reason"), tables.Read)
	v.MoreIncidents = len(all) > maxLinked
	for _, item := range all[:min(len(all), maxLinked)] {
		item.State = choiceLabel(incTable, "state", item.StateValue)
		if !canReadHold {
			item.HoldReason = ""
		}
		v.Incidents = append(v.Incidents, item)
	}
	countVis, countArgs, err := records.Visible(c, incidentTable, p, id)
	if err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE t.state IN ('1', '2', '3')),
		count(*) FILTER (WHERE t.state = '3' AND i.hold_reason = 'awaiting_problem')
		FROM records.incident i JOIN records.task t ON t.id = i.id
		WHERE i.problem_id = $1::uuid AND i.id IN (`+countVis+`)`, countArgs...).
		Scan(&v.OpenIncidents, &v.AwaitingCount); err != nil {
		return err
	}
	if !canReadHold {
		v.AwaitingCount = 0
	}
	return nil
}

func linkedChanges(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id, rfc string, p access.Person, v *view) error {
	visible, args, err := records.Visible(c, changeTable, p, id, rfc, maxLinked+1)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT replace(ch.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''),
		coalesce(t.state, ''), coalesce(t.state, ''), '', t.active
		FROM records.change_request ch JOIN records.task t ON t.id = ch.id
		WHERE (ch.problem_id = $1::uuid OR ($2 <> '' AND ch.id = nullif($2, '')::uuid)) AND ch.id IN (`+visible+`)
		ORDER BY t.active DESC, ch.start_date NULLS LAST, ch.id LIMIT $3`, args...)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkedTask])
	if err != nil {
		return err
	}
	chgTable := c.Table(changeTable)
	v.MoreChanges = len(all) > maxLinked
	for _, item := range all[:min(len(all), maxLinked)] {
		item.State = choiceLabel(chgTable, "state", item.StateValue)
		v.Changes = append(v.Changes, item)
	}
	return nil
}

// shareWorkaround posts the problem's workaround to all open linked incidents
// that the person may write, either as caller-visible comments or internal work notes.
func (s *Service) shareWorkaround(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	in, err := httpapi.Read[struct {
		Internal bool `json:"internal"`
	}](w, r)
	if err != nil {
		return err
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
	if in.Internal {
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
		rows, err := tx.Query(ctx, `SELECT replace(i.id::text, '-', '')
			FROM records.incident i JOIN records.task t ON t.id = i.id
			WHERE i.problem_id = $1::uuid AND t.state IN ('1', '2', '3')
			ORDER BY i.id FOR NO KEY UPDATE OF t`, id)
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
