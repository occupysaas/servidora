package inbound

import (
	"mime"
	"strings"
)

// systemLocalParts are automated daemon, bounce, and no-reply mailboxes that
// must never open tickets or trigger replies.
var systemLocalParts = map[string]bool{
	"autoresponder": true,
	"autoreply":     true,
	"bounce":        true,
	"bounces":       true,
	"daemon":        true,
	"do-not-reply":  true,
	"donotreply":    true,
	"mailer-daemon": true,
	"no-reply":      true,
	"noreply":       true,
	"null":          true,
	"postmaster":    true,
}

// CheckLoop inspects headers, MIME type, return path, and sender addresses to
// suppress automatic emails, bounces, mailing lists, and self-loops.
// It returns ("", "") when the message is safe to process.
func CheckLoop(msg *Parsed, ownAddresses []string, ownHost string) (action, reason string) {
	if msg == nil {
		return "rejected_invalid", "missing message"
	}

	// 1. Our own origin/loop header guarantees zero self-loops even if relayed.
	if origin := strings.TrimSpace(msg.Headers.Get("X-Servidora-Origin")); origin != "" {
		return "ignored_loop", "message originated from Servidora (X-Servidora-Origin)"
	}
	for _, loopVal := range msg.Headers["X-Loop"] {
		low := strings.ToLower(strings.TrimSpace(loopVal))
		if low == "" {
			continue
		}
		if ownHost != "" && strings.Contains(low, strings.ToLower(ownHost)) {
			return "ignored_loop", "X-Loop header matches this site"
		}
		for _, own := range ownAddresses {
			if own != "" && strings.EqualFold(low, own) {
				return "ignored_loop", "X-Loop header matches Servidora mailbox"
			}
		}
	}

	// 2. Own-address guard: never process mail sent from our own addresses.
	for _, own := range ownAddresses {
		if own != "" && strings.EqualFold(msg.From, own) {
			return "ignored_loop", "sender matches Servidora mailbox address"
		}
	}

	// 3. Empty Return-Path (RFC 5321 bounce / DSN envelope).
	if msg.ReturnPath == "<>" {
		return "ignored_auto", "empty Return-Path indicates bounce or automatic notice"
	}

	// 4. RFC 3834 Auto-Submitted header (anything except "no" is automatic).
	if autoSub := strings.ToLower(strings.TrimSpace(msg.Headers.Get("Auto-Submitted"))); autoSub != "" && autoSub != "no" {
		return "ignored_auto", "Auto-Submitted header: " + autoSub
	}

	// 5. Precedence header (bulk / junk / list / auto_reply).
	switch prec := strings.ToLower(strings.TrimSpace(msg.Headers.Get("Precedence"))); prec {
	case "bulk", "junk", "list", "auto_reply", "auto-reply":
		return "ignored_auto", "Precedence header: " + prec
	}

	// 6. Exchange / vacation / failure / mailing-list headers.
	if strings.TrimSpace(msg.Headers.Get("X-Auto-Response-Suppress")) != "" {
		return "ignored_auto", "X-Auto-Response-Suppress header present"
	}
	switch strings.ToLower(strings.TrimSpace(msg.Headers.Get("X-Autoreply"))) {
	case "yes", "true", "1":
		return "ignored_auto", "X-Autoreply header present"
	}
	if strings.TrimSpace(msg.Headers.Get("X-Autorespond")) != "" {
		return "ignored_auto", "X-Autorespond header present"
	}
	if strings.TrimSpace(msg.Headers.Get("X-Failed-Recipients")) != "" {
		return "ignored_auto", "X-Failed-Recipients indicates delivery failure"
	}
	if strings.TrimSpace(msg.Headers.Get("List-Id")) != "" || strings.TrimSpace(msg.Headers.Get("List-Unsubscribe")) != "" {
		return "ignored_auto", "mailing list header present"
	}

	// 7. DSN / MDN report MIME types (RFC 3462).
	if msg.ContentType != "" {
		if mt, _, err := mime.ParseMediaType(msg.ContentType); err == nil {
			switch strings.ToLower(mt) {
			case "multipart/report", "message/delivery-status", "message/disposition-notification":
				return "ignored_auto", "delivery or disposition report (" + strings.ToLower(mt) + ")"
			}
		}
	}

	// 8. System / no-reply / bounce sender local-parts.
	if local, _, ok := strings.Cut(strings.ToLower(msg.From), "@"); ok {
		if systemLocalParts[local] ||
			strings.HasPrefix(local, "bounce+") ||
			strings.HasPrefix(local, "bounces+") ||
			strings.HasPrefix(local, "noreply+") ||
			strings.HasPrefix(local, "no-reply+") ||
			strings.HasPrefix(local, "mailer-daemon") {
			return "ignored_auto", "system or no-reply sender address"
		}
	}

	return "", ""
}
