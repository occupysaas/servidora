package inbound

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/journal"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxShortDescRunes = 255
	maxDescRunes      = 32_000
	maxCommentRunes   = 100_000
	maxReferences     = 20
)

var (
	// subjectTicketRe matches bracketed ticket numbers like [INC0000001] or
	// reply-prefixed numbers like "Re: INC0000001 ...".
	bracketTicketRe = regexp.MustCompile(`(?i)\[([A-Z]{2,10}\d{7,})\]`)
	replyTicketRe   = regexp.MustCompile(`(?i)^(?:(?:re|fw|fwd|aw|sv|tr)\s*:\s*)+\s*([A-Z]{2,10}\d{7,})\b`)
)

// Settings holds the administrator-managed email integration configuration.
type Settings struct {
	Enabled        bool     `json:"enabled"`
	ReplyTo        string   `json:"replyTo"`
	UnknownSender  string   `json:"unknownSender"`
	AllowedDomains []string `json:"allowedDomains"`
	// VerifiedBy is the name that the mail server which checks senders gives
	// itself in the Authentication-Results header. Without it, no message is
	// accepted.
	VerifiedBy      string `json:"verifiedBy"`
	NotifyOnCreate  bool   `json:"notifyOnCreate"`
	NotifyOnComment bool   `json:"notifyOnComment"`
	NotifyOnAssign  bool   `json:"notifyOnAssign"`
	NotifyOnResolve bool   `json:"notifyOnResolve"`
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
	err := tx.QueryRow(ctx, `SELECT enabled, reply_to, unknown_sender, allowed_domains, verified_by,
		notify_on_create, notify_on_comment, notify_on_assign, notify_on_resolve
		FROM email_settings WHERE id = 1`).Scan(
		&cfg.Enabled, &cfg.ReplyTo, &cfg.UnknownSender, &cfg.AllowedDomains, &cfg.VerifiedBy,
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
	err := db.QueryRow(ctx, `SELECT enabled, reply_to, unknown_sender, allowed_domains, verified_by,
		notify_on_create, notify_on_comment, notify_on_assign, notify_on_resolve,
		inbound_token_hash IS NOT NULL
		FROM email_settings WHERE id = 1`).Scan(
		&cfg.Enabled, &cfg.ReplyTo, &cfg.UnknownSender, &cfg.AllowedDomains, &cfg.VerifiedBy,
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
		return s.accept(ctx, tx, c, msg, &res)
	})
	if isDuplicateMsgID(err) {
		return Result{Action: "ignored_duplicate", Reason: "Duplicate Message-ID."}, nil
	}
	// The rules for records can refuse it. Sending it again wouldn't help.
	var refused *httpapi.Error
	if errors.As(err, &refused) {
		res = Result{Action: "rejected_invalid", Reason: refused.Message, SkippedAttachments: msg.SkippedAttachments + len(msg.Attachments)}
		for _, field := range slices.Sorted(maps.Keys(refused.Fields)) {
			res.Reason += " " + field + ": " + refused.Fields[field]
		}
		err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return log(ctx, tx, msg, res) })
		if isDuplicateMsgID(err) {
			return Result{Action: "ignored_duplicate", Reason: "Duplicate Message-ID."}, nil
		}
	}
	return res, err
}

func log(ctx context.Context, tx pgx.Tx, msg *Parsed, res Result) error {
	return logInboundTx(ctx, tx, msg.MessageID, msg.From, msg.To, msg.Subject, res.Action, res.Reason, res.RecordID, res.Table, res.Attachments)
}

