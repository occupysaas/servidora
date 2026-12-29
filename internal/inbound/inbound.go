package inbound

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/journal"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxShortDescRunes = 255
	maxDescRunes      = 32_000
	maxCommentRunes   = 100_000
)

var (
	// subjectTicketRe matches bracketed ticket numbers like [INC0000001] or
	// reply-prefixed numbers like "Re: INC0000001 ...".
	bracketTicketRe = regexp.MustCompile(`(?i)\[([A-Z]{2,10}\d{7,})\]`)
	replyTicketRe   = regexp.MustCompile(`(?i)^(?:(?:re|fw|fwd|aw|sv|tr)\s*:\s*)+\s*([A-Z]{2,10}\d{7,})\b`)
)

// Settings holds the administrator-managed email integration configuration.
type Settings struct {
	Enabled         bool     `json:"enabled"`
	ReplyTo         string   `json:"replyTo"`
	UnknownSender   string   `json:"unknownSender"`
	AllowedDomains  []string `json:"allowedDomains"`
	NotifyOnCreate  bool     `json:"notifyOnCreate"`
	NotifyOnComment bool     `json:"notifyOnComment"`
	NotifyOnAssign  bool     `json:"notifyOnAssign"`
	NotifyOnResolve bool     `json:"notifyOnResolve"`
}

// Result summarizes how an incoming email was handled.
type Result struct {
	Action             string `json:"action"`
	Reason             string `json:"reason,omitempty"`
	RecordID           string `json:"recordId,omitempty"`
	Table              string `json:"table,omitempty"`
	Number             string `json:"number,omitempty"`
	Attachments        int    `json:"attachments"`
	SkippedAttachments int    `json:"skippedAttachments,omitempty"`
}

// Service coordinates inbound email ingestion, outbound notifications, and
// administrator email settings.
type Service struct {
	DB         *pgxpool.Pool
	Tables     *tables.Service
	Auth       *auth.Service
	Records    *records.Service
	SiteURL    string
	SMTPFrom   string
	SMTPServer string
}

func (s *Service) siteHost() string {
	if s.SiteURL == "" {
		return ""
	}
	if u, err := url.Parse(s.SiteURL); err == nil {
		return u.Hostname()
	}
	return ""
}

func loadSettingsTx(ctx context.Context, tx pgx.Tx) (Settings, error) {
	var cfg Settings
	err := tx.QueryRow(ctx, `SELECT enabled, reply_to, unknown_sender, allowed_domains,
		notify_on_create, notify_on_comment, notify_on_assign, notify_on_resolve
		FROM email_settings WHERE id = 1`).Scan(
		&cfg.Enabled, &cfg.ReplyTo, &cfg.UnknownSender, &cfg.AllowedDomains,
		&cfg.NotifyOnCreate, &cfg.NotifyOnComment, &cfg.NotifyOnAssign, &cfg.NotifyOnResolve,
	)
	if cfg.AllowedDomains == nil {
		cfg.AllowedDomains = []string{}
	}
	return cfg, err
}

func loadSettings(ctx context.Context, db *pgxpool.Pool) (Settings, bool, error) {
	var cfg Settings
	var hasToken bool
	err := db.QueryRow(ctx, `SELECT enabled, reply_to, unknown_sender, allowed_domains,
		notify_on_create, notify_on_comment, notify_on_assign, notify_on_resolve,
		inbound_token_hash IS NOT NULL
		FROM email_settings WHERE id = 1`).Scan(
		&cfg.Enabled, &cfg.ReplyTo, &cfg.UnknownSender, &cfg.AllowedDomains,
		&cfg.NotifyOnCreate, &cfg.NotifyOnComment, &cfg.NotifyOnAssign, &cfg.NotifyOnResolve,
		&hasToken,
	)
	if cfg.AllowedDomains == nil {
		cfg.AllowedDomains = []string{}
	}
	return cfg, hasToken, err
}

func domainAllowed(email string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	_, domain, ok := strings.Cut(strings.ToLower(email), "@")
	if !ok || domain == "" {
		return false
	}
	for _, d := range allowed {
		if strings.EqualFold(domain, strings.TrimSpace(d)) {
			return true
		}
	}
	return false
}

func displayNameFromEmail(email, name string) string {
	name = strings.TrimSpace(name)
	if name != "" {
		return truncateRunes(name, 255)
	}
	local, _, _ := strings.Cut(email, "@")
	if local == "" {
		return email
	}
	return truncateRunes(local, 255)
}

