package inbound

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/mail"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	outboxMaxTries = 17 // about two days with exponential backoff
	maxGroupNotify = 50
)

type taskSnapshot struct {
	ID              string
	TableName       string
	Number          string
	ShortDesc       string
	Description     string
	State           string
	StateLabel      string
	Priority        string
	PriorityLabel   string
	CallerEmail     string
	CallerName      string
	CallerActive    bool
	OpenedByEmail   string
	OpenedByName    string
	OpenedByActive  bool
	AssignedToEmail string
	AssignedToName  string
	AssignedActive  bool
	GroupID         string
	GroupName       string
}

type emailTemplate struct {
	Event   string
	Name    string
	Enabled bool
	Subject string
	Body    string
}

// ensureWatermark fetches or generates a cryptographic thread watermark for a
// record inside tx.
func ensureWatermark(ctx context.Context, tx pgx.Tx, recordID string, tableID int) (string, error) {
	var token string
	err := tx.QueryRow(ctx, "SELECT token FROM email_watermarks WHERE record_id = $1::uuid", recordID).Scan(&token)
	if err == nil {
		return token, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token = "Ref:MSG-" + hex.EncodeToString(raw[:])
	err = tx.QueryRow(ctx, `INSERT INTO email_watermarks (token, record_id, table_id)
		VALUES ($1, $2::uuid, $3)
		ON CONFLICT (record_id) DO UPDATE SET record_id = email_watermarks.record_id
		RETURNING token`, token, recordID, tableID).Scan(&token)
	return token, err
}

func randomMessageID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return "srv-" + hex.EncodeToString(raw[:])
}

func loadTaskSnapshot(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string) (*tables.Table, taskSnapshot, error) {
	var class int
	var snap taskSnapshot
	snap.ID = id
	err := tx.QueryRow(ctx, `SELECT t.class,
			coalesce(t.number, ''),
			coalesce(t.short_description, ''),
			coalesce(t.description, ''),
			coalesce(t.state, ''),
			coalesce(t.priority, ''),
			coalesce(o.email, ''), coalesce(o.name, ''), coalesce(o.active, false),
			coalesce(a.email, ''), coalesce(a.name, ''), coalesce(a.active, false),
			coalesce(replace(t.assignment_group::text, '-', ''), ''),
			coalesce(g.name, '')
		FROM records.task t
		LEFT JOIN users o ON o.id = t.opened_by
		LEFT JOIN users a ON a.id = t.assigned_to
		LEFT JOIN records.sys_user_group g ON g.id = t.assignment_group
		WHERE t.id = $1::uuid`, id).Scan(
		&class, &snap.Number, &snap.ShortDesc, &snap.Description, &snap.State, &snap.Priority,
		&snap.OpenedByEmail, &snap.OpenedByName, &snap.OpenedByActive,
		&snap.AssignedToEmail, &snap.AssignedToName, &snap.AssignedActive,
		&snap.GroupID, &snap.GroupName,
	)
	if err != nil {
		return nil, snap, err
	}
	own := c.OfID(class)
	if own == nil {
		return nil, snap, pgx.ErrNoRows
	}
	snap.TableName = own.Name
	snap.StateLabel = choiceLabel(own, "state", snap.State)
	snap.PriorityLabel = choiceLabel(own, "priority", snap.Priority)

	if own.Name == "incident" {
		err = tx.QueryRow(ctx, `SELECT coalesce(u.email, ''), coalesce(u.name, ''), coalesce(u.active, false)
			FROM records.incident i
			LEFT JOIN users u ON u.id = i.caller_id
			WHERE i.id = $1::uuid`, id).Scan(&snap.CallerEmail, &snap.CallerName, &snap.CallerActive)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, snap, err
		}
	}
	return own, snap, nil
}

func choiceLabel(t *tables.Table, fieldName, val string) string {
	f := t.Field(fieldName)
	if f == nil {
		return val
	}
	for _, o := range f.Choices {
		if o.Value == val {
			return o.Label
		}
	}
	return val
}

