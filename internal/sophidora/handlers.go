package sophidora

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const incidentTable = "incident"

// maxLinks is how many articles an incident can have. The page shows them all.
const maxLinks = 100

var (
	errNoIncident     = httpapi.Fail(http.StatusNotFound, "There is no such incident.")
	errNoLink         = httpapi.Fail(http.StatusNotFound, "There is no such linked article.")
	errReadOnly       = httpapi.Fail(http.StatusForbidden, "You can't change this incident.")
	errNotConfigured  = httpapi.Fail(http.StatusServiceUnavailable, "Sophidora is not configured.")
	errNotResolved    = httpapi.Fail(http.StatusConflict, "Resolve the incident before starting an article from it.")
	errAlreadyLinked  = httpapi.Fail(http.StatusConflict, "This article is already linked to the incident.")
	errFull           = httpapi.Fail(http.StatusConflict, fmt.Sprintf("An incident can have up to %d articles.", maxLinks))
	errUpstreamFailed = httpapi.Fail(http.StatusBadGateway, "Sophidora couldn't be reached.")
)

// Service answers incident knowledge requests and talks to Sophidora when configured.
type Service struct {
	DB           *pgxpool.Pool
	Tables       *tables.Service
	Auth         *auth.Service
	Client       API
	BaseURL      string
	DefaultSpace string
	Origin       func(*http.Request) string

	mu           sync.Mutex
	defaultSpace string // ID of DefaultSpace, once Sophidora said it
}

// Routes registers the Sophidora integration endpoints under /api/servidora/1.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/sophidora/spaces", s.person(s.spaces))
	mux.HandleFunc("GET "+auth.Path+"/incidents/{id}/articles", s.person(s.list))
	mux.HandleFunc("GET "+auth.Path+"/incidents/{id}/articles/suggestions", s.person(s.suggestions))
	mux.HandleFunc("POST "+auth.Path+"/incidents/{id}/articles", s.person(s.link))
	mux.HandleFunc("DELETE "+auth.Path+"/incidents/{id}/articles/{linkId}", s.person(s.unlink))
	mux.HandleFunc("GET "+auth.Path+"/incidents/{id}/articles/draft", s.person(s.draft))
	mux.HandleFunc("POST "+auth.Path+"/incidents/{id}/articles/create", s.person(s.create))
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

func (s *Service) configured() bool {
	return s.Client != nil
}

// ArticleLink is a knowledge article linked to an incident.
type ArticleLink struct {
	ID                  string    `json:"id"`
	PageID              string    `json:"pageId"`
	Title               string    `json:"title"`
	URL                 string    `json:"url"`
	SpaceID             string    `json:"spaceId"`
	SpaceName           string    `json:"spaceName"`
	CreatedFromIncident bool      `json:"createdFromIncident"`
	LinkedBy            string    `json:"linkedBy"`
	LinkedAt            time.Time `json:"linkedAt"`
}

type listResponse struct {
	Configured   bool          `json:"configured"`
	BaseURL      string        `json:"baseUrl,omitempty"`
	DefaultSpace string        `json:"defaultSpace,omitempty"`
	CanWrite     bool          `json:"canWrite"`
	Resolved     bool          `json:"resolved"`
	Articles     []ArticleLink `json:"articles"`
}

type suggestionsResponse struct {
	Configured  bool         `json:"configured"`
	Query       string       `json:"query"`
	Suggestions []Suggestion `json:"suggestions"`
}

type spacesResponse struct {
	Spaces         []Space `json:"spaces"`
	DefaultSpaceID string  `json:"defaultSpaceId,omitempty"`
}