func logInboundTx(ctx context.Context, tx pgx.Tx, msgID, sender, recipient, subject, action, reason, recordID, tableName string, attachments int) error {
	_, err := tx.Exec(ctx, `INSERT INTO email_inbound_log
		(message_id, sender, recipient, subject, action, reason, record_id, table_name, attachments)
		VALUES ($1, $2, $3, $4, $5, $6, nullif($7, '')::uuid, $8, $9)`,
		msgID, truncateRunes(sender, 320), truncateRunes(recipient, 320), truncateRunes(subject, 500),
		action, truncateRunes(reason, 500), recordID, tableName, attachments,
	)
	return err
}

// Ingest parses and processes one raw RFC 5322 email: suppressing loops and
// auto-responders, matching or provisioning the sender per policy, threading
// replies into public comments (never work_notes), or opening a new incident
// with validated safe attachments.
func (s *Service) Ingest(ctx context.Context, raw []byte) (Result, error) {
	cfg, _, err := loadSettings(ctx, s.DB)
	if err != nil {
		return Result{}, err
	}
	msg, parseErr := Parse(raw)
	if !cfg.Enabled {
		sender, rcpt, subj := "", "", ""
		if msg != nil {
			sender, rcpt, subj = msg.From, msg.To, msg.Subject
		}
		res := Result{Action: "ignored_disabled", Reason: "Inbound email processing is disabled."}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			// Leave message_id empty so enabling email later does not treat it as duplicate.
			return logInboundTx(ctx, tx, "", sender, rcpt, subj, res.Action, res.Reason, "", "", 0)
		})
		return res, err
	}
	if parseErr != nil || msg.From == "" {
		reason := "Missing or invalid From address."
		if parseErr != nil {
			reason = parseErr.Error()
		}
		res := Result{Action: "rejected_invalid", Reason: reason}
		sender, rcpt, subj, msgID := "", "", "", ""
		if msg != nil {
			sender, rcpt, subj, msgID = msg.From, msg.To, msg.Subject, msg.MessageID
		}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			return logInboundTx(ctx, tx, msgID, sender, rcpt, subj, res.Action, res.Reason, "", "", 0)
		})
		if isDuplicateMsgID(err) {
			return Result{Action: "ignored_duplicate", Reason: "Duplicate Message-ID."}, nil
		}
		return res, err
	}

	// Suppress loops and automatic emails before touching any user or ticket.
	if action, reason := CheckLoop(msg, s.ownAddresses(cfg), s.siteHost()); action != "" {
		res := Result{Action: action, Reason: reason}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, action, reason, "", "", 0)
		})
		if isDuplicateMsgID(err) {
			return Result{Action: "ignored_duplicate", Reason: "Duplicate Message-ID."}, nil
		}
		return res, err
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return Result{}, err
	}

	var res Result
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		res = Result{SkippedAttachments: msg.SkippedAttachments}

		// Re-read settings inside the transaction.
		cfg, err := loadSettingsTx(ctx, tx)
		if err != nil {
			return err
		}
		if !cfg.Enabled {
			res.Action = "ignored_disabled"
			res.Reason = "Inbound email processing is disabled."
			return logInboundTx(ctx, tx, "", msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
		}

		// Deduplicate Message-ID early inside transaction.
		if msg.MessageID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM email_inbound_log WHERE message_id = $1)", msg.MessageID).Scan(&exists); err != nil {
				return err
			}
			if exists {
				res.Action = "ignored_duplicate"
				res.Reason = "Duplicate Message-ID."
				return nil
			}
		}

		// Match sender against users table (case-insensitive).
		var user auth.User
		var active bool
		foundUser := true
		err = tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), email, name, administrator, active
			FROM users WHERE lower(email) = lower($1)`, msg.From).Scan(
			&user.ID, &user.Email, &user.Name, &user.Administrator, &active,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			foundUser = false
		} else if err != nil {
			return err
		}

		if foundUser && !active {
			res.Action = "rejected_inactive_sender"
			res.Reason = "Sender account is inactive."
			return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
		}

		isGuest := false
		var person access.Person
		if foundUser {
			person, err = access.LoadTx(ctx, tx, user)
			if err != nil {
				return err
			}
		} else {
			if cfg.UnknownSender == "reject" || !domainAllowed(msg.From, cfg.AllowedDomains) {
				res.Action = "rejected_unknown_sender"
				res.Reason = "Unknown sender is not permitted by email policy."
				return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
			}
			switch cfg.UnknownSender {
			case "create_user":
				name := displayNameFromEmail(msg.From, msg.FromName)
				user = auth.User{Email: strings.ToLower(msg.From), Name: name, Administrator: false}
				if err := tx.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, administrator, active, created_by, updated_by)
					VALUES ($1, $2, '', false, true, 'servidora', 'servidora')
					RETURNING replace(id::text, '-', '')`, user.Email, user.Name).Scan(&user.ID); err != nil {
					return err
				}
				person, err = access.LoadTx(ctx, tx, user)
				if err != nil {
					return err
				}
			case "guest_incident":
				isGuest = true
				person = access.System
				person.Email = strings.ToLower(msg.From)
				person.Name = displayNameFromEmail(msg.From, msg.FromName)
			default:
				res.Action = "rejected_unknown_sender"
				res.Reason = "Unknown sender is not permitted by email policy."
				return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
			}
		}

		// Try to match an existing ticket by watermark, In-Reply-To/References, or subject ticket number.
		targetID, targetOwn, err := findExistingRecord(ctx, tx, c, msg)
		if err != nil {
			return err
		}

		if targetID != "" && targetOwn != nil {
			// Guest senders without an account cannot comment on existing tickets.
			if isGuest {
				res.Action = "rejected_access"
				res.Reason = "Unknown senders cannot comment on existing records."
				return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
			}
			// Enforce record read + public comments write access for this sender!
			readable, err := records.Readable(ctx, tx, c, targetOwn.Name, targetID, person)
			if err != nil {
				return err
			}
			commentsField := targetOwn.Field("comments")
			writable := false
			if readable {
				writable, err = records.Writable(ctx, tx, c, targetOwn.Name, targetID, person)
				if err != nil {
					return err
				}
			}
			if !readable || commentsField == nil || commentsField.Type != tables.Journal || !journal.CanPostToField(targetOwn, commentsField, writable, person) {
				res.Action = "rejected_access"
				res.Reason = "Sender does not have permission to comment on this record."
				return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
			}

			commentBody := truncateRunes(strings.TrimSpace(msg.ReplyText), maxCommentRunes)
			if commentBody == "" {
				commentBody = truncateRunes(strings.TrimSpace(msg.Subject), maxCommentRunes)
			}
			if commentBody == "" {
				commentBody = "(Empty email reply)"
			}

			if _, err := tx.Exec(ctx, `INSERT INTO journal_entries (record_id, field_id, body, created_at, created_by)
				VALUES ($1::uuid, $2, $3, date_trunc('second', clock_timestamp()), $4)`,
				targetID, commentsField.ID, commentBody, person.Email); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE "+targetOwn.Chain()[0].SQL()+
				" SET version = version + 1, updated_by = $2, updated_at = greatest(updated_at, date_trunc('second', clock_timestamp())) WHERE id = $1::uuid",
				targetID, person.Email); err != nil {
				return err
			}

			attached, skipped, err := saveInboundAttachments(ctx, tx, targetOwn, targetID, msg.Attachments, person.Email, person.ID)
			if err != nil {
				return err
			}
			res.Attachments = attached
			res.SkippedAttachments += skipped

			if err := s.OnJournalAdded(ctx, tx, c, targetOwn, targetID, "comments", commentBody, false, person); err != nil {
				return err
			}

			var number string
			if err := tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", targetID).Scan(&number); err != nil {
				return err
			}
			res.Action = "added_comment"
			res.RecordID = targetID
			res.Table = targetOwn.Name
			res.Number = number
			return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, "", targetID, targetOwn.Name, attached)
		}

		// Create a new incident.
		incTable := c.Table("incident")
		if incTable == nil {
			return errors.New("incident table is not configured")
		}
		shortDesc := truncateRunes(strings.TrimSpace(msg.Subject), maxShortDescRunes)
		if shortDesc == "" {
			shortDesc = "(No subject)"
		}
		desc := strings.TrimSpace(msg.Text)
		if isGuest {
			header := "From: " + msg.From
			if msg.FromName != "" {
				header = "From: " + msg.FromName + " <" + msg.From + ">"
			}
			if desc != "" {
				desc = header + "\n\n" + desc
			} else {
				desc = header
			}
		}
		desc = truncateRunes(desc, maxDescRunes)

		values := map[string]any{
			"short_description": shortDesc,
			"description":       desc,
			"contact_type":      "email",
		}
		if !isGuest {
			values["caller_id"] = person.ID
			values["opened_by"] = person.ID
		} else {
			// Explicitly empty preset="me" reference fields when no user account exists.
			values["caller_id"] = ""
			values["opened_by"] = ""
		}

		id, err := s.Records.Save(ctx, tx, c, incTable, "", values, false, person)
		if err != nil {
			return err
		}
		if _, err := ensureWatermark(ctx, tx, id, incTable.ID); err != nil {
			return err
		}
		uploaderID := ""
		if !isGuest {
			uploaderID = person.ID
		}
		attached, skipped, err := saveInboundAttachments(ctx, tx, incTable, id, msg.Attachments, person.Email, uploaderID)
		if err != nil {
			return err
		}
		res.Attachments = attached
		res.SkippedAttachments += skipped

		var number string
		if err := tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", id).Scan(&number); err != nil {
			return err
		}
		res.Action = "created_incident"
		res.RecordID = id
		res.Table = incTable.Name
		res.Number = number
		return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, "", id, incTable.Name, attached)
	})
	if isDuplicateMsgID(err) {
		return Result{Action: "ignored_duplicate", Reason: "Duplicate Message-ID."}, nil
	}
	return res, err
}

