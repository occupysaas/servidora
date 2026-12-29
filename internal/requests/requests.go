// Package requests keeps what people asked for: requests with items, whose tasks
// open one after the other until everything is done.
package requests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/catalog"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	page     = 60 // requests in one answer
	maxItems = 50 // of one request

	requestTable = "sc_request"
	itemTable    = "sc_req_item"
	taskTable    = "sc_task"
)

var (
	errNoRequest = httpapi.Fail(http.StatusNotFound, "This request doesn't exist, or you can't see it.")
	validID      = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Service answers questions about requests.
type Service struct {
	Tables    *tables.Service
	Auth      *auth.Service
	Approvals *approvals.Service
}

// Routes adds the operations.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/requests", s.person(s.list))
	mux.HandleFunc("POST "+auth.Path+"/requests", s.person(s.send))
	mux.HandleFunc("GET "+auth.Path+"/requests/{id}", s.person(s.get))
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

// answer is what someone said to a question, with the question as it was then.
type answer struct {
	Name  string      `json:"name"`
	Label string      `json:"label"`
	Type  tables.Type `json:"type"`
	Value string      `json:"value"`
	// Shown is the label of a choice or the name of a record.
	Shown string `json:"shown,omitempty"`
}

// OrderItem is one catalog item with its submitted answers.
type OrderItem struct {
	Item    string
	Answers map[string]string
}

// Placed describes the request created by Place.
type Placed struct {
	ID          string
	Number      string
	ItemIDs     []string
	ItemNumbers []string
}

// ValidateItemAnswers verifies that p may ask for itemID and that answers fit
// the item's current questions.
func ValidateItemAnswers(ctx context.Context, tx pgx.Tx, c *tables.Catalog, p access.Person, itemID string, sent map[string]string) (catalog.Offer, error) {
	offer, err := catalog.Ask(ctx, tx, p, itemID)
	if err != nil {
		return offer, err
	}
	wrong := map[string]string{}
	if _, err := check(ctx, tx, c, offer.Questions, sent, p, "", wrong); err != nil {
		return offer, err
	}
	if len(wrong) > 0 {
		return offer, httpapi.Invalid(wrong)
	}
	return offer, nil
}

// Place creates a request, its requested items, and its initial approvals or
// fulfillment tasks inside tx.
func (s *Service) Place(ctx context.Context, tx pgx.Tx, c *tables.Catalog, p access.Person, forUser string, items []OrderItem) (Placed, error) {
	var out Placed
	if len(items) == 0 || len(items) > maxItems {
		return out, httpapi.Invalid(map[string]string{"items": fmt.Sprintf("Ask for 1 to %d items.", maxItems)})
	}
	wrong := map[string]string{}
	if forUser == "" {
		forUser = p.ID
	} else if !validID.MatchString(forUser) {
		wrong["for"] = "There is no such person."
	} else if yes, err := records.Readable(ctx, tx, c, "sys_user", forUser, p); err != nil {
		return out, err
	} else if !yes {
		wrong["for"] = "There is no such person."
	}
	offers, answers, names := make([]catalog.Offer, len(items)), make([][]answer, len(items)), []string{}
	for i, item := range items {
		at := fmt.Sprintf("items.%d.", i)
		offer, err := catalog.Ask(ctx, tx, p, item.Item)
		var refused *httpapi.Error
		if errors.As(err, &refused) {
			wrong[at+"item"] = refused.Message
			continue
		} else if err != nil {
			return out, err
		}
		offers[i], names = offer, append(names, offer.Name)
		if answers[i], err = check(ctx, tx, c, offer.Questions, item.Answers, p, at, wrong); err != nil {
			return out, err
		}
	}
	if len(wrong) > 0 {
		return out, httpapi.Invalid(wrong)
	}
	// People may ask without being allowed to make these records themselves.
	all := p.Unlimited()
	id, err := records.Create(ctx, tx, c, requestTable, map[string]any{"short_description": cut(strings.Join(names, ", "), 255), "requested_for": forUser}, all)
	if err != nil {
		return out, err
	}
	out.ID = id
	for i, item := range items {
		made, err := records.Create(ctx, tx, c, itemTable, map[string]any{"short_description": offers[i].Name, "request": id, "cat_item": item.Item}, all)
		if err != nil {
			return out, err
		}
		out.ItemIDs = append(out.ItemIDs, made)
		var itemNum string
		if err := tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", made).Scan(&itemNum); err != nil {
			return out, err
		}
		out.ItemNumbers = append(out.ItemNumbers, itemNum)
		if _, err := tx.Exec(ctx, "INSERT INTO request_details (item_id, answers, steps, approval) VALUES ($1::uuid, $2, $3, $4)", made, answers[i], offers[i].Steps, offers[i].Approval); err != nil {
			return out, err
		}
		if rule := offers[i].Approval; rule != nil {
			// The tasks open once it is approved.
			if err := s.Approvals.Ask(ctx, tx, c, made, *rule, p.ID, forUser, p); err != nil {
				return out, err
			}
		} else if len(offers[i].Steps) > 0 {
			if err := openStep(ctx, tx, c, made, offers[i].Steps, 1, all); err != nil {
				return out, err
			}
		}
	}
	if err := tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", id).Scan(&out.Number); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) send(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[struct {
		// For is the ID of the person who needs it. Without it, it is the sender.
		For   string `json:"for"`
		Items []struct {
			Item    string            `json:"item"`
			Answers map[string]string `json:"answers"`
		} `json:"items"`
	}](w, r)
	if err != nil {
		return err
	}
	if len(in.Items) == 0 || len(in.Items) > maxItems {
		return httpapi.Invalid(map[string]string{"items": fmt.Sprintf("Ask for 1 to %d items.", maxItems)})
	}
	orderItems := make([]OrderItem, len(in.Items))
	for i, it := range in.Items {
		orderItems[i] = OrderItem{Item: it.Item, Answers: it.Answers}
	}
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	var placed Placed
	err = records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		var err error
		placed, err = s.Place(ctx, tx, c, p, in.For, orderItems)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, map[string]string{"id": placed.ID, "number": placed.Number})
	return nil
}

