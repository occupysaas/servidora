// Package portal serves the self-service portal for requesters: reporting a
// problem, following one's own incidents and requests, and loading safe site
// branding. Every read and write enforces table access rules and excludes
// staff-only notes and fields.
package portal

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	pageSize       = 60
	maxSearch      = 200
	maxShortDesc   = 255
	maxDescription = 32000
	maxBrandName   = 80
	maxLogoPath    = 200
	maxKnowURL     = 500

	incidentTable = "incident"
	requestTable  = "sc_request"
)

var (
	errNoIncident = httpapi.Fail(http.StatusNotFound, "This incident doesn't exist, or you can't see it.")
	hexColor      = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// Branding holds optional, minimal site branding (name, same-origin logo,
// colour, and optional external articles link). Empty strings mean defaults.
type Branding struct {
	Name         string `json:"name"`
	Logo         string `json:"logo"`
	Color        string `json:"color"`
	KnowledgeURL string `json:"knowledgeUrl"`
}

// Validate checks Branding values so unsafe URLs, path traversal, or invalid
// colours never reach the browser.
func (b Branding) Validate() (Branding, error) {
	out := Branding{
		Name:         strings.TrimSpace(b.Name),
		Logo:         strings.TrimSpace(b.Logo),
		Color:        strings.TrimSpace(b.Color),
		KnowledgeURL: strings.TrimSpace(b.KnowledgeURL),
	}
	if utf8.RuneCountInString(out.Name) > maxBrandName {
		return Branding{}, fmt.Errorf("SERVIDORA_PORTAL_NAME must be at most %d characters", maxBrandName)
	}
	if out.Logo != "" {
		if len(out.Logo) > maxLogoPath || !strings.HasPrefix(out.Logo, "/") || strings.HasPrefix(out.Logo, "//") ||
			strings.Contains(out.Logo, "..") || strings.ContainsAny(out.Logo, "\\ \t\r\n") {
			return Branding{}, errors.New("SERVIDORA_PORTAL_LOGO must be a same-origin path starting with /")
		}
	}
	if out.Color != "" && !hexColor.MatchString(out.Color) {
		return Branding{}, errors.New("SERVIDORA_PORTAL_COLOR must be a 6-digit hex colour such as #d7141a")
	}
	if out.KnowledgeURL != "" {
		if len(out.KnowledgeURL) > maxKnowURL {
			return Branding{}, fmt.Errorf("SERVIDORA_KNOWLEDGE_URL must be at most %d characters", maxKnowURL)
		}
		u, err := url.Parse(out.KnowledgeURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return Branding{}, errors.New("SERVIDORA_KNOWLEDGE_URL must be an http:// or https:// address")
		}
	}
	return out, nil
}

// Service answers self-service portal requests.
type Service struct {
	DB        *pgxpool.Pool
	Tables    *tables.Service
	Auth      *auth.Service
	Records   *records.Service
	Approvals *approvals.Service
	Branding  Branding
}

// Routes registers the portal endpoints under Servidora's API.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/portal/branding", httpapi.Handle(s.branding))
	mux.HandleFunc("GET "+auth.Path+"/portal/home", s.person(s.home))
	mux.HandleFunc("GET "+auth.Path+"/portal/tickets", s.person(s.tickets))
	mux.HandleFunc("POST "+auth.Path+"/portal/incidents", s.person(s.createIncident))
	mux.HandleFunc("GET "+auth.Path+"/portal/incidents/{id}", s.person(s.getIncident))
}