func findExistingRecord(ctx context.Context, tx pgx.Tx, c *tables.Catalog, msg *Parsed) (string, *tables.Table, error) {
	// 1. Watermark match (most specific).
	if msg.Watermark != "" {
		var recordID string
		var tableID int
		err := tx.QueryRow(ctx, `SELECT replace(w.record_id::text, '-', ''), t.class
			FROM email_watermarks w
			JOIN records.task t ON t.id = w.record_id
			WHERE w.token = $1`, msg.Watermark).Scan(&recordID, &tableID)
		if err == nil {
			if own := c.OfID(tableID); own != nil {
				return recordID, own, nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
	}

	// 2. In-Reply-To / References header match (newest references first).
	refIDs := make([]string, 0, len(msg.InReplyTo)+len(msg.References))
	refIDs = append(refIDs, msg.InReplyTo...)
	for i := len(msg.References) - 1; i >= 0; i-- {
		refIDs = append(refIDs, msg.References[i])
	}
	for _, ref := range refIDs {
		local, _, _ := strings.Cut(ref, "@")
		var recordID string
		var class int
		err := tx.QueryRow(ctx, `SELECT replace(t.id::text, '-', ''), t.class
			FROM email_outbox o
			JOIN records.task t ON t.id = o.record_id
			WHERE o.message_id = $1 OR o.message_id = $2 OR o.thread_id = $1 OR o.thread_id = $2
			ORDER BY o.id DESC LIMIT 1`, ref, local).Scan(&recordID, &class)
		if err == nil {
			if own := c.OfID(class); own != nil {
				return recordID, own, nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}

		err = tx.QueryRow(ctx, `SELECT replace(t.id::text, '-', ''), t.class
			FROM email_inbound_log l
			JOIN records.task t ON t.id = l.record_id
			WHERE l.message_id = $1 AND l.record_id IS NOT NULL
			ORDER BY l.id DESC LIMIT 1`, ref).Scan(&recordID, &class)
		if err == nil {
			if own := c.OfID(class); own != nil {
				return recordID, own, nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
	}

	// 3. Subject ticket number match ([INC0000001] or Re: INC0000001).
	if num := extractTicketNumber(msg.Subject); num != "" {
		var recordID string
		var class int
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), class
			FROM records.task WHERE upper(number) = upper($1) LIMIT 1`, num).Scan(&recordID, &class)
		if err == nil {
			if own := c.OfID(class); own != nil {
				return recordID, own, nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
	}

	return "", nil, nil
}

func extractTicketNumber(subject string) string {
	if m := bracketTicketRe.FindStringSubmatch(subject); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	if m := replyTicketRe.FindStringSubmatch(subject); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	return ""
}

func saveInboundAttachments(ctx context.Context, tx pgx.Tx, own *tables.Table, recordID string, parts []AttachmentPart, byEmail, uploaderID string) (attached, skipped int, err error) {
	for _, part := range parts {
		fileName, contentType, digest, verr := journal.ValidateAttachment(part.FileName, part.Data)
		if verr != nil {
			// Drop unsafe/invalid attachments (e.g. .exe, .html, .svg, path traversal)
			// without rejecting the legitimate text of the email.
			skipped++
			continue
		}
		if _, err := journal.SaveAttachment(ctx, tx, own, recordID, fileName, contentType, digest, part.Data, false, byEmail, uploaderID); err != nil {
			return attached, skipped, err
		}
		attached++
	}
	return attached, skipped, nil
}

func isDuplicateMsgID(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "email_inbound_log_message_id"
}