// accept decides what to do with a message, does it and logs it.
func (s *Service) accept(ctx context.Context, tx pgx.Tx, c *tables.Catalog, msg *Parsed, res *Result) error {
	not := func(action, reason string) error {
		res.Action, res.Reason = action, reason
		return log(ctx, tx, msg, *res)
	}
	cfg, err := loadSettingsTx(ctx, tx)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		res.Action, res.Reason = "ignored_disabled", "Inbound email processing is disabled."
		return logInboundTx(ctx, tx, "", msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
	}
	if msg.MessageID != "" {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM email_inbound_log WHERE message_id = $1)", msg.MessageID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			res.Action, res.Reason = "ignored_duplicate", "Duplicate Message-ID."
			return nil
		}
	}
	if !verified(msg, cfg.VerifiedBy) {
		reason := "The mail server didn't confirm the sender."
		if cfg.VerifiedBy == "" {
			reason = "No mail server is set that checks senders."
		}
		// Without the ID, so that a forged message can't keep the real one out.
		res.Action, res.Reason = "rejected_unverified", reason
		return logInboundTx(ctx, tx, "", msg.From, msg.To, msg.Subject, res.Action, res.Reason, "", "", 0)
	}

	person, isKnown, action, err := sender(ctx, tx, cfg, msg)
	if err != nil {
		return err
	}
	switch action {
	case "rejected_inactive_sender":
		return not(action, "Sender account is inactive.")
	case "rejected_unknown_sender":
		return not(action, "Unknown sender is not permitted by email policy.")
	}

	id, own, err := findExistingRecord(ctx, tx, c, msg)
	if err != nil {
		return err
	}
	if own != nil {
		if !isKnown {
			return not("rejected_access", "Unknown senders cannot comment on existing records.")
		}
		return s.comment(ctx, tx, c, own, id, msg, person, res)
	}

	isGuest := !isKnown && cfg.UnknownSender == "guest_incident"
	if isGuest {
		person = access.System
		person.Email, person.Name = msg.From, displayNameFromEmail(msg.From, msg.FromName)
	} else if !isKnown {
		if person, action, err = addSender(ctx, tx, msg); err != nil {
			return err
		} else if action != "" {
			return not(action, "Sender account is inactive.")
		}
	}
	incident := c.Table("incident")
	if incident == nil {
		return errors.New("incident table is not configured")
	}
	values := map[string]any{"contact_type": "email", "caller_id": person.ID, "opened_by": person.ID}
	short := truncateRunes(msg.Subject, maxShortDescRunes)
	if short == "" {
		short = "(No subject)"
	}
	text := msg.Text
	if isGuest {
		from := msg.From
		if msg.FromName != "" {
			from = msg.FromName + " <" + msg.From + ">"
		}
		text = strings.TrimSpace("From: " + from + "\n\n" + text)
	}
	values["short_description"], values["description"] = short, truncateRunes(text, maxDescRunes)
	if id, err = s.Records.Save(ctx, tx, c, incident, "", values, false, person); err != nil {
		return err
	}
	writable, err := records.Writable(ctx, tx, c, incident.Name, id, person)
	if err != nil {
		return err
	}
	files := msg.Attachments
	if !journal.CanUploadFiles(incident, writable, person) {
		files = nil
		res.SkippedAttachments += len(msg.Attachments)
	}
	saved, skipped, err := saveInboundAttachments(ctx, tx, incident, id, files, person)
	if err != nil {
		return err
	}
	return done(ctx, tx, msg, res, "created_incident", incident, id, len(saved), skipped)
}

// done logs what became of a message.
func done(ctx context.Context, tx pgx.Tx, msg *Parsed, res *Result, action string, own *tables.Table, id string, attached, skipped int) error {
	res.Action, res.Table, res.RecordID, res.Attachments = action, own.Name, id, attached
	res.SkippedAttachments += skipped
	if err := tx.QueryRow(ctx, "SELECT coalesce(number, '') FROM records.task WHERE id = $1::uuid", id).Scan(&res.Number); err != nil {
		return err
	}
	return log(ctx, tx, msg, *res)
}

// sender finds out who sent a message and what they may do, or why they can't
// send any. Someone without an account may only report something new.
func sender(ctx context.Context, tx pgx.Tx, cfg Settings, msg *Parsed) (p access.Person, known bool, action string, err error) {
	var u auth.User
	var active bool
	err = tx.QueryRow(ctx, "SELECT replace(id::text, '-', ''), email, name, administrator, active FROM users WHERE email = lower($1)", msg.From).
		Scan(&u.ID, &u.Email, &u.Name, &u.Administrator, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		if cfg.UnknownSender == "reject" || !domainAllowed(msg.From, cfg.AllowedDomains) {
			action = "rejected_unknown_sender"
		}
		return p, false, action, nil
	}
	if err != nil {
		return p, false, "", err
	}
	if !active {
		return p, true, "rejected_inactive_sender", nil
	}
	p, err = access.Load(ctx, tx, u)
	return p, true, "", err
}