func (s *Service) person(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

func (s *Service) branding(w http.ResponseWriter, _ *http.Request) error {
	httpapi.JSON(w, http.StatusOK, s.Branding)
	return nil
}

type choiceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type incidentFormOptions struct {
	Categories      []choiceOption `json:"categories"`
	Urgencies       []choiceOption `json:"urgencies"`
	DefaultCategory string         `json:"defaultCategory"`
	DefaultUrgency  string         `json:"defaultUrgency"`
}

func activeChoices(t *tables.Table, fieldName string) ([]choiceOption, string) {
	out := []choiceOption{}
	if t == nil {
		return out, ""
	}
	f := t.Field(fieldName)
	if f == nil {
		return out, ""
	}
	for _, c := range f.Choices {
		if c.Active {
			out = append(out, choiceOption{Value: c.Value, Label: c.Label})
		}
	}
	return out, f.Default
}

func choiceLabel(t *tables.Table, fieldName, value string) string {
	if value == "" || t == nil {
		return value
	}
	f := t.Field(fieldName)
	if f == nil {
		return value
	}
	for _, c := range f.Choices {
		if c.Value == value {
			return c.Label
		}
	}
	return value
}

// may says whether there can be records of t with which the person may do action.
func may(p access.Person, t *tables.Table, action string) bool {
	all, some, _ := p.Records(t, action)
	return all || len(some) > 0
}

// own is a query for what the person asked for or reported, and may still read.
// Fields that they may not read are empty in it. Its arguments start with args.
//
// The two halves of the condition are about two tables. As one with OR, it would
// read every ticket there is.
func own(c *tables.Catalog, p access.Person, kind string, args []any) (string, []any, error) {
	name, extra, link := incidentTable, "x.category", "caller_id"
	if kind == "request" {
		name, extra, link = requestTable, "NULL", "requested_for"
	}
	t := c.Table(name)
	if t == nil || !may(p, t, tables.Read) {
		return "", args, nil
	}
	visible, args, err := records.Visible(c, name, p, args...)
	if err != nil {
		return "", nil, err
	}
	show := func(field, sql string) string {
		if f := t.Field(field); f == nil || !p.Field(f, tables.Read) {
			return "''::text"
		}
		return "coalesce(" + sql + ", '')::text"
	}
	return fmt.Sprintf(`SELECT '%s'::text AS kind, t.id, %s AS number, %s AS short_description, %s AS state, t.active,
		%s AS category, %s AS priority, coalesce(t.opened_at, t.created_at) AS opened_at, t.updated_at
		FROM records.%s x JOIN records.task t ON t.id = x.id
		WHERE x.id IN (SELECT id FROM records.%[7]s WHERE %[8]s = $1::uuid
			UNION SELECT id FROM records.task WHERE opened_by = $1::uuid AND class = %[9]d)
		AND x.id IN (%[10]s)`, kind, show("number", "t.number"), show("short_description", "t.short_description"),
		show("state", "t.state"), show("category", extra), show("priority", "t.priority"), name, link, t.ID, visible), args, nil
}

// mine is a query for the tickets of the kinds, or empty if the person may read none.
func mine(c *tables.Catalog, p access.Person, kinds []string, args ...any) (string, []any, error) {
	var parts []string
	for _, kind := range kinds {
		sql, all, err := own(c, p, kind, args)
		if err != nil {
			return "", nil, err
		}
		if args = all; sql != "" {
			parts = append(parts, sql)
		}
	}
	if len(parts) == 0 {
		return "", args, nil
	}
	return "WITH mine AS MATERIALIZED (" + strings.Join(parts, " UNION ALL ") + ") ", args, nil
}

func (s *Service) home(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	incTable := c.Table(incidentTable)
	canReport := incTable != nil && may(p, incTable, tables.Create)

	openTickets := 0
	sql, args, err := mine(c, p, []string{"incident", "request"}, p.ID)
	if err != nil {
		return err
	}
	if sql != "" {
		if err := s.DB.QueryRow(ctx, sql+"SELECT count(*) FROM mine WHERE active", args...).Scan(&openTickets); err != nil {
			return err
		}
	}
	waitingApprovals, err := s.Approvals.WaitingCount(ctx, p.ID)
	if err != nil {
		return err
	}
	categories, defCategory := activeChoices(incTable, "category")
	urgencies, defUrgency := activeChoices(incTable, "urgency")

	httpapi.JSON(w, http.StatusOK, map[string]any{
		"openTickets":      openTickets,
		"waitingApprovals": waitingApprovals,
		"canReportProblem": canReport,
		"knowledgeUrl":     s.Branding.KnowledgeURL,
		"incidentForm": incidentFormOptions{
			Categories:      categories,
			Urgencies:       urgencies,
			DefaultCategory: defCategory,
			DefaultUrgency:  defUrgency,
		},
	})
	return nil
}

type ticketLine struct {
	Kind             string    `json:"kind"`
	ID               string    `json:"id"`
	Number           string    `json:"number"`
	ShortDescription string    `json:"shortDescription"`
	State            string    `json:"state"`
	Active           bool      `json:"active"`
	Category         string    `json:"category"`
	Priority         string    `json:"priority"`
	OpenedAt         time.Time `json:"openedAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

func (s *Service) tickets(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	q := r.URL.Query()
	kind := strings.TrimSpace(q.Get("kind"))
	status := strings.TrimSpace(q.Get("status"))
	text := strings.TrimSpace(q.Get("text"))
	offset := 0

	wrong := map[string]string{}
	if kind != "" && kind != "incident" && kind != "request" {
		wrong["kind"] = "Choose incident, request, or leave empty."
	}
	if status != "" && status != "open" && status != "closed" {
		wrong["status"] = "Choose open, closed, or leave empty."
	}
	if utf8.RuneCountInString(text) > maxSearch {
		wrong["text"] = fmt.Sprintf("Enter at most %d characters.", maxSearch)
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1<<30 {
			wrong["offset"] = "Enter a whole number, 0 or more."
		}
		offset = n
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	incTable := c.Table(incidentTable)
	reqTable := c.Table(requestTable)
	kinds := []string{"incident", "request"}
	if kind != "" {
		kinds = []string{kind}
	}
	found := []ticketLine{}
	var openCount, closedCount, total int
	sql, args, err := mine(c, p, kinds, p.ID, text)
	if err != nil {
		return err
	}
	if sql != "" {
		sql += ", hits AS (SELECT * FROM mine WHERE $2 = '' OR strpos(lower(number), lower($2)) > 0 OR strpos(lower(short_description), lower($2)) > 0) "
		// The counts and the rows are of the same moment.
		err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, sql+"SELECT count(*) FILTER (WHERE active), count(*) FILTER (WHERE NOT active) FROM hits", args...).Scan(&openCount, &closedCount); err != nil {
				return err
			}
			filter := "TRUE"
			switch total = openCount + closedCount; status {
			case "open":
				total, filter = openCount, "active"
			case "closed":
				total, filter = closedCount, "NOT active"
			}
			args = append(args, pageSize, offset)
			rows, err := tx.Query(ctx, sql+fmt.Sprintf(`SELECT kind, replace(id::text, '-', ''), number, short_description, state, active, category, priority, opened_at, updated_at
				FROM hits WHERE %s ORDER BY updated_at DESC, id DESC LIMIT $%d OFFSET $%d`, filter, len(args)-1, len(args)), args...)
			if err != nil {
				return err
			}
			found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ticketLine])
			return err
		})
		if err != nil {
			return err
		}
	}
	for i := range found {
		if found[i].Kind == "incident" {
			found[i].State = choiceLabel(incTable, "state", found[i].State)
			found[i].Category = choiceLabel(incTable, "category", found[i].Category)
			found[i].Priority = choiceLabel(incTable, "priority", found[i].Priority)
		} else {
			found[i].State = choiceLabel(reqTable, "state", found[i].State)
			found[i].Priority = choiceLabel(reqTable, "priority", found[i].Priority)
		}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"tickets":     found,
		"total":       total,
		"openCount":   openCount,
		"closedCount": closedCount,
	})
	return nil
}

type newIncidentRequest struct {
	ShortDescription string `json:"shortDescription"`
	Description      string `json:"description"`
	Category         string `json:"category"`
	Urgency          string `json:"urgency"`
}

// ours puts what is wrong with a field under the name that it has in the portal.
// The form doesn't have the other fields, so the message says it for those.
func ours(err error) error {
	var known *httpapi.Error
	if !errors.As(err, &known) || len(known.Fields) == 0 {
		return err
	}
	names := map[string]string{"short_description": "shortDescription", "description": "description", "category": "category", "urgency": "urgency"}
	fields, rest := map[string]string{}, []string{}
	for _, name := range slices.Sorted(maps.Keys(known.Fields)) {
		if name2, ok := names[name]; ok {
			fields[name2] = known.Fields[name]
		} else {
			rest = append(rest, name+": "+known.Fields[name])
		}
	}
	if len(rest) > 0 {
		return httpapi.Fail(known.Status, strings.Join(rest, " "))
	}
	return httpapi.Invalid(fields)
}

func isValidActiveChoice(t *tables.Table, fieldName, value string) bool {
	if t == nil {
		return false
	}
	f := t.Field(fieldName)
	if f == nil {
		return false
	}
	for _, c := range f.Choices {
		if c.Active && c.Value == value {
			return true
		}
	}
	return false
}

func (s *Service) createIncident(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	in, err := httpapi.Read[newIncidentRequest](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	incTable := c.Table(incidentTable)
	if incTable == nil {
		return httpapi.Fail(http.StatusNotFound, "Incidents are not available.")
	}

	shortDesc := strings.TrimSpace(in.ShortDescription)
	desc := strings.TrimSpace(in.Description)
	category := strings.TrimSpace(in.Category)
	urgency := strings.TrimSpace(in.Urgency)

	wrong := map[string]string{}
	switch {
	case shortDesc == "":
		wrong["shortDescription"] = "Enter a short summary of the problem."
	case !utf8.ValidString(shortDesc) || strings.ContainsRune(shortDesc, 0):
		wrong["shortDescription"] = "The summary contains characters that can't be stored."
	case utf8.RuneCountInString(shortDesc) > maxShortDesc:
		wrong["shortDescription"] = fmt.Sprintf("Enter at most %d characters.", maxShortDesc)
	}
	switch {
	case !utf8.ValidString(desc) || strings.ContainsRune(desc, 0):
		wrong["description"] = "The details contain characters that can't be stored."
	case utf8.RuneCountInString(desc) > maxDescription:
		wrong["description"] = fmt.Sprintf("Enter at most %d characters.", maxDescription)
	}
	if category == "" {
		_, category = activeChoices(incTable, "category")
	} else if !isValidActiveChoice(incTable, "category", category) {
		wrong["category"] = "Choose one of the available categories."
	}
	if urgency == "" {
		_, urgency = activeChoices(incTable, "urgency")
	} else if !isValidActiveChoice(incTable, "urgency", urgency) {
		wrong["urgency"] = "Choose one of the available urgency levels."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	values := map[string]any{
		"short_description": shortDesc,
		"contact_type":      "self_service",
		"caller_id":         p.ID,
		"opened_by":         p.ID,
	}
	if desc != "" {
		values["description"] = desc
	}
	if category != "" {
		values["category"] = category
	}
	if urgency != "" {
		values["urgency"] = urgency
	}

	var id, number string
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		var createErr error
		id, createErr = s.Records.Save(ctx, tx, c, incTable, "", values, false, p)
		if createErr != nil {
			return ours(createErr)
		}
		return tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", id).Scan(&number)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, map[string]string{"id": id, "number": number})
	return nil
}

type incidentDetail struct {
	ID               string     `json:"id"`
	Number           string     `json:"number"`
	ShortDescription string     `json:"shortDescription"`
	Description      string     `json:"description"`
	State            string     `json:"state"`
	StateValue       string     `json:"stateValue"`
	Active           bool       `json:"active"`
	Category         string     `json:"category"`
	Urgency          string     `json:"urgency"`
	Priority         string     `json:"priority"`
	Caller           string     `json:"caller"`
	OpenedBy         string     `json:"openedBy"`
	OpenedAt         time.Time  `json:"openedAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	ResolvedAt       *time.Time `json:"resolvedAt"`
	ClosedAt         *time.Time `json:"closedAt"`
	CloseCode        string     `json:"closeCode"`
	CloseNotes       string     `json:"closeNotes"`
}

func (s *Service) getIncident(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoIncident
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	incTable := c.Table(incidentTable)
	if incTable == nil {
		return errNoIncident
	}

	var out incidentDetail
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		yes, err := records.Readable(ctx, tx, c, incidentTable, id, p)
		if err != nil {
			return err
		}
		if !yes {
			return errNoIncident
		}
		var stateVal, catVal, urgVal, priVal, closeCodeVal string
		err = tx.QueryRow(ctx, `SELECT replace(t.id::text, '-', ''), coalesce(t.number, ''),
			coalesce(t.short_description, ''), coalesce(t.description, ''),
			coalesce(t.state, ''), t.active,
			coalesce(i.category, ''), coalesce(i.urgency, ''), coalesce(t.priority, ''),
			coalesce(caller.name, ''), coalesce(opener.name, ''),
			coalesce(t.opened_at, t.created_at), t.updated_at,
			i.resolved_at, t.closed_at,
			coalesce(i.close_code, ''), coalesce(i.close_notes, '')
			FROM records.incident i
			JOIN records.task t ON t.id = i.id
			LEFT JOIN users caller ON caller.id = i.caller_id
			LEFT JOIN users opener ON opener.id = t.opened_by
			WHERE i.id = $1::uuid`, id).Scan(
			&out.ID, &out.Number,
			&out.ShortDescription, &out.Description,
			&stateVal, &out.Active,
			&catVal, &urgVal, &priVal,
			&out.Caller, &out.OpenedBy,
			&out.OpenedAt, &out.UpdatedAt,
			&out.ResolvedAt, &out.ClosedAt,
			&closeCodeVal, &out.CloseNotes,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoIncident
		}
		if err != nil {
			return err
		}
		for name, value := range map[string]*string{
			"number": &out.Number, "short_description": &out.ShortDescription, "description": &out.Description,
			"state": &stateVal, "category": &catVal, "urgency": &urgVal, "priority": &priVal,
			"caller_id": &out.Caller, "opened_by": &out.OpenedBy, "close_code": &closeCodeVal, "close_notes": &out.CloseNotes,
		} {
			if !p.Field(incTable.Field(name), tables.Read) {
				*value = ""
			}
		}
		if !p.Field(incTable.Field("resolved_at"), tables.Read) {
			out.ResolvedAt = nil
		}
		if !p.Field(incTable.Field("closed_at"), tables.Read) {
			out.ClosedAt = nil
		}
		out.StateValue = stateVal
		out.State = choiceLabel(incTable, "state", stateVal)
		out.Category = choiceLabel(incTable, "category", catVal)
		out.Urgency = choiceLabel(incTable, "urgency", urgVal)
		out.Priority = choiceLabel(incTable, "priority", priVal)
		out.CloseCode = choiceLabel(incTable, "close_code", closeCodeVal)
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}