type linkRequest struct {
	PageID    string `json:"pageId"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	SpaceID   string `json:"spaceId"`
	SpaceName string `json:"spaceName"`
}

// createRequest has what goes into the article. Only what isn't sent comes from
// the incident: a text that someone emptied stays empty.
type createRequest struct {
	SpaceID    string  `json:"spaceId"`
	Title      *string `json:"title"`
	Summary    *string `json:"summary"`
	Resolution *string `json:"resolution"`
}

func (s *Service) spaces(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(incidentTable)
	if t == nil {
		return errNoIncident
	}
	all, some, _ := p.Records(t, tables.Write)
	if !all && len(some) == 0 {
		return errReadOnly
	}
	if !s.configured() {
		return errNotConfigured
	}
	spaces, err := s.Client.ListSpaces(ctx)
	if err != nil {
		return s.mapUpstreamError(r, err)
	}
	if spaces == nil {
		spaces = []Space{}
	}
	httpapi.JSON(w, http.StatusOK, spacesResponse{
		Spaces:         spaces,
		DefaultSpaceID: matchDefaultSpace(spaces, s.DefaultSpace),
	})
	return nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	inc, canWrite, err := s.loadIncident(ctx, id, p, false)
	if err != nil {
		return err
	}
	links, err := s.fetchLinks(ctx, id)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, listResponse{
		Configured:   s.configured(),
		BaseURL:      s.BaseURL,
		DefaultSpace: s.DefaultSpace,
		CanWrite:     canWrite,
		Resolved:     inc.Resolved(),
		Articles:     links,
	})
	return nil
}

func (s *Service) suggestions(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	// The search sees all that Servidora's account may read in Sophidora, so it's
	// only for those who work on the incident, not for who reported it.
	inc, _, err := s.loadIncident(ctx, id, p, true)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		q = BuildSearchQuery(inc)
	}
	if utf8.RuneCountInString(q) > maxSearchLen {
		return httpapi.Invalid(map[string]string{"q": fmt.Sprintf("Enter at most %d characters.", maxSearchLen)})
	}
	limit := defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			return httpapi.Invalid(map[string]string{"limit": fmt.Sprintf("Enter a whole number from 1 to %d.", maxLimit)})
		}
		limit = n
	}
	if !s.configured() {
		httpapi.JSON(w, http.StatusOK, suggestionsResponse{
			Configured:  false,
			Query:       q,
			Suggestions: []Suggestion{},
		})
		return nil
	}
	links, err := s.fetchLinks(ctx, id)
	if err != nil {
		return err
	}
	linkedPages := map[string]bool{}
	for _, l := range links {
		if l.PageID != "" {
			linkedPages[l.PageID] = true
		}
	}
	found, err := s.search(ctx, q, limit+len(linkedPages))
	if err != nil {
		return s.mapUpstreamError(r, err)
	}
	filtered := make([]Suggestion, 0, len(found))
	for _, item := range found {
		if linkedPages[item.PageID] {
			continue
		}
		filtered = append(filtered, item)
		if len(filtered) >= limit {
			break
		}
	}
	httpapi.JSON(w, http.StatusOK, suggestionsResponse{
		Configured:  true,
		Query:       q,
		Suggestions: filtered,
	})
	return nil
}

// search looks in the default space first, then everywhere.
func (s *Service) search(ctx context.Context, q string, limit int) ([]Suggestion, error) {
	var found []Suggestion
	if space := s.defaultSpaceID(ctx); space != "" {
		var err error
		if found, err = s.Client.SearchPages(ctx, q, space, limit); err != nil {
			return nil, err
		}
	}
	if len(found) >= limit {
		return found, nil
	}
	seen := map[string]bool{}
	for _, item := range found {
		seen[item.PageID] = true
	}
	all, err := s.Client.SearchPages(ctx, q, "", limit)
	if err != nil {
		return nil, err
	}
	for _, item := range all {
		if !seen[item.PageID] {
			found = append(found, item)
		}
	}
	return found, nil
}

// defaultSpaceID asks Sophidora once. Without an answer, no space comes first.
func (s *Service) defaultSpaceID(ctx context.Context) string {
	if s.DefaultSpace == "" {
		return ""
	}
	s.mu.Lock()
	known := s.defaultSpace
	s.mu.Unlock()
	if known != "" {
		return known
	}
	spaces, err := s.Client.ListSpaces(ctx)
	if err != nil {
		return ""
	}
	known = matchDefaultSpace(spaces, s.DefaultSpace)
	s.mu.Lock()
	s.defaultSpace = known
	s.mu.Unlock()
	return known
}

func (s *Service) link(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	if _, _, err := s.loadIncident(ctx, id, p, true); err != nil {
		return err
	}
	body, err := httpapi.Read[linkRequest](w, r)
	if err != nil {
		return err
	}
	pageID := strings.TrimSpace(body.PageID)
	title := strings.TrimSpace(body.Title)
	rawURL := strings.TrimSpace(body.URL)
	spaceID := strings.TrimSpace(body.SpaceID)
	spaceName := strings.TrimSpace(body.SpaceName)

	var safeURL string
	if pageID != "" {
		if _, err := cleanPageID(pageID); err != nil {
			return httpapi.Invalid(map[string]string{"pageId": "Enter a valid Sophidora page ID."})
		}
		if !s.configured() {
			return errNotConfigured
		}
		if title == "" || rawURL == "" {
			page, err := s.Client.GetPage(ctx, pageID)
			if err != nil {
				return s.mapUpstreamError(r, err)
			}
			title = strings.TrimSpace(page.Title)
			safeURL = page.URL
			if spaceID == "" {
				spaceID = page.SpaceID
			}
			if spaceName == "" {
				spaceName = page.SpaceName
			}
		} else {
			if s.BaseURL != "" {
				safeURL, err = ValidateSameOriginURL(rawURL, s.BaseURL)
			} else {
				safeURL, err = ValidateLinkURL(rawURL)
			}
			if err != nil {
				return httpapi.Invalid(map[string]string{"url": err.Error()})
			}
		}
	} else {
		problems := map[string]string{}
		if title == "" {
			problems["title"] = "Enter a title."
		} else if utf8.RuneCountInString(title) > maxTitleLen {
			problems["title"] = fmt.Sprintf("Enter at most %d characters.", maxTitleLen)
		}
		var urlErr error
		safeURL, urlErr = ValidateLinkURL(rawURL)
		if urlErr != nil {
			problems["url"] = urlErr.Error()
		}
		if len(problems) > 0 {
			return httpapi.Invalid(problems)
		}
	}
	if utf8.RuneCountInString(title) > maxTitleLen {
		title = truncateRunes(title, maxTitleLen)
	}
	if utf8.RuneCountInString(spaceName) > maxTitleLen {
		spaceName = truncateRunes(spaceName, maxTitleLen)
	}
	if utf8.RuneCountInString(spaceID) > maxPageIDLen {
		spaceID = truncateRunes(spaceID, maxPageIDLen)
	}

	created, err := s.insertLink(ctx, id, p, ArticleLink{
		PageID:    pageID,
		Title:     title,
		URL:       safeURL,
		SpaceID:   spaceID,
		SpaceName: spaceName,
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, created)
	return nil
}

func (s *Service) unlink(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id, linkID := r.Context(), r.PathValue("id"), r.PathValue("linkId")
	if !records.IsID(id) {
		return errNoIncident
	}
	if !records.IsID(linkID) {
		return errNoLink
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	if c.Table(incidentTable) == nil {
		return errNoIncident
	}
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		readable, err := records.Readable(ctx, tx, c, incidentTable, id, p)
		if err != nil {
			return err
		}
		if !readable {
			return errNoIncident
		}
		writable, err := records.Writable(ctx, tx, c, incidentTable, id, p)
		if err != nil {
			return err
		}
		if !writable {
			return errReadOnly
		}
		tag, err := tx.Exec(ctx, `DELETE FROM incident_articles WHERE id = $1::uuid AND incident_id = $2::uuid`, linkID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNoLink
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) draft(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	inc, _, err := s.loadIncident(ctx, id, p, true)
	if err != nil {
		return err
	}
	if !inc.Resolved() {
		return errNotResolved
	}
	httpapi.JSON(w, http.StatusOK, BuildDraft(inc, s.incidentURL(r, id), s.configured()))
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx, id := r.Context(), r.PathValue("id")
	inc, _, err := s.loadIncident(ctx, id, p, true)
	if err != nil {
		return err
	}
	if !s.configured() {
		return errNotConfigured
	}
	if !inc.Resolved() {
		return errNotResolved
	}
	body, err := httpapi.Read[createRequest](w, r)
	if err != nil {
		return err
	}
	draft := BuildDraft(inc, s.incidentURL(r, id), true)

	sent := func(value *string, otherwise string) string {
		if value == nil {
			return otherwise
		}
		return strings.TrimSpace(*value)
	}
	title := sent(body.Title, draft.Title)
	summary := sent(body.Summary, draft.Summary)
	resolution := sent(body.Resolution, draft.Resolution)

	problems := map[string]string{}
	if title == "" {
		problems["title"] = "Enter a title."
	}
	if utf8.RuneCountInString(title) > maxTitleLen {
		problems["title"] = fmt.Sprintf("Enter at most %d characters.", maxTitleLen)
	}
	if utf8.RuneCountInString(summary) > maxBodyPart {
		problems["summary"] = fmt.Sprintf("Enter at most %d characters.", maxBodyPart)
	}
	if utf8.RuneCountInString(resolution) > maxBodyPart {
		problems["resolution"] = fmt.Sprintf("Enter at most %d characters.", maxBodyPart)
	}

	spaceID := strings.TrimSpace(body.SpaceID)
	spaceName := ""
	if spaceID != "" || s.DefaultSpace != "" {
		spaces, err := s.Client.ListSpaces(ctx)
		if err != nil {
			return s.mapUpstreamError(r, err)
		}
		if spaceID == "" {
			spaceID = matchDefaultSpace(spaces, s.DefaultSpace)
		}
		for _, sp := range spaces {
			if sp.ID == spaceID {
				spaceName = sp.Name
				break
			}
		}
	}
	if spaceID == "" {
		problems["spaceId"] = "Choose a space."
	}
	if len(problems) > 0 {
		return httpapi.Invalid(problems)
	}

	links, err := s.fetchLinks(ctx, id)
	if err != nil {
		return err
	}
	if len(links) >= maxLinks {
		return errFull
	}

	// From here on, an article without a link would be lost. It's finished even if
	// the person closes the page.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*httpTimeout)
	defer cancel()
	storageHTML := RenderStorageHTML(summary, resolution, draft.Category, inc.Number, s.incidentURL(r, id))
	page, err := s.Client.CreatePage(ctx, CreatePageRequest{
		SpaceID:     spaceID,
		Title:       title,
		StorageHTML: storageHTML,
	})
	if err != nil {
		return s.mapUpstreamError(r, err)
	}
	if page.SpaceName != "" {
		spaceName = page.SpaceName
	}

	created, err := s.insertLink(ctx, id, p, ArticleLink{
		PageID:              page.ID,
		Title:               page.Title,
		URL:                 page.URL,
		SpaceID:             page.SpaceID,
		SpaceName:           spaceName,
		CreatedFromIncident: true,
	})
	if err != nil {
		slog.Error("an article was made but not linked", "incident", id, "page", page.ID, "error", err)
		return httpapi.Fail(http.StatusInternalServerError, "The article was made in Sophidora, but couldn't be linked. Link it by its URL instead of making it again: "+page.URL)
	}
	httpapi.JSON(w, http.StatusCreated, created)
	return nil
}

func (s *Service) insertLink(ctx context.Context, incidentID string, p access.Person, item ArticleLink) (ArticleLink, error) {
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return ArticleLink{}, err
	}
	var out ArticleLink
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		readable, err := records.Readable(ctx, tx, c, incidentTable, incidentID, p)
		if err != nil {
			return err
		}
		if !readable {
			return errNoIncident
		}
		writable, err := records.Writable(ctx, tx, c, incidentTable, incidentID, p)
		if err != nil {
			return err
		}
		if !writable {
			return errReadOnly
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM incident_articles WHERE incident_id = $1::uuid`, incidentID).Scan(&count); err != nil {
			return err
		}
		if count >= maxLinks {
			return errFull
		}
		err = tx.QueryRow(ctx, `INSERT INTO incident_articles (incident_id, page_id, title, url, space_id, space_name, created_from_incident, linked_by)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8::uuid)
			RETURNING replace(id::text, '-', ''), page_id, title, url, space_id, space_name, created_from_incident, linked_at`,
			incidentID, item.PageID, item.Title, item.URL, item.SpaceID, item.SpaceName, item.CreatedFromIncident, p.ID).
			Scan(&out.ID, &out.PageID, &out.Title, &out.URL, &out.SpaceID, &out.SpaceName, &out.CreatedFromIncident, &out.LinkedAt)
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return errAlreadyLinked
			}
			return err
		}
		out.LinkedBy = p.Name
		return nil
	})
	return out, err
}

