package inbound

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/mail"
)

const (
	inboundTokenPrefix = "servidora_in_"
	maxTemplateName    = 100
	maxTemplateSubject = 255
	maxTemplateBody    = 20_000
	maxAllowedDomains  = 100
)

var domainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Routes registers the email administration and inbound ingestion endpoints.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/email/settings", s.Auth.RequireAdministrator(s.getSettings))
	mux.HandleFunc("PUT "+auth.Path+"/email/settings", s.Auth.RequireAdministrator(s.putSettings))
	mux.HandleFunc("POST "+auth.Path+"/email/token", s.Auth.RequireAdministrator(s.rotateToken))
	mux.HandleFunc("DELETE "+auth.Path+"/email/token", s.Auth.RequireAdministrator(s.revokeToken))
	mux.HandleFunc("GET "+auth.Path+"/email/templates", s.Auth.RequireAdministrator(s.listTemplates))
	mux.HandleFunc("PUT "+auth.Path+"/email/templates/{event}", s.Auth.RequireAdministrator(s.putTemplate))
	mux.HandleFunc("GET "+auth.Path+"/email/log", s.Auth.RequireAdministrator(s.listLog))
	mux.HandleFunc("POST "+auth.Path+"/email/inbound", httpapi.Handle(s.handleInbound))
}

func (s *Service) getSettings(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	cfg, hasToken, err := loadSettings(r.Context(), s.DB)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"settings":        cfg,
		"hasInboundToken": hasToken,
		"smtpConfigured":  s.SMTPServer != "",
		"smtpFrom":        s.SMTPFrom,
		"smtpServer":      s.SMTPServer,
	})
	return nil
}

// settingsUpdate has all settings. One that is missing isn't the same as false.
type settingsUpdate struct {
	Enabled         *bool     `json:"enabled"`
	ReplyTo         *string   `json:"replyTo"`
	UnknownSender   *string   `json:"unknownSender"`
	AllowedDomains  *[]string `json:"allowedDomains"`
	VerifiedBy      *string   `json:"verifiedBy"`
	NotifyOnCreate  *bool     `json:"notifyOnCreate"`
	NotifyOnComment *bool     `json:"notifyOnComment"`
	NotifyOnAssign  *bool     `json:"notifyOnAssign"`
	NotifyOnResolve *bool     `json:"notifyOnResolve"`
}

func (u settingsUpdate) settings() (Settings, error) {
	var cfg Settings
	wrong := map[string]string{}
	take(wrong, "enabled", u.Enabled, &cfg.Enabled)
	take(wrong, "replyTo", u.ReplyTo, &cfg.ReplyTo)
	take(wrong, "unknownSender", u.UnknownSender, &cfg.UnknownSender)
	take(wrong, "allowedDomains", u.AllowedDomains, &cfg.AllowedDomains)
	take(wrong, "verifiedBy", u.VerifiedBy, &cfg.VerifiedBy)
	take(wrong, "notifyOnCreate", u.NotifyOnCreate, &cfg.NotifyOnCreate)
	take(wrong, "notifyOnComment", u.NotifyOnComment, &cfg.NotifyOnComment)
	take(wrong, "notifyOnAssign", u.NotifyOnAssign, &cfg.NotifyOnAssign)
	take(wrong, "notifyOnResolve", u.NotifyOnResolve, &cfg.NotifyOnResolve)
	if len(wrong) > 0 {
		return cfg, httpapi.Invalid(wrong)
	}
	return cfg, nil
}

func take[T any](wrong map[string]string, name string, from, to *T) {
	if from == nil {
		wrong[name] = "Send all settings."
		return
	}
	*to = *from
}