// addSender makes an account for a sender without a password. Another message of
// theirs may do the same right now.
func addSender(ctx context.Context, tx pgx.Tx, msg *Parsed) (access.Person, string, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO users (email, name, password_hash, administrator, active, created_by, updated_by)
		VALUES (lower($1), $2, '', false, true, 'servidora', 'servidora') ON CONFLICT (email) DO NOTHING`, msg.From, displayNameFromEmail(msg.From, msg.FromName)); err != nil {
		return access.Person{}, "", err
	}
	p, _, action, err := sender(ctx, tx, Settings{}, msg)
	return p, action, err
}

// comment adds a reply to the comments of a record, and never to the notes of the
// staff.
func (s *Service) comment(ctx context.Context, tx pgx.Tx, c *tables.Catalog, own *tables.Table, id string, msg *Parsed, p access.Person, res *Result) error {
	refuse := func(action, reason string) error {
		res.Action, res.Reason = action, reason
		return log(ctx, tx, msg, *res)
	}
	const denied = "Sender does not have permission to comment on this record."
	_, err := journal.ResolveRecord(ctx, tx, c, own, id, p, true)
	var known *httpapi.Error
	if errors.As(err, &known) {
		return refuse("rejected_access", denied)
	} else if err != nil {
		return err
	}
	writable, err := records.Writable(ctx, tx, c, own.Name, id, p)
	if err != nil {
		return err
	}
	f := own.Field("comments")
	if f == nil || f.Type != tables.Journal || !p.Field(f, tables.Write) || !journal.CanPostToField(own, f, writable, p) {
		return refuse("rejected_access", denied)
	}
	files := msg.Attachments
	if !journal.CanUploadFiles(own, writable, p) {
		files = nil
		res.SkippedAttachments += len(msg.Attachments)
	}
	saved, skipped, err := saveInboundAttachments(ctx, tx, own, id, files, p)
	if err != nil {
		return err
	}
	text := truncateRunes(msg.ReplyText, maxCommentRunes)
	if text == "" {
		text = truncateRunes(strings.Join(saved, ", "), maxCommentRunes)
	}
	if text == "" {
		res.SkippedAttachments += skipped
		return refuse("rejected_invalid", "The reply has no new text.")
	}
	// Like any other change, so that service levels, flows and notifications see
	// it. What the sender may do was checked above.
	if err := records.Change(ctx, tx, c, own.Name, id, map[string]any{f.Name: text}, p.Unlimited()); err != nil {
		return err
	}
	return done(ctx, tx, msg, res, "added_comment", own, id, len(saved), skipped)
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

	// 2. In-Reply-To and the newest References.
	refs := slices.Clone(msg.InReplyTo)
	for _, ref := range slices.Backward(msg.References) {
		refs = append(refs, ref)
	}
	refs = refs[:min(len(refs), maxReferences)]
	locals, threads := make([]string, len(refs)), make([]string, len(refs))
	for i, ref := range refs {
		locals[i], _, _ = strings.Cut(ref, "@")
		if id, ok := strings.CutPrefix(locals[i], threadPrefix); ok && records.IsID(id) {
			threads[i] = id
		}
	}
	var recordID string
	var class int
	err := tx.QueryRow(ctx, `SELECT replace(t.id::text, '-', ''), t.class
		FROM unnest($1::text[], $2::text[], $3::text[]) WITH ORDINALITY AS r(ref, local, thread, n)
		CROSS JOIN LATERAL (
			SELECT nullif(r.thread, '')::uuid AS id
			UNION ALL SELECT record_id FROM email_outbox WHERE message_id = r.local
			UNION ALL SELECT record_id FROM email_inbound_log WHERE message_id = r.ref AND message_id <> ''
		) AS found JOIN records.task t ON t.id = found.id
		ORDER BY r.n LIMIT 1`, refs, locals, threads).Scan(&recordID, &class)
	if err == nil {
		if own := c.OfID(class); own != nil {
			return recordID, own, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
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

// saveInboundAttachments skips files that aren't safe or for which there is no room,
// without refusing the text of the message. It returns the names of the others.
func saveInboundAttachments(ctx context.Context, tx pgx.Tx, own *tables.Table, recordID string, parts []AttachmentPart, p access.Person) (saved []string, skipped int, err error) {
	for _, part := range parts {
		file, err := journal.ValidateAttachment(part.FileName, part.Data)
		if err == nil {
			_, err = journal.SaveAttachment(ctx, tx, own, recordID, file, false, p)
		}
		var known *httpapi.Error
		if errors.As(err, &known) {
			skipped++
			continue
		} else if err != nil {
			return saved, skipped, err
		}
		saved = append(saved, file.Name)
	}
	return saved, skipped, nil
}

func isDuplicateMsgID(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "email_inbound_log_message_id"
}
