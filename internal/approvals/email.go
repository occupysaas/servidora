package approvals

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/mail"
)

const (
	linkLife = 7 * 24 * time.Hour
	maxTries = 17 // about two days
)

// Deliver sends the emails that wait until ctx ends. Several servers can do it
// at once.
func Deliver(ctx context.Context, db *pgxpool.Pool, sender *mail.Sender, site string) {
	every := time.NewTicker(5 * time.Second)
	defer every.Stop()
	for {
		for {
			more, err := deliver(ctx, db, sender, site)
			if err != nil && ctx.Err() == nil {
				slog.Error("send an email about an approval", "error", err)
			}
			if !more || err != nil {
				break
			}
		}
		if _, err := db.Exec(ctx, "DELETE FROM approval_links WHERE expires_at < now()"); err != nil && ctx.Err() == nil {
			slog.Error("delete old links", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// deliver sends the next email, and says whether there may be more to send now.
func deliver(ctx context.Context, db *pgxpool.Pool, sender *mail.Sender, site string) (bool, error) {
	var id int64
	var approval, user string
	var tries int
	// Nobody else takes it for a while. If this server stops, another tries again.
	err := db.QueryRow(ctx, `UPDATE approval_emails SET tries = tries + 1, next_at = now() + least(interval '1 minute' * power(2, least(tries, 9)), interval '6 hours')
		WHERE id = (SELECT id FROM approval_emails WHERE next_at <= now() ORDER BY next_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, approval_id::text, user_id::text, tries`).Scan(&id, &approval, &user, &tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	done := func() error {
		_, err := db.Exec(ctx, "DELETE FROM approval_emails WHERE id = $1", id)
		return err
	}
	var to, title, by string
	token := newToken()
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// The lock lets no answer slip in before the link is there.
		if err := tx.QueryRow(ctx, `SELECT u.email, coalesce(t.short_description, ''), coalesce(o.name, '')
			FROM records.sysapproval_approver a JOIN records.task t ON t.id = a.sysapproval JOIN users u ON u.id = $2::uuid AND u.active LEFT JOIN users o ON o.id = t.opened_by
			JOIN approval_rounds r ON r.id = a.round
			WHERE a.id = $1::uuid AND a.state = 'requested' AND (a.approver = $2::uuid
				-- Only who is still the deputy.
				OR NOT $2::uuid = ANY(r.asked_by) AND EXISTS (SELECT FROM users u JOIN users d ON `+away+` WHERE u.id = a.approver AND d.id = $2::uuid)) FOR SHARE OF a`, approval, user).Scan(&to, &title, &by); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO approval_links (token_hash, approval_id, user_id, expires_at) VALUES ($1, $2::uuid, $3::uuid, $4)", hash(token), approval, user, time.Now().Add(linkLife))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, done() // nobody has to answer any more
	} else if err != nil {
		return false, err
	}
	text := mail.Phrase{Key: "email.approval", Values: map[string]string{"name": by}}
	err = sender.Send(ctx, mail.Message{To: to, Text: text, Title: title,
		// After the #, browsers keep it to themselves, so it is in no log.
		Link: site + "/approve#" + token, Button: mail.Phrase{Key: "email.approvalOpen"}, Note: mail.Phrase{Key: "email.approvalNote"}, ID: "approval-" + approval + "-" + user})
	if err == nil {
		return true, done()
	}
	if !errors.Is(err, mail.ErrUnsure) {
		if _, gone := db.Exec(ctx, "DELETE FROM approval_links WHERE token_hash = $1", hash(token)); gone != nil {
			return false, errors.Join(err, gone)
		}
	}
	if errors.Is(err, mail.ErrRefused) || tries >= maxTries {
		slog.Warn("an email about an approval can't be sent", "approval", approval, "error", err)
		return true, done()
	}
	if errors.Is(err, mail.ErrLater) || errors.Is(err, mail.ErrUnsure) {
		slog.Warn("an email about an approval will be sent later", "approval", approval, "error", err)
		return true, nil
	}
	return false, err // the server can't be reached
}