func validateSettings(cfg *Settings) error {
	wrong := map[string]string{}
	cfg.VerifiedBy = strings.ToLower(strings.TrimSpace(cfg.VerifiedBy))
	if cfg.VerifiedBy != "" && (len(cfg.VerifiedBy) > 253 || !domainRe.MatchString(cfg.VerifiedBy)) {
		wrong["verifiedBy"] = "Enter the name of a server like mx.example.com."
	}
	cfg.ReplyTo = strings.TrimSpace(cfg.ReplyTo)
	if cfg.ReplyTo != "" {
		if strings.ContainsAny(cfg.ReplyTo, "\r\n\x00") {
			wrong["replyTo"] = "Enter a valid email address."
		} else if a, err := netmail.ParseAddress(cfg.ReplyTo); err != nil || a.Address != cfg.ReplyTo {
			wrong["replyTo"] = "Enter a valid email address."
		} else {
			cfg.ReplyTo = strings.ToLower(a.Address)
		}
	}
	switch cfg.UnknownSender {
	case "reject", "create_user", "guest_incident":
	default:
		wrong["unknownSender"] = "Choose reject, create_user, or guest_incident."
	}
	if len(cfg.AllowedDomains) > maxAllowedDomains {
		wrong["allowedDomains"] = fmt.Sprintf("Enter at most %d domains.", maxAllowedDomains)
	} else {
		cleanDomains := make([]string, 0, len(cfg.AllowedDomains))
		seen := map[string]bool{}
		for _, raw := range cfg.AllowedDomains {
			d := strings.ToLower(strings.TrimSpace(raw))
			if d == "" {
				continue
			}
			if !domainRe.MatchString(d) || len(d) > 253 {
				wrong["allowedDomains"] = "Enter domain names like example.com."
				break
			}
			if !seen[d] {
				seen[d] = true
				cleanDomains = append(cleanDomains, d)
			}
		}
		cfg.AllowedDomains = cleanDomains
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
}

func (s *Service) putSettings(w http.ResponseWriter, r *http.Request, u auth.User) error {
	sent, err := httpapi.Read[settingsUpdate](w, r)
	if err != nil {
		return err
	}
	req, err := sent.settings()
	if err != nil {
		return err
	}
	if err := validateSettings(&req); err != nil {
		return err
	}
	var hasToken bool
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		// One after another, so that the log knows what each replaced.
		if _, err := tx.Exec(r.Context(), "SELECT FROM email_settings WHERE id = 1 FOR UPDATE"); err != nil {
			return err
		}
		oldCfg, err := loadSettingsTx(r.Context(), tx)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `UPDATE email_settings SET
			enabled = $1, reply_to = $2, unknown_sender = $3, allowed_domains = $4,
			notify_on_create = $5, notify_on_comment = $6, notify_on_assign = $7, notify_on_resolve = $8,
			updated_at = date_trunc('second', now()), updated_by = $9, verified_by = $10
			WHERE id = 1
			RETURNING inbound_token_hash IS NOT NULL`,
			req.Enabled, req.ReplyTo, req.UnknownSender, req.AllowedDomains,
			req.NotifyOnCreate, req.NotifyOnComment, req.NotifyOnAssign, req.NotifyOnResolve,
			u.Email, req.VerifiedBy,
		).Scan(&hasToken); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.EmailSettingsChanged, "email_settings", "", map[string]any{
			"old": oldCfg,
			"new": req,
		})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"settings":        req,
		"hasInboundToken": hasToken,
		"smtpConfigured":  s.SMTPServer != "",
		"smtpFrom":        s.SMTPFrom,
		"smtpServer":      s.SMTPServer,
	})
	return nil
}

