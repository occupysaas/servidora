package gidora

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	netmail "net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	minWebhookSecret = 16
	maxWebhookSecret = 255
	maxWebhookBody   = 1 << 20
	maxSummaryRunes  = 255
	maxDescRunes     = 20000
	maxIssues        = 100 // for one record; the page shows them all
)

var projectKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,39}$`)

// Service connects Servidora incidents and problems with a Gidora server.
type Service struct {
	DB       *pgxpool.Pool
	Tables   *tables.Service
	Auth     *auth.Service
	URL      string   // public URL of Servidora for issue backlinks, optional
	Networks Networks // extra allowed outbound CIDRs (SERVIDORA_GIDORA_NETWORKS)
}

// Routes registers all Gidora API endpoints.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/gidora/settings", s.Auth.RequireAdministrator(s.getSettings))
	mux.HandleFunc("PUT "+auth.Path+"/gidora/settings", s.Auth.RequireAdministrator(s.saveSettings))
	mux.HandleFunc("DELETE "+auth.Path+"/gidora/settings", s.Auth.RequireAdministrator(s.deleteSettings))
	mux.HandleFunc("POST "+auth.Path+"/gidora/test", s.Auth.RequireAdministrator(s.testConnection))
	mux.HandleFunc("GET "+auth.Path+"/gidora/projects", s.person(s.projects))
	mux.HandleFunc("GET "+auth.Path+"/gidora/projects/{project}/issue-types", s.person(s.issueTypes))
	mux.HandleFunc("GET "+auth.Path+"/gidora/records/{table}/{id}/issues", s.person(s.listRecordIssues))
	mux.HandleFunc("POST "+auth.Path+"/gidora/records/{table}/{id}/issues", s.person(s.createRecordIssue))
	mux.HandleFunc("POST "+auth.Path+"/gidora/issues/{id}/sync", s.person(s.syncIssue))
	mux.HandleFunc("DELETE "+auth.Path+"/gidora/issues/{id}", s.person(s.unlinkIssue))
	mux.HandleFunc("POST "+auth.Path+"/gidora/webhook", httpapi.Handle(s.webhook))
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

type storedSettings struct {
	baseURL          string
	email            string
	apiToken         string
	defaultProject   string
	defaultIssueType string
	webhookSecret    string
	updatedAt        time.Time
	updatedBy        string
}

type settingsView struct {
	Configured       bool       `json:"configured"`
	BaseURL          string     `json:"baseUrl"`
	Email            string     `json:"email"`
	HasToken         bool       `json:"hasToken"`
	DefaultProject   string     `json:"defaultProject"`
	DefaultIssueType string     `json:"defaultIssueType"`
	HasWebhookSecret bool       `json:"hasWebhookSecret"`
	WebhookURL       string     `json:"webhookUrl"`
	UpdatedAt        *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy        string     `json:"updatedBy,omitempty"`
}

// LinkedIssue is a Gidora issue linked to a Servidora incident or problem.
type LinkedIssue struct {
	ID              string    `json:"id"`
	Table           string    `json:"table"`
	RecordID        string    `json:"recordId"`
	IssueID         string    `json:"issueId"`
	IssueKey        string    `json:"issueKey"`
	ProjectKey      string    `json:"projectKey"`
	IssueType       string    `json:"issueType"`
	Summary         string    `json:"summary"`
	StatusName      string    `json:"statusName"`
	StatusCategory  string    `json:"statusCategory"`
	PriorityName    string    `json:"priorityName"`
	ResolutionName  string    `json:"resolutionName"`
	IssueURL        string    `json:"issueUrl"`
	DeletedInGidora bool      `json:"deletedInGidora"`
	CreatedBy       string    `json:"createdBy"`
	CreatedAt       time.Time `json:"createdAt"`
	SyncedAt        time.Time `json:"syncedAt"`
}

func (s *Service) loadSettings(ctx context.Context) (storedSettings, bool, error) {
	var cfg storedSettings
	err := s.DB.QueryRow(ctx, `SELECT base_url, email, api_token, default_project, default_issue_type, webhook_secret, updated_at, updated_by
		FROM gidora_settings WHERE id = 1`).
		Scan(&cfg.baseURL, &cfg.email, &cfg.apiToken, &cfg.defaultProject, &cfg.defaultIssueType, &cfg.webhookSecret, &cfg.updatedAt, &cfg.updatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedSettings{}, false, nil
	}
	if err != nil {
		return storedSettings{}, false, err
	}
	return cfg, true, nil
}

func (s *Service) webhookEndpoint(r *http.Request) string {
	origin := s.URL
	if origin == "" && s.Auth != nil && s.Auth.Origin != nil {
		origin = s.Auth.Origin(r)
	}
	if origin == "" {
		return auth.Path + "/gidora/webhook"
	}
	return strings.TrimRight(origin, "/") + auth.Path + "/gidora/webhook"
}

func (s *Service) settingsResponse(r *http.Request, cfg storedSettings, ok bool) settingsView {
	view := settingsView{
		Configured:       ok,
		DefaultIssueType: "Bug",
		WebhookURL:       s.webhookEndpoint(r),
	}
	if !ok {
		return view
	}
	view.BaseURL = cfg.baseURL
	view.Email = cfg.email
	view.HasToken = cfg.apiToken != ""
	view.DefaultProject = cfg.defaultProject
	view.DefaultIssueType = cfg.defaultIssueType
	if view.DefaultIssueType == "" {
		view.DefaultIssueType = "Bug"
	}
	view.HasWebhookSecret = cfg.webhookSecret != ""
	ts := cfg.updatedAt
	view.UpdatedAt = &ts
	view.UpdatedBy = cfg.updatedBy
	return view
}

func (s *Service) getSettings(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	cfg, ok, err := s.loadSettings(r.Context())
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, s.settingsResponse(r, cfg, ok))
	return nil
}

type settingsInput struct {
	BaseURL            string `json:"baseUrl"`
	Email              string `json:"email"`
	APIToken           string `json:"apiToken"`
	DefaultProject     string `json:"defaultProject"`
	DefaultIssueType   string `json:"defaultIssueType"`
	WebhookSecret      string `json:"webhookSecret"`
	ClearWebhookSecret bool   `json:"clearWebhookSecret"`
}

func validateSettingsInput(in settingsInput, existing storedSettings, hasExisting bool) (storedSettings, map[string]string) {
	errs := map[string]string{}
	baseURL, err := ValidateBaseURL(in.BaseURL)
	if err != nil {
		errs["baseUrl"] = err.Error()
	}
	email := strings.TrimSpace(in.Email)
	if a, err := netmail.ParseAddress(email); err != nil || a.Address != email {
		errs["email"] = "Enter a valid email address."
	}
	token := strings.TrimSpace(in.APIToken)
	if token == "" {
		// The token is only for the server and the account that it was entered for.
		if hasExisting && existing.apiToken != "" && existing.baseURL == baseURL && existing.email == strings.ToLower(email) {
			token = existing.apiToken
		} else {
			errs["apiToken"] = "Enter an API token."
		}
	}
	project := strings.ToUpper(strings.TrimSpace(in.DefaultProject))
	if project != "" && !projectKeyPattern.MatchString(project) {
		errs["defaultProject"] = "Use letters, digits and _, starting with a letter."
	}
	issueType := strings.TrimSpace(in.DefaultIssueType)
	if issueType == "" {
		issueType = "Bug"
	} else if utf8.RuneCountInString(issueType) > 100 {
		errs["defaultIssueType"] = "Use at most 100 characters."
	}
	secret := existing.webhookSecret
	if in.ClearWebhookSecret {
		secret = ""
	} else if in.WebhookSecret != "" {
		if n := utf8.RuneCountInString(in.WebhookSecret); n < minWebhookSecret || n > maxWebhookSecret {
			errs["webhookSecret"] = fmt.Sprintf("Use %d to %d characters.", minWebhookSecret, maxWebhookSecret)
		} else {
			secret = in.WebhookSecret
		}
	}
	return storedSettings{
		baseURL:          baseURL,
		email:            strings.ToLower(email),
		apiToken:         token,
		defaultProject:   project,
		defaultIssueType: issueType,
		webhookSecret:    secret,
	}, errs
}

func (s *Service) saveSettings(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[settingsInput](w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var saved storedSettings
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		var existing storedSettings
		var hasExisting bool
		err := tx.QueryRow(ctx, `SELECT base_url, email, api_token, default_project, default_issue_type, webhook_secret
			FROM gidora_settings WHERE id = 1 FOR UPDATE`).
			Scan(&existing.baseURL, &existing.email, &existing.apiToken, &existing.defaultProject, &existing.defaultIssueType, &existing.webhookSecret)
		if err == nil {
			hasExisting = true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		next, fieldErrs := validateSettingsInput(in, existing, hasExisting)
		if len(fieldErrs) > 0 {
			return httpapi.Invalid(fieldErrs)
		}
		err = tx.QueryRow(ctx, `INSERT INTO gidora_settings (id, base_url, email, api_token, default_project, default_issue_type, webhook_secret, updated_at, updated_by)
			VALUES (1, $1, $2, $3, $4, $5, $6, now(), $7)
			ON CONFLICT (id) DO UPDATE SET
				base_url = EXCLUDED.base_url,
				email = EXCLUDED.email,
				api_token = EXCLUDED.api_token,
				default_project = EXCLUDED.default_project,
				default_issue_type = EXCLUDED.default_issue_type,
				webhook_secret = EXCLUDED.webhook_secret,
				updated_at = now(),
				updated_by = EXCLUDED.updated_by
			RETURNING updated_at`,
			next.baseURL, next.email, next.apiToken, next.defaultProject, next.defaultIssueType, next.webhookSecret, u.Email).
			Scan(&next.updatedAt)
		if err != nil {
			return err
		}
		next.updatedBy = u.Email
		saved = next
		return history.Log(ctx, tx, u.Email, history.GidoraChanged, "gidora", "", map[string]any{
			"name":             next.baseURL,
			"baseUrl":          next.baseURL,
			"email":            next.email,
			"defaultProject":   next.defaultProject,
			"defaultIssueType": next.defaultIssueType,
			"hasWebhookSecret": next.webhookSecret != "",
		})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, s.settingsResponse(r, saved, true))
	return nil
}

func (s *Service) deleteSettings(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx := r.Context()
	err := records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM gidora_settings WHERE id = 1")
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return history.Log(ctx, tx, u.Email, history.GidoraChanged, "gidora", "", map[string]any{
			"name":       "disconnected",
			"configured": false,
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) testConnection(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	var in struct {
		BaseURL  string `json:"baseUrl"`
		Email    string `json:"email"`
		APIToken string `json:"apiToken"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		var err error
		in, err = httpapi.Read[struct {
			BaseURL  string `json:"baseUrl"`
			Email    string `json:"email"`
			APIToken string `json:"apiToken"`
		}](w, r)
		if err != nil {
			return err
		}
	}
	existing, hasExisting, err := s.loadSettings(r.Context())
	if err != nil {
		return err
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	email := strings.TrimSpace(in.Email)
	token := strings.TrimSpace(in.APIToken)
	if baseURL == "" && hasExisting {
		baseURL = existing.baseURL
	}
	if email == "" && hasExisting {
		email = existing.email
	}
	errs := map[string]string{}
	clean, err := ValidateBaseURL(baseURL)
	if token == "" && hasExisting && clean == existing.baseURL && strings.ToLower(email) == existing.email {
		token = existing.apiToken
	}
	if err != nil {
		errs["baseUrl"] = err.Error()
	}
	if a, err := netmail.ParseAddress(email); err != nil || a.Address != email {
		errs["email"] = "Enter a valid email address."
	}
	if token == "" {
		errs["apiToken"] = "Enter an API token."
	}
	if len(errs) > 0 {
		return httpapi.Invalid(errs)
	}
	client, err := NewClient(baseURL, email, token, s.Networks)
	if err != nil {
		return httpapi.Invalid(map[string]string{"baseUrl": err.Error()})
	}
	acct, err := client.Myself(r.Context())
	if err != nil {
		return mapUpstreamError(err)
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"accountId":    acct.AccountID,
		"displayName":  acct.DisplayName,
		"emailAddress": acct.EmailAddress,
	})
	return nil
}