func loadTemplate(ctx context.Context, tx pgx.Tx, event string) (emailTemplate, bool, error) {
	var tmpl emailTemplate
	err := tx.QueryRow(ctx, `SELECT event, name, enabled, subject, body FROM email_templates WHERE event = $1`, event).
		Scan(&tmpl.Event, &tmpl.Name, &tmpl.Enabled, &tmpl.Subject, &tmpl.Body)
	if errors.Is(err, pgx.ErrNoRows) {
		return tmpl, false, nil
	}
	return tmpl, err == nil, err
}

func (s *Service) ownAddresses(cfg Settings) []string {
	var out []string
	if s.SMTPFrom != "" {
		out = append(out, strings.ToLower(strings.TrimSpace(s.SMTPFrom)))
	}
	if cfg.ReplyTo != "" {
		out = append(out, strings.ToLower(strings.TrimSpace(cfg.ReplyTo)))
	}
	return out
}

func isOwnAddress(addr string, own []string) bool {
	for _, o := range own {
		if o != "" && strings.EqualFold(addr, o) {
			return true
		}
	}
	return false
}

func (s *Service) recordLink(tableName, id string) string {
	if s.SiteURL == "" {
		return ""
	}
	return strings.TrimSuffix(s.SiteURL, "/") + "/records/" + tableName + "?open=" + tableName + "/" + id
}