func (s *Service) rotateToken(w http.ResponseWriter, r *http.Request, u auth.User) error {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	token := inboundTokenPrefix + hex.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE email_settings
			SET inbound_token_hash = $1, updated_at = date_trunc('second', now()), updated_by = $2
			WHERE id = 1`, sum[:], u.Email); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.EmailTokenChanged, "email_settings", "", map[string]any{
			"name": "rotated",
		})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, map[string]any{"token": token})
	return nil
}

func (s *Service) revokeToken(w http.ResponseWriter, r *http.Request, u auth.User) error {
	err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE email_settings
			SET inbound_token_hash = NULL, updated_at = date_trunc('second', now()), updated_by = $1
			WHERE id = 1`, u.Email); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.EmailTokenChanged, "email_settings", "", map[string]any{
			"name": "revoked",
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type templateItem struct {
	Event     string    `json:"event"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	Subject   string    `json:"subject"`
	Body      string    `json:"body"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

type templateUpdate struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (s *Service) listTemplates(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	rows, err := s.DB.Query(r.Context(), `SELECT event, name, enabled, subject, body, updated_at, updated_by
		FROM email_templates ORDER BY event`)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[templateItem])
	if err != nil {
		return err
	}
	if items == nil {
		items = []templateItem{}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"templates":    items,
		"placeholders": mail.TemplatePlaceholders,
	})
	return nil
}

func (s *Service) putTemplate(w http.ResponseWriter, r *http.Request, u auth.User) error {
	event := strings.TrimSpace(r.PathValue("event"))
	req, err := httpapi.Read[templateUpdate](w, r)
	if err != nil {
		return err
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Subject = strings.TrimSpace(req.Subject)
	req.Body = strings.TrimSpace(req.Body)

	wrong := map[string]string{}
	if n := utf8.RuneCountInString(req.Name); n == 0 || n > maxTemplateName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxTemplateName)
	}
	if n := utf8.RuneCountInString(req.Subject); n == 0 || n > maxTemplateSubject {
		wrong["subject"] = fmt.Sprintf("Enter 1 to %d characters.", maxTemplateSubject)
	} else if strings.ContainsAny(req.Subject, "\r\n\x00") {
		wrong["subject"] = "Subject must be a single line."
	}
	if n := utf8.RuneCountInString(req.Body); n == 0 || n > maxTemplateBody {
		wrong["body"] = fmt.Sprintf("Enter 1 to %d characters.", maxTemplateBody)
	} else if strings.ContainsRune(req.Body, 0) {
		wrong["body"] = "Body contains invalid characters."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	var updated templateItem
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		var old templateUpdate
		err := tx.QueryRow(r.Context(), `SELECT name, enabled, subject, body FROM email_templates WHERE event = $1 FOR UPDATE`, event).
			Scan(&old.Name, &old.Enabled, &old.Subject, &old.Body)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Fail(http.StatusNotFound, "There is no such template.")
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `UPDATE email_templates
			SET name = $2, enabled = $3, subject = $4, body = $5,
				updated_at = date_trunc('second', now()), updated_by = $6
			WHERE event = $1
			RETURNING event, name, enabled, subject, body, updated_at, updated_by`,
			event, req.Name, req.Enabled, req.Subject, req.Body, u.Email,
		).Scan(&updated.Event, &updated.Name, &updated.Enabled, &updated.Subject, &updated.Body, &updated.UpdatedAt, &updated.UpdatedBy); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.EmailTemplateChanged, "email_templates", "", map[string]any{
			"name": event,
			"old":  old,
			"new":  req,
		})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, updated)
	return nil
}

type inboundLogEntry struct {
	ID          int64     `json:"id"`
	MessageID   string    `json:"messageId"`
	Sender      string    `json:"sender"`
	Recipient   string    `json:"recipient"`
	Subject     string    `json:"subject"`
	Action      string    `json:"action"`
	Reason      string    `json:"reason"`
	RecordID    string    `json:"recordId,omitempty"`
	Table       string    `json:"table,omitempty"`
	Attachments int       `json:"attachments"`
	At          time.Time `json:"at"`
}

type outboundLogEntry struct {
	ID        int64      `json:"id"`
	Event     string     `json:"event"`
	Recipient string     `json:"recipient"`
	Subject   string     `json:"subject"`
	Status    string     `json:"status"`
	LastError string     `json:"lastError,omitempty"`
	Tries     int        `json:"tries"`
	RecordID  string     `json:"recordId,omitempty"`
	Table     string     `json:"table,omitempty"`
	At        time.Time  `json:"at"`
	SentAt    *time.Time `json:"sentAt,omitempty"`
}

