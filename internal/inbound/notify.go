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
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/mail"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	outboxMaxTries = 17 // about two days with exponential backoff
)

// task is what a notification can say about a record, and whom it is for.
type task struct {
	id, class                  string
	number, short, description string
	state, priority            string
	caller, opener, assignee   string // names
	callerID, openerID         string // empty if inactive
	assigneeID, groupID, group string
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

// loadTask reads a record and keeps it from being deleted.
func loadTask(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string) (*tables.Table, task, error) {
	var class int
	t := task{id: id}
	err := tx.QueryRow(ctx, `SELECT t.class, coalesce(t.number, ''), coalesce(t.short_description, ''), coalesce(t.description, ''),
			coalesce(t.state, ''), coalesce(t.priority, ''),
			coalesce(u.name, ''), CASE WHEN u.active THEN replace(u.id::text, '-', '') ELSE '' END,
			coalesce(o.name, ''), CASE WHEN o.active THEN replace(o.id::text, '-', '') ELSE '' END,
			coalesce(a.name, ''), CASE WHEN a.active THEN replace(a.id::text, '-', '') ELSE '' END,
			coalesce(replace(t.assignment_group::text, '-', ''), ''), coalesce(g.name, '')
		FROM records.task t
		LEFT JOIN records.incident i ON i.id = t.id
		LEFT JOIN users u ON u.id = i.caller_id
		LEFT JOIN users o ON o.id = t.opened_by
		LEFT JOIN users a ON a.id = t.assigned_to
		LEFT JOIN records.sys_user_group g ON g.id = t.assignment_group
		WHERE t.id = $1::uuid FOR KEY SHARE OF t`, id).Scan(&class, &t.number, &t.short, &t.description, &t.state, &t.priority,
		&t.caller, &t.callerID, &t.opener, &t.openerID, &t.assignee, &t.assigneeID, &t.groupID, &t.group)
	if err != nil {
		return nil, t, err
	}
	own := c.OfID(class)
	if own == nil {
		return nil, t, pgx.ErrNoRows
	}
	t.class = own.Name
	return own, t, nil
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

func (s *Service) recordLink(tableName, id string) string {
	if s.SiteURL == "" {
		return ""
	}
	return strings.TrimSuffix(s.SiteURL, "/") + "/records/" + tableName + "?open=" + tableName + "/" + id
}

// requester is who hears about an incident: who has the problem, or else who
// reported it.
func (t task) requester() string {
	if t.callerID != "" {
		return t.callerID
	}
	return t.openerID
}

// After queues what people should hear about a change of a record, in the same
// transaction. Whether they may, and what it says, is up to when it is sent.
func (s *Service) After(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, fields []string, isNew bool, p access.Person) error {
	if s.SMTPFrom == "" || t.Chain()[0].Name != "task" {
		return nil
	}
	assigned := slices.Contains(fields, "assigned_to") || slices.Contains(fields, "assignment_group")
	commented := !isNew && slices.Contains(fields, "comments")
	moved := !isNew && slices.Contains(fields, "state")
	if !isNew && !assigned && !commented && !moved {
		return nil
	}
	cfg, err := loadSettingsTx(ctx, tx)
	if err != nil || !cfg.Enabled {
		return err
	}
	own, about, err := loadTask(ctx, tx, c, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	incident := own.Name == "incident"
	if incident && isNew && cfg.NotifyOnCreate {
		// Also who reported it, as a receipt.
		if err := s.queue(ctx, tx, cfg, about, "incident_created", 0, p, about.requester()); err != nil {
			return err
		}
	}
	if incident && moved && about.state == resolved && cfg.NotifyOnResolve {
		if err := s.queue(ctx, tx, cfg, about, "incident_resolved", 0, p, others(p, about.requester())...); err != nil {
			return err
		}
	}
	if incident && (assigned || isNew) && cfg.NotifyOnAssign {
		to := []string{about.assigneeID}
		if about.assignee == "" && about.groupID != "" {
			rows, err := tx.Query(ctx, "SELECT replace(user_id::text, '-', '') FROM records.sys_user_grmember WHERE group_id = $1::uuid AND user_id IS NOT NULL", about.groupID)
			if err != nil {
				return err
			}
			if to, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
				return err
			}
		}
		if err := s.queue(ctx, tx, cfg, about, "incident_assigned", 0, p, others(p, to...)...); err != nil {
			return err
		}
	}
	// Only comments are ever sent, and never the notes of the staff.
	f := own.Field("comments")
	if !commented || !cfg.NotifyOnComment || f == nil || f.Type != tables.Journal {
		return nil
	}
	var entry int64
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(id), 0) FROM journal_entries WHERE record_id = $1::uuid AND field_id = $2", id, f.ID).Scan(&entry); err != nil || entry == 0 {
		return err
	}
	event := "task_commented"
	if incident {
		event = "incident_commented"
	}
	return s.queue(ctx, tx, cfg, about, event, entry, p, others(p, about.requester(), about.assigneeID)...)
}