// canBrowseGidora reports whether p is an administrator or has write access to
// incident or problem (including conditional write rules).
func canBrowseGidora(c *tables.Catalog, p access.Person) bool {
	if p.Everything() {
		return true
	}
	for _, name := range []string{"incident", "problem"} {
		t := c.Table(name)
		if t == nil {
			continue
		}
		all, conds, _ := p.Records(t, tables.Write)
		if all || len(conds) > 0 {
			return true
		}
	}
	return false
}

// eligibleTable reports whether t is incident, problem, or a table extending
// either of them under the task hierarchy.
func eligibleTable(t *tables.Table) bool {
	if t == nil {
		return false
	}
	chain := t.Chain()
	if len(chain) == 0 || chain[0].Name != "task" {
		return false
	}
	for _, ancestor := range chain {
		if ancestor.Name == "incident" || ancestor.Name == "problem" {
			return true
		}
	}
	return false
}

func (s *Service) configuredClient(ctx context.Context) (*Client, storedSettings, error) {
	cfg, ok, err := s.loadSettings(ctx)
	if err != nil {
		return nil, storedSettings{}, err
	}
	if !ok {
		return nil, storedSettings{}, httpapi.Fail(http.StatusPreconditionFailed, "Gidora is not configured yet.")
	}
	client, err := NewClient(cfg.baseURL, cfg.email, cfg.apiToken, s.Networks)
	if err != nil {
		return nil, storedSettings{}, httpapi.Fail(http.StatusBadRequest, err.Error())
	}
	return client, cfg, nil
}