func (s *Service) enqueueNotification(ctx context.Context, tx pgx.Tx, cfg Settings, own *tables.Table, snap taskSnapshot, event string, recipients []string, actorName, comment string) error {
	if len(recipients) == 0 {
		return nil
	}
	tmpl, ok, err := loadTemplate(ctx, tx, event)
	if err != nil || !ok || !tmpl.Enabled {
		return err
	}
	watermark, err := ensureWatermark(ctx, tx, snap.ID, own.ID)
	if err != nil {
		return err
	}
	callerName := snap.CallerName
	if callerName == "" {
		callerName = snap.OpenedByName
	}
	link := s.recordLink(snap.TableName, snap.ID)
	values := map[string]string{
		"number":            snap.Number,
		"short_description": snap.ShortDesc,
		"description":       snap.Description,
		"state":             snap.StateLabel,
		"priority":          snap.PriorityLabel,
		"caller":            callerName,
		"assigned_to":       snap.AssignedToName,
		"assignment_group":  snap.GroupName,
		"comment":           comment,
		"actor":             actorName,
		"link":              link,
		"watermark":         watermark,
	}
	subject := mail.RenderSubject(tmpl.Subject, values)
	bodyText := mail.RenderTemplate(tmpl.Body, values)
	replyTo := cfg.ReplyTo
	if replyTo == "" {
		replyTo = s.SMTPFrom
	}
	threadID := "task-" + snap.ID
	ownAddrs := s.ownAddresses(cfg)

	seen := map[string]bool{}
	for _, rcpt := range recipients {
		rcpt = strings.ToLower(strings.TrimSpace(rcpt))
		if rcpt == "" || seen[rcpt] || isOwnAddress(rcpt, ownAddrs) {
			continue
		}
		seen[rcpt] = true
		if _, err := tx.Exec(ctx, `INSERT INTO email_outbox
			(record_id, table_name, event, recipient, language, subject, body_text, quote, title, link, watermark, message_id, thread_id, reply_to)
			VALUES ($1::uuid, $2, $3, $4, 'en', $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			snap.ID, snap.TableName, event, rcpt, subject, bodyText, comment,
			strings.TrimSpace(snap.Number+" "+snap.ShortDesc), link, watermark, randomMessageID(), threadID, replyTo,
		); err != nil {
			return err
		}
	}
	return nil
}

// OnTaskChanged runs inside the record-save transaction for task-family tables
// and queues outbound notification emails for incident creation, assignment,
// and resolution.
func (s *Service) OnTaskChanged(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
	cfg, err := loadSettingsTx(ctx, tx)
	if err != nil || !cfg.Enabled {
		return err
	}
	own, snap, err := loadTaskSnapshot(ctx, tx, c, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	actorName := p.Name
	if actorName == "" {
		actorName = p.Email
	}

	if isNew && own.Name == "incident" && cfg.NotifyOnCreate {
		rcpt := ""
		if snap.CallerActive && snap.CallerEmail != "" {
			rcpt = snap.CallerEmail
		} else if snap.OpenedByActive && snap.OpenedByEmail != "" {
			rcpt = snap.OpenedByEmail
		}
		if rcpt != "" {
			if err := s.enqueueNotification(ctx, tx, cfg, own, snap, "incident_created", []string{rcpt}, actorName, ""); err != nil {
				return err
			}
		}
	}

	if !isNew && own.Name == "incident" && cfg.NotifyOnResolve && slices.Contains(fields, "state") && snap.State == "6" {
		rcpt := ""
		if snap.CallerActive && snap.CallerEmail != "" {
			rcpt = snap.CallerEmail
		} else if snap.OpenedByActive && snap.OpenedByEmail != "" {
			rcpt = snap.OpenedByEmail
		}
		if rcpt != "" && !strings.EqualFold(rcpt, p.Email) {
			if err := s.enqueueNotification(ctx, tx, cfg, own, snap, "incident_resolved", []string{rcpt}, actorName, ""); err != nil {
				return err
			}
		}
	}

	assignedChanged := slices.Contains(fields, "assigned_to") || slices.Contains(fields, "assignment_group")
	if cfg.NotifyOnAssign && own.Name == "incident" && (assignedChanged || (isNew && (snap.AssignedToEmail != "" || snap.GroupID != ""))) {
		var rcpts []string
		if snap.AssignedActive && snap.AssignedToEmail != "" {
			if !strings.EqualFold(snap.AssignedToEmail, p.Email) {
				rcpts = append(rcpts, snap.AssignedToEmail)
			}
		} else if snap.GroupID != "" {
			rows, err := tx.Query(ctx, `SELECT u.email FROM records.sys_user_grmember m
				JOIN users u ON u.id = m.user_id AND u.active
				WHERE m.group_id = $1::uuid
				ORDER BY u.email LIMIT $2`, snap.GroupID, maxGroupNotify)
			if err != nil {
				return err
			}
			emails, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, em := range emails {
				if !strings.EqualFold(em, p.Email) {
					rcpts = append(rcpts, em)
				}
			}
		}
		if len(rcpts) > 0 {
			if err := s.enqueueNotification(ctx, tx, cfg, own, snap, "incident_assigned", rcpts, actorName, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// OnJournalAdded runs inside the transaction whenever a journal entry is added.
// Internal fields (including work_notes) are strictly ignored so internal notes
// can NEVER leak over outbound email.
func (s *Service) OnJournalAdded(ctx context.Context, tx pgx.Tx, c *tables.Catalog, own *tables.Table, id, field, body string, internal bool, p access.Person) error {
	// Hard invariant: never send internal journal fields (work_notes) by email.
	if internal || field != "comments" {
		return nil
	}
	if own == nil || own.Chain()[0].Name != "task" {
		return nil
	}
	cfg, err := loadSettingsTx(ctx, tx)
	if err != nil || !cfg.Enabled || !cfg.NotifyOnComment {
		return err
	}
	_, snap, err := loadTaskSnapshot(ctx, tx, c, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	actorName := p.Name
	if actorName == "" {
		actorName = p.Email
	}
	event := "task_commented"
	if own.Name == "incident" {
		event = "incident_commented"
	}
	var rcpts []string
	// Notify requester (caller_id or opened_by) if they are not the author.
	if snap.CallerActive && snap.CallerEmail != "" && !strings.EqualFold(snap.CallerEmail, p.Email) {
		rcpts = append(rcpts, snap.CallerEmail)
	} else if snap.OpenedByActive && snap.OpenedByEmail != "" && !strings.EqualFold(snap.OpenedByEmail, p.Email) {
		rcpts = append(rcpts, snap.OpenedByEmail)
	}
	// Notify assignee if they are not the author.
	if snap.AssignedActive && snap.AssignedToEmail != "" && !strings.EqualFold(snap.AssignedToEmail, p.Email) {
		rcpts = append(rcpts, snap.AssignedToEmail)
	}
	return s.enqueueNotification(ctx, tx, cfg, own, snap, event, rcpts, actorName, body)
}

// Deliver drains queued outbound notifications until ctx ends.
func Deliver(ctx context.Context, db *pgxpool.Pool, sender *mail.Sender, site string) {
	every := time.NewTicker(5 * time.Second)
	defer every.Stop()
	for {
		for {
			more, err := DeliverOne(ctx, db, sender, site)
			if err != nil && ctx.Err() == nil {
				slog.Error("send notification email", "error", err)
			}
			if !more || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// DeliverOne sends at most one queued notification from email_outbox and
// reports whether more queued messages may be waiting now.
func DeliverOne(ctx context.Context, db *pgxpool.Pool, sender *mail.Sender, site string) (bool, error) {
	var id int64
	var recordID, tableName, recipient, lang, subject, bodyText, quote, title, link, watermark, messageID, threadID, replyTo string
	var tries int
	err := db.QueryRow(ctx, `UPDATE email_outbox
		SET tries = tries + 1,
			next_at = now() + least(interval '1 minute' * power(2, least(tries, 9)), interval '6 hours')
		WHERE id = (
			SELECT id FROM email_outbox
			WHERE status = 'queued' AND next_at <= now()
			ORDER BY next_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, coalesce(replace(record_id::text, '-', ''), ''), table_name, recipient, language,
			subject, body_text, quote, title, link, watermark, message_id, thread_id, reply_to, tries`).Scan(
		&id, &recordID, &tableName, &recipient, &lang, &subject, &bodyText, &quote, &title, &link,
		&watermark, &messageID, &threadID, &replyTo, &tries,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if link == "" && site != "" && recordID != "" && tableName != "" {
		link = strings.TrimSuffix(site, "/") + "/records/" + tableName + "?open=" + tableName + "/" + recordID
	}

	err = sender.Send(ctx, mail.Message{
		To:        recipient,
		Language:  lang,
		Subject:   subject,
		BodyText:  bodyText,
		Quote:     quote,
		Title:     title,
		Link:      link,
		Button:    mail.Phrase{Key: "email.open"},
		ReplyTo:   replyTo,
		Watermark: watermark,
		ID:        messageID,
		Thread:    threadID,
	})
	if err == nil {
		_, err = db.Exec(ctx, "UPDATE email_outbox SET status = 'sent', sent_at = date_trunc('second', now()), last_error = '' WHERE id = $1", id)
		return true, err
	}
	if errors.Is(err, mail.ErrRefused) || tries >= outboxMaxTries {
		slog.Warn("notification email permanently failed", "id", id, "error", err)
		_, uerr := db.Exec(ctx, "UPDATE email_outbox SET status = 'failed', last_error = $2 WHERE id = $1", id, truncateRunes(err.Error(), 500))
		return true, uerr
	}
	_, uerr := db.Exec(ctx, "UPDATE email_outbox SET last_error = $2 WHERE id = $1", id, truncateRunes(err.Error(), 500))
	if uerr != nil {
		return false, errors.Join(err, uerr)
	}
	if errors.Is(err, mail.ErrLater) || errors.Is(err, mail.ErrUnsure) {
		slog.Warn("notification email will be retried later", "id", id, "error", err)
		return true, nil
	}
	return false, err
}