func cut(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// check looks at the answers for one item. It adds what is wrong under at.
func check(ctx context.Context, tx pgx.Tx, c *tables.Catalog, questions []catalog.Question, sent map[string]string, p access.Person, at string, wrong map[string]string) ([]answer, error) {
	known, answers := map[string]bool{}, []answer{}
	for _, q := range questions {
		known[q.Name] = true
		a := answer{Name: q.Name, Label: q.Label, Type: q.Type}
		value := strings.TrimSpace(sent[q.Name])
		if value == "" && q.Type == tables.YesNo {
			value = "false"
		}
		if value == "" {
			if q.Mandatory {
				wrong[at+"answers."+q.Name] = "Enter a value."
			}
		} else {
			var message string
			var err error
			if a.Value, a.Shown, message, err = records.Check(ctx, tx, c, q.Field(), value, p); err != nil {
				return nil, err
			}
			if message != "" {
				wrong[at+"answers."+q.Name] = message
			}
		}
		answers = append(answers, a)
	}
	for name := range sent {
		if !known[name] {
			wrong[at+"item"] = "The questions of this item have changed. Open it again."
		}
	}
	return answers, nil
}

type line struct {
	ID               string    `json:"id"`
	Number           string    `json:"number"`
	ShortDescription string    `json:"shortDescription"`
	State            string    `json:"state"`
	Active           bool      `json:"active"`
	OpenedAt         time.Time `json:"openedAt"`
}

// show turns the state into what people see, and leaves out what p may not read.
func (l *line) show(t *tables.Table, p access.Person) {
	l.Number, l.ShortDescription = p.Shown(t, "number", l.Number), p.Shown(t, "short_description", l.ShortDescription)
	l.State = p.Shown(t, "state", states(t)(l.State))
}

// list has what the person asked for and what others asked for them.
func (s *Service) list(w http.ResponseWriter, r *http.Request, p access.Person) error {
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1<<30 {
			return httpapi.Invalid(map[string]string{"offset": "Enter a whole number, 0 or more."})
		}
		offset = n
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(requestTable)
	visible, args, err := records.Visible(c, requestTable, p, p.ID)
	if err != nil {
		return err
	}
	mine := ` FROM (SELECT id FROM records.sc_request WHERE requested_for = $1::uuid
		UNION SELECT a.id FROM records.task a JOIN records.sc_request q ON q.id = a.id WHERE a.opened_by = $1::uuid) m`
	where := " WHERE m.id IN (" + visible + ")"
	var total int
	if err := s.Tables.DB.QueryRow(r.Context(), "SELECT count(*)"+mine+where, args...).Scan(&total); err != nil {
		return err
	}
	rows, err := s.Tables.DB.Query(r.Context(), `SELECT replace(a.id::text, '-', ''), coalesce(a.number, ''), coalesce(a.short_description, ''), coalesce(a.state, ''), a.active, coalesce(a.opened_at, a.created_at)`+
		mine+" JOIN records.task a ON a.id = m.id"+where+fmt.Sprintf(" ORDER BY m.id DESC LIMIT %d OFFSET %d", page, offset), args...)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	for i := range found {
		found[i].show(t, p)
	}
	if found == nil {
		found = []line{}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"requests": found, "total": total})
	return nil
}