func (s *Service) fetchLinks(ctx context.Context, incidentID string) ([]ArticleLink, error) {
	rows, err := s.DB.Query(ctx, `SELECT replace(a.id::text, '-', ''), a.page_id, a.title, a.url, a.space_id, a.space_name,
			a.created_from_incident, coalesce(u.name, ''), a.linked_at
		FROM incident_articles a
		LEFT JOIN users u ON u.id = a.linked_by
		WHERE a.incident_id = $1::uuid
		ORDER BY a.linked_at DESC, a.id DESC`, incidentID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ArticleLink])
	if err != nil {
		return nil, err
	}
	if found == nil {
		found = []ArticleLink{}
	}
	return found, nil
}

// loadIncident checks read (and optionally write) access on the incident and
// returns only the fields the person is allowed to read.
func (s *Service) loadIncident(ctx context.Context, id string, p access.Person, needWrite bool) (IncidentSnapshot, bool, error) {
	if !records.IsID(id) {
		return IncidentSnapshot{}, false, errNoIncident
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return IncidentSnapshot{}, false, err
	}
	t := c.Table(incidentTable)
	if t == nil {
		return IncidentSnapshot{}, false, errNoIncident
	}
	canField := func(name string) bool {
		f := t.Field(name)
		return f != nil && p.Field(f, tables.Read)
	}
	var inc IncidentSnapshot
	var canWrite bool
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		readable, err := records.Readable(ctx, tx, c, incidentTable, id, p)
		if err != nil {
			return err
		}
		if !readable {
			return errNoIncident
		}
		canWrite, err = records.Writable(ctx, tx, c, incidentTable, id, p)
		if err != nil {
			return err
		}
		if needWrite && !canWrite {
			return errReadOnly
		}
		var number, shortDesc, desc, category, subcategory, state, closeCode, closeNotes string
		err = tx.QueryRow(ctx, `SELECT coalesce(t.number, ''), coalesce(t.short_description, ''), coalesce(t.description, ''),
				coalesce(i.category, ''), coalesce(i.subcategory, ''), coalesce(t.state, i.incident_state, ''),
				coalesce(i.close_code, ''), coalesce(i.close_notes, '')
			FROM records.incident i
			JOIN records.task t ON t.id = i.id
			WHERE i.id = $1::uuid`, id).
			Scan(&number, &shortDesc, &desc, &category, &subcategory, &state, &closeCode, &closeNotes)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoIncident
		}
		if err != nil {
			return err
		}
		inc = IncidentSnapshot{ID: id, State: state}
		if canField("number") {
			inc.Number = number
		}
		if canField("short_description") {
			inc.ShortDescription = shortDesc
		}
		if canField("description") {
			inc.Description = desc
		}
		if canField("category") {
			inc.Category = choiceLabel(t, "category", category)
		}
		if canField("subcategory") {
			inc.Subcategory = subcategory
		}
		if canField("close_code") {
			inc.CloseCode = choiceLabel(t, "close_code", closeCode)
		}
		if canField("close_notes") {
			inc.CloseNotes = closeNotes
		}
		return nil
	})
	return inc, canWrite, err
}