const resolved = "6"

// others leaves out who made the change, and nobody.
func others(p access.Person, ids ...string) []string {
	return slices.DeleteFunc(ids, func(id string) bool { return id == "" || id == p.ID })
}

func (s *Service) queue(ctx context.Context, tx pgx.Tx, cfg Settings, about task, event string, entry int64, by access.Person, to ...string) error {
	to = slices.DeleteFunc(to, func(id string) bool { return id == "" })
	if len(to) == 0 {
		return nil
	}
	actor := by.Name
	if actor == "" {
		actor = by.Email
	}
	_, err := tx.Exec(ctx, `INSERT INTO email_outbox (record_id, table_name, event, recipient_id, recipient, actor, entry_id, message_id)
		SELECT $1::uuid, $2, $3, u.id, u.email, $4, nullif($5::bigint, 0), 'srv-' || replace(gen_random_uuid()::text, '-', '')
		FROM users u WHERE u.id = ANY($6::text[]::uuid[]) AND u.active AND u.email <> ALL($7::text[]) ORDER BY u.id
		ON CONFLICT DO NOTHING`, about.id, about.class, event, actor, entry, to, s.ownAddresses(cfg))
	return err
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

// errSuppressed says why a message isn't sent any more.
type errSuppressed string

func (e errSuppressed) Error() string { return string(e) }

// DeliverOne sends at most one queued notification from email_outbox and
// reports whether more queued messages may be waiting now.
func DeliverOne(ctx context.Context, db *pgxpool.Pool, sender *mail.Sender, site string) (bool, error) {
	var id, entry int64
	var recordID, event, recipient, actor, messageID string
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
		RETURNING id, coalesce(replace(record_id::text, '-', ''), ''), event, replace(recipient_id::text, '-', ''), actor,
			coalesce(entry_id, 0), message_id, tries`).Scan(&id, &recordID, &event, &recipient, &actor, &entry, &messageID, &tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	s := &Service{DB: db, Tables: &tables.Service{DB: db}, SiteURL: site, SMTPFrom: sender.Address()}
	message, err := s.write(ctx, recordID, event, recipient, actor, entry)
	var not errSuppressed
	if errors.As(err, &not) {
		_, err = db.Exec(ctx, "UPDATE email_outbox SET status = 'suppressed', last_error = $2 WHERE id = $1", id, string(not))
		return true, err
	}
	if err == nil {
		message.ID = messageID
		err = sender.Send(ctx, message)
	}
	if err == nil {
		_, err = db.Exec(ctx, `UPDATE email_outbox SET status = 'sent', sent_at = date_trunc('second', now()), last_error = '',
			recipient = $2, subject = $3 WHERE id = $1`, id, message.To, truncateRunes(message.Subject, 500))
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

// write writes a message from what the recipient may read now. It can be long
// after the change.
func (s *Service) write(ctx context.Context, id, event, recipient, actor string, entry int64) (mail.Message, error) {
	var m mail.Message
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return m, err
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		cfg, err := loadSettingsTx(ctx, tx)
		if err != nil {
			return err
		}
		tmpl, ok, err := loadTemplate(ctx, tx, event)
		if err != nil {
			return err
		}
		if !cfg.Enabled || !cfg.sends(event) || !ok || !tmpl.Enabled {
			return errSuppressed("This notification is turned off.")
		}
		u := auth.User{ID: recipient}
		var active bool
		err = tx.QueryRow(ctx, "SELECT email, name, administrator, active FROM users WHERE id = $1::uuid", recipient).Scan(&u.Email, &u.Name, &u.Administrator, &active)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
			return errSuppressed("The recipient has no active account.")
		} else if err != nil {
			return err
		}
		p, err := access.Load(ctx, tx, u)
		if err != nil {
			return err
		}
		own, about, err := loadTask(ctx, tx, c, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSuppressed("The record doesn't exist any more.")
		} else if err != nil {
			return err
		}
		if yes, err := records.Readable(ctx, tx, c, own.Name, id, p); err != nil {
			return err
		} else if !yes {
			return errSuppressed("The recipient can't read the record.")
		}
		// see leaves out what the recipient can't read.
		see := func(field, value string) string {
			if f := own.Field(field); f == nil || !p.Field(f, tables.Read) {
				return ""
			}
			return value
		}
		comment := ""
		if entry != 0 {
			f := own.Field("comments")
			if f == nil || !p.Field(f, tables.Read) {
				return errSuppressed("The recipient can't read the comments.")
			}
			err := tx.QueryRow(ctx, "SELECT body FROM journal_entries WHERE id = $1 AND record_id = $2::uuid AND field_id = $3", entry, id, f.ID).Scan(&comment)
			if errors.Is(err, pgx.ErrNoRows) {
				return errSuppressed("The comment doesn't exist any more.")
			} else if err != nil {
				return err
			}
		}
		watermark, err := ensureWatermark(ctx, tx, id, own.ID)
		if err != nil {
			return err
		}
		caller := see("opened_by", about.opener)
		if about.caller != "" {
			caller = see("caller_id", about.caller)
		}
		number, short := see("number", about.number), see("short_description", about.short)
		link := s.recordLink(own.Name, id)
		values := map[string]string{
			"number":            number,
			"short_description": short,
			"description":       see("description", about.description),
			"state":             see("state", choiceLabel(own, "state", about.state)),
			"priority":          see("priority", choiceLabel(own, "priority", about.priority)),
			"caller":            caller,
			"assigned_to":       see("assigned_to", about.assignee),
			"assignment_group":  see("assignment_group", about.group),
			"comment":           comment,
			"actor":             actor,
			"link":              link,
			"watermark":         watermark,
		}
		replyTo := cfg.ReplyTo
		if replyTo == "" {
			replyTo = s.SMTPFrom
		}
		m = mail.Message{
			To: u.Email, Language: "en", Subject: mail.RenderSubject(tmpl.Subject, values), BodyText: mail.RenderTemplate(tmpl.Body, values),
			Quote: comment, Title: strings.TrimSpace(number + " " + short), Link: link, Button: mail.Phrase{Key: "email.open"},
			ReplyTo: replyTo, Watermark: watermark, Thread: threadPrefix + id,
		}
		return nil
	})
	return m, err
}

// threadPrefix and the ID of a record are the ID of a thread of messages.
const threadPrefix = "task-"

// sends says whether a kind of notification is on.
func (cfg Settings) sends(event string) bool {
	switch event {
	case "incident_created":
		return cfg.NotifyOnCreate
	case "incident_assigned":
		return cfg.NotifyOnAssign
	case "incident_resolved":
		return cfg.NotifyOnResolve
	default:
		return cfg.NotifyOnComment
	}
}