// states returns what people see for a state.
func states(t *tables.Table) func(string) string {
	f := t.Field("state")
	return func(value string) string {
		if f != nil {
			for _, o := range f.Choices {
				if o.Value == value {
					return o.Label
				}
			}
		}
		return value
	}
}

type itemView struct {
	ID       string     `json:"id"`
	Number   string     `json:"number"`
	Name     string     `json:"name"`
	State    string     `json:"state"`
	Active   bool       `json:"active"`
	Answers  []answer   `json:"answers"`
	Tasks    []taskView `json:"tasks"`
	Upcoming []string   `json:"upcoming"`
	// Approvals are who was asked last and what they answered, without
	// those who needn't any more.
	Approvals []approvalView `json:"approvals"`

	steps []catalog.Step
	last  int
}

type approvalView struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type taskView struct {
	ID               string `json:"id"`
	Number           string `json:"number"`
	ShortDescription string `json:"shortDescription"`
	State            string `json:"state"`
	Active           bool   `json:"active"`
}

// get finds a request by its own ID, or by that of one of its items or tasks.
func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		return errNoRequest
	}
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	var out struct {
		line
		OpenedBy     string      `json:"openedBy"`
		RequestedFor string      `json:"requestedFor"`
		Items        []*itemView `json:"items"`
		// Agent says whether the person can open the tasks.
		Agent bool `json:"agent"`
	}
	err = pgx.BeginTxFunc(ctx, s.Tables.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT replace(a.id::text, '-', ''), coalesce(a.number, ''), coalesce(a.short_description, ''), coalesce(a.state, ''), a.active, coalesce(a.opened_at, a.created_at),
			coalesce(o.name, ''), coalesce(f.name, '')
			FROM records.sc_request q JOIN records.task a ON a.id = q.id LEFT JOIN users o ON o.id = a.opened_by LEFT JOIN users f ON f.id = q.requested_for
			WHERE q.id = coalesce((SELECT request FROM records.sc_req_item WHERE id = coalesce((SELECT request_item FROM records.sc_task WHERE id = $1::uuid), $1::uuid)), $1::uuid)`, id).
			Scan(&out.ID, &out.Number, &out.ShortDescription, &out.State, &out.Active, &out.OpenedAt, &out.OpenedBy, &out.RequestedFor)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRequest
		} else if err != nil {
			return err
		}
		if yes, err := records.Readable(ctx, tx, c, requestTable, out.ID, p); err != nil || !yes {
			return errors.Join(err, map[bool]error{true: errNoRequest}[err == nil])
		}
		request, itemOf, taskOf, approvalOf := c.Table(requestTable), c.Table(itemTable), c.Table(taskTable), c.Table("sysapproval_approver")
		out.show(request, p)
		out.OpenedBy, out.RequestedFor = p.Shown(request, "opened_by", out.OpenedBy), p.Shown(request, "requested_for", out.RequestedFor)
		out.Agent, _, _ = p.Records(c.Table(taskTable), tables.Read)
		rows, err := tx.Query(ctx, `SELECT replace(a.id::text, '-', ''), coalesce(a.number, ''), coalesce(a.short_description, ''), coalesce(a.state, ''), a.active,
			coalesce(d.answers, '[]'), coalesce(d.steps, '[]')
			FROM records.sc_req_item i JOIN records.task a ON a.id = i.id LEFT JOIN request_details d ON d.item_id = i.id WHERE i.request = $1::uuid ORDER BY i.id LIMIT 500`, out.ID)
		if err != nil {
			return err
		}
		name := states(c.Table(itemTable))
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*itemView, error) {
			i := &itemView{Tasks: []taskView{}, Upcoming: []string{}, Approvals: []approvalView{}}
			err := row.Scan(&i.ID, &i.Number, &i.Name, &i.State, &i.Active, &i.Answers, &i.steps)
			i.Number, i.Name = p.Shown(itemOf, "number", i.Number), p.Shown(itemOf, "short_description", i.Name)
			i.State = p.Shown(itemOf, "state", name(i.State))
			return i, err
		})
		if err != nil {
			return err
		}
		byID, ids := map[string]*itemView{}, []string{}
		for _, i := range out.Items {
			byID[i.ID], ids = i, append(ids, i.ID)
		}
		rows, err = tx.Query(ctx, `SELECT replace(s.request_item::text, '-', ''), coalesce(s.step, 0)::int, replace(a.id::text, '-', ''), coalesce(a.number, ''), coalesce(a.short_description, ''), coalesce(a.state, ''), a.active
			FROM records.sc_task s JOIN records.task a ON a.id = s.id WHERE s.request_item = ANY($1::text[]::uuid[]) ORDER BY s.id LIMIT 5000`, ids)
		if err != nil {
			return err
		}
		name = states(c.Table(taskTable))
		var of string
		var step int
		var t taskView
		_, err = pgx.ForEachRow(rows, []any{&of, &step, &t.ID, &t.Number, &t.ShortDescription, &t.State, &t.Active}, func() error {
			i := byID[of]
			t.Number, t.ShortDescription = p.Shown(taskOf, "number", t.Number), p.Shown(taskOf, "short_description", t.ShortDescription)
			t.State = p.Shown(taskOf, "state", name(t.State))
			i.Tasks, i.last = append(i.Tasks, t), max(i.last, step)
			return nil
		})
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT replace(a.sysapproval::text, '-', ''), coalesce(d.name, u.name, ''), coalesce(a.state, ''), coalesce(a.comments, '')
			FROM records.sysapproval_approver a LEFT JOIN users u ON u.id = a.approver LEFT JOIN users d ON d.id = a.decided_by
			
			WHERE a.round IN (SELECT DISTINCT ON (task_id) id FROM approval_rounds WHERE task_id = ANY($1::text[]::uuid[]) AND NOT by_flow ORDER BY task_id, id DESC)
			AND a.state <> 'cancelled' ORDER BY a.id`, ids)
		if err != nil {
			return err
		}
		var a approvalView
		_, err = pgx.ForEachRow(rows, []any{&of, &a.Name, &a.State, &a.Reason}, func() error {
			a.Name, a.State = p.Shown(approvalOf, "approver", a.Name), p.Shown(approvalOf, "state", a.State)
			a.Reason = p.Shown(approvalOf, "comments", a.Reason)
			byID[of].Approvals = append(byID[of].Approvals, a)
			return nil
		})
		return err
	})
	if err != nil {
		return err
	}
	named := p.Field(c.Table(taskTable).Field("short_description"), tables.Read)
	for _, i := range out.Items {
		for n := i.last; named && i.Active && n < len(i.steps); n++ {
			i.Upcoming = append(i.Upcoming, i.steps[n].ShortDescription)
		}
	}
	if out.Items == nil {
		out.Items = []*itemView{}
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}