func (s *Service) projects(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	if !canBrowseGidora(c, p) {
		return httpapi.Fail(http.StatusForbidden, "You do not have access to Gidora projects.")
	}
	client, _, err := s.configuredClient(r.Context())
	if err != nil {
		return err
	}
	projects, err := client.Projects(r.Context())
	if err != nil {
		return mapUpstreamError(err)
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"projects": projects})
	return nil
}

func (s *Service) issueTypes(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	if !canBrowseGidora(c, p) {
		return httpapi.Fail(http.StatusForbidden, "You do not have access to Gidora issue types.")
	}
	project := strings.ToUpper(strings.TrimSpace(r.PathValue("project")))
	if !projectKeyPattern.MatchString(project) {
		return httpapi.Invalid(map[string]string{"project": "Choose a valid project key."})
	}
	client, _, err := s.configuredClient(r.Context())
	if err != nil {
		return err
	}
	types, err := client.IssueTypes(r.Context(), project)
	if err != nil {
		return mapUpstreamError(err)
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"issueTypes": types})
	return nil
}

// belongs says whether the record is in the table. Administrators may read and
// change everything, so asking for their permission doesn't tell.
func belongs(ctx context.Context, tx pgx.Tx, t *tables.Table, id string) (yes bool, err error) {
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+t.SQL()+" WHERE id = $1::uuid)", id).Scan(&yes)
	return yes, err
}