func choiceLabel(t *tables.Table, field, value string) string {
	if value == "" {
		return ""
	}
	f := t.Field(field)
	if f == nil {
		return value
	}
	for _, ch := range f.Choices {
		if ch.Value == value {
			return ch.Label
		}
	}
	return value
}

func matchDefaultSpace(spaces []Space, configured string) string {
	want := strings.TrimSpace(configured)
	if want == "" {
		return ""
	}
	for _, sp := range spaces {
		if sp.ID == want || strings.EqualFold(sp.Key, want) {
			return sp.ID
		}
	}
	return ""
}

func (s *Service) incidentURL(r *http.Request, id string) string {
	if s.Origin == nil {
		return ""
	}
	origin := strings.TrimSuffix(s.Origin(r), "/")
	if origin == "" {
		return ""
	}
	return origin + "/records/incident?open=incident/" + id
}

func (s *Service) mapUpstreamError(r *http.Request, err error) error {
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		switch upstream.Status {
		case http.StatusNotFound:
			return httpapi.Fail(http.StatusNotFound, "That Sophidora page or space wasn't found.")
		case http.StatusConflict:
			msg := upstream.Message
			if msg == "" {
				msg = "A Sophidora page with that title already exists in this space."
			}
			return httpapi.Fail(http.StatusConflict, msg)
		case http.StatusBadRequest:
			msg := upstream.Message
			if msg == "" {
				msg = "Sophidora refused the request."
			}
			return httpapi.Fail(http.StatusBadRequest, msg)
		case http.StatusUnauthorized, http.StatusForbidden:
			slog.Warn("sophidora rejected credentials", "status", upstream.Status, "path", r.URL.Path)
			return httpapi.Fail(http.StatusBadGateway, "Sophidora rejected the configured credentials.")
		}
	}
	// What Sophidora says can repeat texts of the incident, so only the status is logged.
	switch {
	case r.Context().Err() != nil:
	case upstream != nil:
		slog.Warn("sophidora request failed", "path", r.URL.Path, "status", upstream.Status)
	default:
		slog.Warn("sophidora request failed", "path", r.URL.Path, "error", err)
	}
	return errUpstreamFailed
}