func (s *Service) listLog(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	before, err := history.Before(r)
	if err != nil {
		return err
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind == "" {
		kind = "inbound"
	}
	if !slices.Contains([]string{"inbound", "outbound"}, kind) {
		return httpapi.Invalid(map[string]string{"kind": "Choose inbound or outbound."})
	}
	if kind == "outbound" {
		rows, err := s.DB.Query(r.Context(), `SELECT id, event, recipient, subject, status, last_error, tries,
			coalesce(replace(record_id::text, '-', ''), ''), table_name, created_at, sent_at
			FROM email_outbox WHERE id < $1 ORDER BY id DESC LIMIT $2`, before, history.Page+1)
		if err != nil {
			return err
		}
		entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[outboundLogEntry])
		if err != nil {
			return err
		}
		more := len(entries) > history.Page
		if more {
			entries = entries[:history.Page]
		}
		if entries == nil {
			entries = []outboundLogEntry{}
		}
		httpapi.JSON(w, http.StatusOK, map[string]any{"entries": entries, "more": more, "kind": "outbound"})
		return nil
	}

	rows, err := s.DB.Query(r.Context(), `SELECT id, message_id, sender, recipient, subject, action, reason,
		coalesce(replace(record_id::text, '-', ''), ''), table_name, attachments, received_at
		FROM email_inbound_log WHERE id < $1 ORDER BY id DESC LIMIT $2`, before, history.Page+1)
	if err != nil {
		return err
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[inboundLogEntry])
	if err != nil {
		return err
	}
	more := len(entries) > history.Page
	if more {
		entries = entries[:history.Page]
	}
	if entries == nil {
		entries = []inboundLogEntry{}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"entries": entries, "more": more, "kind": "inbound"})
	return nil
}

type rawInboundPayload struct {
	Raw string `json:"raw"`
}

func (s *Service) authorizeInbound(w http.ResponseWriter, r *http.Request) error {
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
		scheme, token, ok := strings.Cut(authHeader, " ")
		if ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, inboundTokenPrefix) {
			var want []byte
			if err := s.DB.QueryRow(r.Context(), "SELECT inbound_token_hash FROM email_settings WHERE id = 1").Scan(&want); err != nil {
				return err
			}
			got := sha256.Sum256([]byte(token))
			if len(want) == 0 || subtle.ConstantTimeCompare(want, got[:]) != 1 {
				return httpapi.Fail(http.StatusUnauthorized, "Sign in, or send an inbound email token that works.")
			}
			return nil
		}
	}
	u, err := s.Auth.Identify(w, r)
	if err != nil {
		return err
	}
	if !u.Administrator {
		return httpapi.Fail(http.StatusForbidden, "Only administrators can ingest inbound email.")
	}
	return nil
}

func (s *Service) handleInbound(w http.ResponseWriter, r *http.Request) error {
	if err := s.authorizeInbound(w, r); err != nil {
		return err
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	var raw []byte
	if ct == "application/json" {
		payload, err := httpapi.ReadUpTo[rawInboundPayload](w, r, MaxRawEmailBytes)
		if err != nil {
			return err
		}
		raw = []byte(payload.Raw)
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, MaxRawEmailBytes)
		var err error
		raw, err = io.ReadAll(r.Body)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return httpapi.Fail(http.StatusRequestEntityTooLarge, "The email message is too large.")
			}
			return httpapi.Fail(http.StatusBadRequest, "Could not read the email body.")
		}
	}
	res, err := s.Ingest(r.Context(), raw)
	if err != nil {
		return err
	}
	status := http.StatusOK
	if res.Action == "created_incident" {
		status = http.StatusCreated
	}
	httpapi.JSON(w, status, res)
	return nil
}