func (s *Service) listRecordIssues(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	tableName, id := r.PathValue("table"), r.PathValue("id")
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(tableName)
	if !eligibleTable(t) {
		return httpapi.Fail(http.StatusBadRequest, "Gidora issues can only be linked to incidents or problems.")
	}
	gone := httpapi.Fail(http.StatusNotFound, "There is no such record.")
	if !records.IsID(id) {
		return gone
	}
	cfg, configured, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	var canWrite bool
	var list []LinkedIssue
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		readable, err := records.Readable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if !readable {
			return gone
		}
		if found, err := belongs(ctx, tx, t, id); err != nil {
			return err
		} else if !found {
			return gone
		}
		canWrite, err = records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
				issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
				priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at
			FROM gidora_issues WHERE record_id = $1::uuid ORDER BY created_at DESC, id DESC`, id)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[LinkedIssue])
		return err
	})
	if err != nil {
		return err
	}
	if list == nil {
		list = []LinkedIssue{}
	}
	defaultType := cfg.defaultIssueType
	if defaultType == "" {
		defaultType = "Bug"
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"configured":       configured,
		"canCreate":        configured && canWrite,
		"canUnlink":        canWrite,
		"defaultProject":   cfg.defaultProject,
		"defaultIssueType": defaultType,
		"issues":           list,
	})
	return nil
}

type recordSummary struct {
	tableLabel       string
	number           string
	shortDescription string
	description      string
	priorityLabel    string
	stateLabel       string
}

func choiceLabel(t *tables.Table, fieldName, value string) string {
	if value == "" || t == nil {
		return ""
	}
	f := t.Field(fieldName)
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

func (s *Service) createRecordIssue(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	tableName, id := r.PathValue("table"), r.PathValue("id")
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(tableName)
	if !eligibleTable(t) {
		return httpapi.Fail(http.StatusBadRequest, "Gidora issues can only be made from incidents or problems.")
	}
	gone := httpapi.Fail(http.StatusNotFound, "There is no such record.")
	if !records.IsID(id) {
		return gone
	}
	in, err := httpapi.Read[struct {
		ProjectKey  string  `json:"projectKey"`
		IssueType   string  `json:"issueType"`
		Summary     string  `json:"summary"`
		Description *string `json:"description"` // empty stays empty
	}](w, r)
	if err != nil {
		return err
	}
	client, cfg, err := s.configuredClient(ctx)
	if err != nil {
		return err
	}

	var rec recordSummary
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		readable, err := records.Readable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if !readable {
			return gone
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if !writable {
			return httpapi.Fail(http.StatusForbidden, "You cannot create a Gidora issue for this record.")
		}
		if found, err := belongs(ctx, tx, t, id); err != nil {
			return err
		} else if !found {
			return gone
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM gidora_issues WHERE record_id = $1::uuid", id).Scan(&count); err != nil {
			return err
		}
		if count >= maxIssues {
			return httpapi.Fail(http.StatusConflict, fmt.Sprintf("A record can have up to %d Gidora issues.", maxIssues))
		}
		var number, shortDesc, desc, priority, state string
		err = tx.QueryRow(ctx, `SELECT coalesce(number, ''), coalesce(short_description, ''), coalesce(description, ''),
			coalesce(priority, ''), coalesce(state, '') FROM records.task WHERE id = $1::uuid`, id).
			Scan(&number, &shortDesc, &desc, &priority, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return gone
		}
		if err != nil {
			return err
		}
		rec.tableLabel = t.Label
		if f := t.Field("number"); f != nil && p.Field(f, tables.Read) {
			rec.number = number
		}
		if f := t.Field("short_description"); f != nil && p.Field(f, tables.Read) {
			rec.shortDescription = shortDesc
		}
		if f := t.Field("description"); f != nil && p.Field(f, tables.Read) {
			rec.description = desc
		}
		if f := t.Field("priority"); f != nil && p.Field(f, tables.Read) {
			rec.priorityLabel = choiceLabel(t, "priority", priority)
		}
		if f := t.Field("state"); f != nil && p.Field(f, tables.Read) {
			rec.stateLabel = choiceLabel(t, "state", state)
		}
		return nil
	})
	if err != nil {
		return err
	}

	projectKey := strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	if projectKey == "" {
		projectKey = cfg.defaultProject
	}
	issueType := strings.TrimSpace(in.IssueType)
	if issueType == "" {
		issueType = cfg.defaultIssueType
	}
	if issueType == "" {
		issueType = "Bug"
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		if rec.number != "" && rec.shortDescription != "" {
			summary = rec.number + ": " + rec.shortDescription
		} else if rec.shortDescription != "" {
			summary = rec.shortDescription
		} else {
			summary = rec.number
		}
	}
	fieldErrs := map[string]string{}
	if projectKey == "" {
		fieldErrs["projectKey"] = "Choose a Gidora project."
	} else if !projectKeyPattern.MatchString(projectKey) {
		fieldErrs["projectKey"] = "Use a valid Gidora project key."
	}
	if utf8.RuneCountInString(issueType) > 100 {
		fieldErrs["issueType"] = "Use at most 100 characters."
	}
	if summary == "" {
		fieldErrs["summary"] = "Enter a summary."
	} else if utf8.RuneCountInString(summary) > maxSummaryRunes {
		fieldErrs["summary"] = fmt.Sprintf("Use at most %d characters.", maxSummaryRunes)
	}
	descText := strings.TrimSpace(rec.description)
	if in.Description != nil {
		descText = strings.TrimSpace(*in.Description)
	}
	if utf8.RuneCountInString(descText) > maxDescRunes {
		fieldErrs["description"] = fmt.Sprintf("Use at most %d characters.", maxDescRunes)
	}
	if len(fieldErrs) > 0 {
		return httpapi.Invalid(fieldErrs)
	}

	// Build ADF description noting who in Servidora created the issue (G1 decision).
	var lines []string
	sourceLabel := rec.tableLabel
	if rec.number != "" {
		sourceLabel = rec.tableLabel + " " + rec.number
	}
	lines = append(lines, fmt.Sprintf("Created from Servidora %s by %s (%s).", sourceLabel, p.Name, p.Email))
	if rec.priorityLabel != "" || rec.stateLabel != "" {
		var meta []string
		if rec.priorityLabel != "" {
			meta = append(meta, "Priority: "+rec.priorityLabel)
		}
		if rec.stateLabel != "" {
			meta = append(meta, "State: "+rec.stateLabel)
		}
		lines = append(lines, strings.Join(meta, " | "))
	}
	if rec.shortDescription != "" && !strings.Contains(summary, rec.shortDescription) {
		lines = append(lines, rec.shortDescription)
	}
	if descText != "" {
		lines = append(lines, descText)
	}
	linkHref := ""
	if s.URL != "" {
		linkHref = strings.TrimRight(s.URL, "/") + "/records/" + t.Name + "?open=" + t.Name + "/" + id
	}
	adf := PlainDocument(strings.Join(lines, "\n"), "Open "+sourceLabel+" in Servidora", linkHref)

	// From here on, an issue without a link would be lost. It's finished even if
	// the person closes the page.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*requestTimeout)
	defer cancel()
	// Outbound calls stay outside any database transaction.
	created, err := client.CreateIssue(ctx, CreateRequest{
		ProjectKey:  projectKey,
		IssueType:   issueType,
		Summary:     summary,
		Description: adf,
	})
	if err != nil {
		return mapUpstreamError(err)
	}

	remote := RemoteIssue{
		ID:         created.ID,
		Key:        strings.ToUpper(created.Key),
		ProjectKey: projectKey,
		IssueType:  issueType,
		Summary:    summary,
	}
	if fetched, err := client.GetIssue(ctx, created.Key); err == nil {
		if fetched.ID != "" {
			remote.ID = fetched.ID
		}
		if fetched.Key != "" {
			remote.Key = fetched.Key
		}
		if fetched.ProjectKey != "" {
			remote.ProjectKey = fetched.ProjectKey
		}
		if fetched.IssueType != "" {
			remote.IssueType = fetched.IssueType
		}
		if fetched.Summary != "" {
			remote.Summary = fetched.Summary
		}
		if fetched.StatusName != "" {
			remote.StatusName = fetched.StatusName
		}
		if fetched.StatusCategory != "" {
			remote.StatusCategory = fetched.StatusCategory
		}
		remote.PriorityName = fetched.PriorityName
		remote.ResolutionName = fetched.ResolutionName
	}

	issueURL := SafeIssueURL(cfg.baseURL, remote.Key)
	var saved LinkedIssue
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO gidora_issues
			(server, table_name, record_id, issue_id, issue_key, project_key, issue_type, summary,
			 status_name, status_category, priority_name, resolution_name, issue_url, created_by, created_by_name)
			VALUES ($15, $1, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::uuid, $14)
			RETURNING replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
				issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
				priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at`,
			t.Name, id, remote.ID, remote.Key, remote.ProjectKey, remote.IssueType, remote.Summary,
			remote.StatusName, remote.StatusCategory, remote.PriorityName, remote.ResolutionName,
			issueURL, p.ID, p.Name, cfg.baseURL).
			Scan(&saved.ID, &saved.Table, &saved.RecordID,
				&saved.IssueID, &saved.IssueKey, &saved.ProjectKey, &saved.IssueType, &saved.Summary,
				&saved.StatusName, &saved.StatusCategory, &saved.PriorityName, &saved.ResolutionName,
				&saved.IssueURL, &saved.DeletedInGidora, &saved.CreatedBy, &saved.CreatedAt, &saved.SyncedAt)
		return err
	})
	if err != nil {
		slog.Error("a Gidora issue was made but not linked", "record", id, "issue", remote.Key, "error", err)
		return httpapi.Fail(http.StatusInternalServerError, "The issue was made in Gidora, but couldn't be linked. Don't make it again: "+remote.Key+" "+issueURL)
	}
	httpapi.JSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Service) syncIssue(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	linkID := r.PathValue("id")
	gone := httpapi.Fail(http.StatusNotFound, "There is no such linked issue.")
	if !records.IsID(linkID) {
		return gone
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	client, cfg, err := s.configuredClient(ctx)
	if err != nil {
		return err
	}
	var current LinkedIssue
	var server string
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
				issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
				priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at, server
			FROM gidora_issues WHERE id = $1::uuid`, linkID).
			Scan(&current.ID, &current.Table, &current.RecordID,
				&current.IssueID, &current.IssueKey, &current.ProjectKey, &current.IssueType, &current.Summary,
				&current.StatusName, &current.StatusCategory, &current.PriorityName, &current.ResolutionName,
				&current.IssueURL, &current.DeletedInGidora, &current.CreatedBy, &current.CreatedAt, &current.SyncedAt, &server)
		if errors.Is(err, pgx.ErrNoRows) {
			return gone
		}
		if err != nil {
			return err
		}
		if c.Table(current.Table) == nil {
			return gone
		}
		readable, err := records.Readable(ctx, tx, c, current.Table, current.RecordID, p)
		if err != nil {
			return err
		}
		if !readable {
			return gone
		}
		return nil
	})
	if err != nil {
		return err
	}

	if server != cfg.baseURL {
		return httpapi.Fail(http.StatusConflict, "This issue is in another Gidora than the one that is connected: "+server)
	}
	lookup := current.IssueKey
	if current.IssueID != "" {
		lookup = current.IssueID
	}
	remote, fetchErr := client.GetIssue(ctx, lookup)
	var updated LinkedIssue
	switch {
	case errors.Is(fetchErr, ErrIssueNotFound):
		err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `UPDATE gidora_issues
				SET deleted_in_gidora = true, status_category = 'deleted', synced_at = now()
				WHERE id = $1::uuid AND synced_at = $2
				RETURNING replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
					issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
					priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at`, linkID, current.SyncedAt).
				Scan(&updated.ID, &updated.Table, &updated.RecordID,
					&updated.IssueID, &updated.IssueKey, &updated.ProjectKey, &updated.IssueType, &updated.Summary,
					&updated.StatusName, &updated.StatusCategory, &updated.PriorityName, &updated.ResolutionName,
					&updated.IssueURL, &updated.DeletedInGidora, &updated.CreatedBy, &updated.CreatedAt, &updated.SyncedAt)
		})
	case fetchErr != nil:
		return mapUpstreamError(fetchErr)
	default:
		issueID := remote.ID
		if issueID == "" {
			issueID = current.IssueID
		}
		issueKey := remote.Key
		if issueKey == "" {
			issueKey = current.IssueKey
		}
		projectKey := remote.ProjectKey
		if projectKey == "" {
			projectKey = current.ProjectKey
		}
		issueType := remote.IssueType
		if issueType == "" {
			issueType = current.IssueType
		}
		summary := remote.Summary
		if summary == "" {
			summary = current.Summary
		}
		issueURL := SafeIssueURL(cfg.baseURL, issueKey)
		err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `UPDATE gidora_issues
				SET issue_id = $2, issue_key = $3, project_key = $4, issue_type = $5, summary = $6,
					status_name = $7, status_category = $8, priority_name = $9, resolution_name = $10,
					issue_url = $11, deleted_in_gidora = false, synced_at = now()
				WHERE id = $1::uuid AND synced_at = $12
				RETURNING replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
					issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
					priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at`,
				linkID, issueID, issueKey, projectKey, issueType, summary,
				remote.StatusName, remote.StatusCategory, remote.PriorityName, remote.ResolutionName, issueURL, current.SyncedAt).
				Scan(&updated.ID, &updated.Table, &updated.RecordID,
					&updated.IssueID, &updated.IssueKey, &updated.ProjectKey, &updated.IssueType, &updated.Summary,
					&updated.StatusName, &updated.StatusCategory, &updated.PriorityName, &updated.ResolutionName,
					&updated.IssueURL, &updated.DeletedInGidora, &updated.CreatedBy, &updated.CreatedAt, &updated.SyncedAt)
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// A webhook was faster, and knows more than the answer from before it.
		var rows pgx.Rows
		if rows, err = s.DB.Query(ctx, `SELECT replace(id::text, '-', ''), table_name, replace(record_id::text, '-', ''),
				issue_id, issue_key, project_key, issue_type, summary, status_name, status_category,
				priority_name, resolution_name, issue_url, deleted_in_gidora, created_by_name, created_at, synced_at
			FROM gidora_issues WHERE id = $1::uuid`, linkID); err == nil {
			updated, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[LinkedIssue])
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return gone
		}
	}
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, updated)
	return nil
}

func (s *Service) unlinkIssue(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	linkID := r.PathValue("id")
	gone := httpapi.Fail(http.StatusNotFound, "There is no such linked issue.")
	if !records.IsID(linkID) {
		return gone
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		var tableName, recordID string
		err := tx.QueryRow(ctx, `SELECT table_name, replace(record_id::text, '-', '') FROM gidora_issues WHERE id = $1::uuid FOR UPDATE`, linkID).
			Scan(&tableName, &recordID)
		if errors.Is(err, pgx.ErrNoRows) {
			return gone
		}
		if err != nil {
			return err
		}
		if c.Table(tableName) == nil {
			return gone
		}
		readable, err := records.Readable(ctx, tx, c, tableName, recordID, p)
		if err != nil {
			return err
		}
		if !readable {
			return gone
		}
		writable, err := records.Writable(ctx, tx, c, tableName, recordID, p)
		if err != nil {
			return err
		}
		if !writable {
			return httpapi.Fail(http.StatusForbidden, "You cannot unlink a Gidora issue from this record.")
		}
		_, err = tx.Exec(ctx, "DELETE FROM gidora_issues WHERE id = $1::uuid", linkID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// VerifySignature checks Gidora's X-Hub-Signature ("sha256=<hex>") in constant time.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" {
		return false
	}
	hexSig, ok := strings.CutPrefix(strings.TrimSpace(header), "sha256=")
	if !ok || len(hexSig) != sha256.Size*2 {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func (s *Service) webhook(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpapi.Fail(http.StatusRequestEntityTooLarge, "The request body is too large.")
		}
		return httpapi.Fail(http.StatusBadRequest, "Could not read the request body.")
	}
	cfg, configured, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	if !configured || cfg.webhookSecret == "" {
		return httpapi.Fail(http.StatusUnauthorized, "Webhook signing is not configured.")
	}
	if !VerifySignature(cfg.webhookSecret, rawBody, r.Header.Get("X-Hub-Signature")) {
		return httpapi.Fail(http.StatusUnauthorized, "The webhook signature is not valid.")
	}
	var payload struct {
		Timestamp    int64    `json:"timestamp"`
		WebhookEvent string   `json:"webhookEvent"`
		Issue        rawIssue `json:"issue"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return httpapi.Fail(http.StatusBadRequest, "The webhook body is not valid JSON.")
	}
	deliveryID := strings.TrimSpace(r.Header.Get("X-Atlassian-Webhook-Identifier"))
	if len(deliveryID) > 200 {
		deliveryID = deliveryID[:200]
	}

	status := "ignored"
	var updated int64
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		// Prune old delivery receipts so the table stays bounded.
		if _, err := tx.Exec(ctx, "DELETE FROM gidora_webhook_deliveries WHERE received_at < now() - interval '7 days'"); err != nil {
			return err
		}
		if deliveryID != "" {
			var inserted string
			err := tx.QueryRow(ctx, `INSERT INTO gidora_webhook_deliveries (delivery_id, event_type)
				VALUES ($1, $2) ON CONFLICT (delivery_id) DO NOTHING RETURNING delivery_id`, deliveryID, payload.WebhookEvent).
				Scan(&inserted)
			if errors.Is(err, pgx.ErrNoRows) {
				status = "duplicate"
				return nil
			}
			if err != nil {
				return err
			}
		}
		switch payload.WebhookEvent {
		case "gidora:test":
			status = "ok"
			return nil
		case "jira:issue_created", "jira:issue_updated":
			issue := payload.Issue.normalize()
			if issue.ID == "" && issue.Key == "" {
				return nil
			}
			issueURL := SafeIssueURL(cfg.baseURL, issue.Key)
			tag, err := tx.Exec(ctx, `UPDATE gidora_issues
				SET issue_id = CASE WHEN $1 <> '' THEN $1 ELSE issue_id END,
					issue_key = CASE WHEN $2 <> '' THEN $2 ELSE issue_key END,
					project_key = CASE WHEN $3 <> '' THEN $3 ELSE project_key END,
					issue_type = CASE WHEN $4 <> '' THEN $4 ELSE issue_type END,
					summary = CASE WHEN $5 <> '' THEN $5 ELSE summary END,
					status_name = CASE WHEN $6 <> '' THEN $6 ELSE status_name END,
					status_category = CASE WHEN $7 <> '' THEN $7 ELSE status_category END,
					priority_name = CASE WHEN $8 <> '' THEN $8 ELSE priority_name END,
					resolution_name = $9,
					issue_url = CASE WHEN $10 <> '' THEN $10 ELSE issue_url END,
					deleted_in_gidora = false,
					synced_at = now(),
					last_event_at = greatest(last_event_at, $11)
				WHERE server = $12 AND (($1 <> '' AND issue_id = $1) OR ($2 <> '' AND issue_key = $2 AND ($1 = '' OR issue_id = '')))
				  AND ($11 = 0 OR $11 >= last_event_at)`,
				issue.ID, issue.Key, issue.ProjectKey, issue.IssueType, issue.Summary,
				issue.StatusName, issue.StatusCategory, issue.PriorityName, issue.ResolutionName,
				issueURL, payload.Timestamp, cfg.baseURL)
			if err != nil {
				return err
			}
			updated = tag.RowsAffected()
			status = "ok"
			return nil
		case "jira:issue_deleted":
			issue := payload.Issue.normalize()
			if issue.ID == "" && issue.Key == "" {
				return nil
			}
			tag, err := tx.Exec(ctx, `UPDATE gidora_issues
				SET deleted_in_gidora = true, status_category = 'deleted', synced_at = now(),
					last_event_at = greatest(last_event_at, $3)
				WHERE server = $4 AND (($1 <> '' AND issue_id = $1) OR ($2 <> '' AND issue_key = $2 AND ($1 = '' OR issue_id = '')))
				  AND ($3 = 0 OR $3 >= last_event_at)`,
				issue.ID, issue.Key, payload.Timestamp, cfg.baseURL)
			if err != nil {
				return err
			}
			updated = tag.RowsAffected()
			status = "ok"
			return nil
		default:
			status = "ignored"
			return nil
		}
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"status": status, "updated": updated})
	return nil
}

func mapUpstreamError(err error) error {
	var ue *UpstreamError
	if errors.As(err, &ue) {
		switch ue.Status {
		case http.StatusBadRequest:
			return httpapi.Fail(http.StatusBadRequest, ue.Message)
		default:
			return httpapi.Fail(http.StatusBadGateway, ue.Message)
		}
	}
	return err
}
