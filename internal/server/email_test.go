package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/servidora/internal/inbound"
	"github.com/occupysaas/servidora/internal/mail"
	"github.com/occupysaas/servidora/internal/mail/mailtest"
)

func drainOutbox(t *testing.T, s *site, smtp *mailtest.Server) {
	t.Helper()
	sender, err := mail.New(mail.Config{
		Addr: smtp.Addr,
		From: "Servidora <servidora@example.com>",
		TLS:  "off",
	}, "https://servidora.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		more, err := inbound.DeliverOne(t.Context(), s.db, sender, "https://servidora.example.com")
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
}

// postRawEmail sends a message as mx.example.com would, which confirms the domain
// of the sender.
func postRawEmail(t *testing.T, c *client, status int, raw string) reply {
	t.Helper()
	from := regexp.MustCompile(`(?m)^From: .*?@([^>\s]+)`).FindStringSubmatch(raw)
	return postUnchecked(t, c, status, "Authentication-Results: mx.example.com; dmarc=pass header.from="+from[1]+"\r\n"+raw)
}

func postUnchecked(t *testing.T, c *client, status int, raw string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", c.site.url+"/api/servidora/1/email/inbound", strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "message/rfc822")
	for k, v := range c.header {
		req.Header[k] = v
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	if res.StatusCode != status {
		t.Fatalf("POST inbound = %d %s, want %d", res.StatusCode, buf.String(), status)
	}
	out := reply{t: t, header: res.Header}
	if buf.Len() > 0 {
		if err := json.Unmarshal(buf.Bytes(), &out.body); err != nil {
			t.Fatalf("invalid json: %v in %s", err, buf.String())
		}
	}
	return out
}

func TestEmailSettingsTemplatesTokensAndAdminLog(t *testing.T) {
	t.Parallel()
	s := newSiteWith(t, Config{
		URL:        "https://servidora.example.com",
		Email:      true,
		SMTPFrom:   "servidora@example.com",
		SMTPServer: "127.0.0.1:2525",
	})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	// Non-admin is forbidden from all email admin and inbound endpoints.
	mei.want(403, "GET", "/api/servidora/1/email/settings", "")
	mei.want(403, "PUT", "/api/servidora/1/email/settings", `{"enabled":true,"unknownSender":"reject"}`)
	mei.want(403, "POST", "/api/servidora/1/email/token", "")
	mei.want(403, "GET", "/api/servidora/1/email/templates", "")
	mei.want(403, "GET", "/api/servidora/1/email/log", "")
	postRawEmail(t, mei, 403, "From: mei@example.com\r\nSubject: Hi\r\n\r\nBody")

	// Admin reads defaults.
	got := ada.want(200, "GET", "/api/servidora/1/email/settings", "")
	equal(t, "enabled default", got.at("settings", "enabled"), false)
	equal(t, "unknownSender default", got.at("settings", "unknownSender"), "reject")
	equal(t, "smtpConfigured", got.at("smtpConfigured"), true)
	equal(t, "smtpFrom", got.at("smtpFrom"), "servidora@example.com")

	// Validation rejects bad reply-to, unknownSender, and domains.
	ada.want(400, "PUT", "/api/servidora/1/email/settings", `{"enabled":true,"replyTo":"not-an-email","unknownSender":"bad","allowedDomains":["http://evil.com"]}`)

	// Admin enables email with valid settings.
	updated := ada.want(200, "PUT", "/api/servidora/1/email/settings", `{
		"enabled": true,
		"replyTo": "support@example.com",
		"unknownSender": "reject",
		"allowedDomains": ["example.com"],
		"verifiedBy": "mx.example.com",
		"notifyOnCreate": true,
		"notifyOnComment": true,
		"notifyOnAssign": true,
		"notifyOnResolve": true
	}`)
	equal(t, "enabled", updated.at("settings", "enabled"), true)
	equal(t, "replyTo", updated.at("settings", "replyTo"), "support@example.com")

	// Admin lists and edits a template.
	tmpls := ada.want(200, "GET", "/api/servidora/1/email/templates", "")
	if len(tmpls.at("templates").([]any)) != 5 {
		t.Fatalf("want 5 templates, got %v", tmpls.at("templates"))
	}
	ada.want(400, "PUT", "/api/servidora/1/email/templates/incident_resolved", `{"name":"Resolved","enabled":true,"subject":"Bad\nHeader","body":"ok"}`)
	edited := ada.want(200, "PUT", "/api/servidora/1/email/templates/incident_resolved", `{"name":"Incident resolved","enabled":true,"subject":"[Resolved {number}] {short_description}","body":"Resolved ticket {number} for {caller}."}`)
	equal(t, "edited subject", edited.at("subject"), "[Resolved {number}] {short_description}")

	// Rotate inbound bearer token and verify auth (and zero leakage in admin_log).
	tok := ada.want(201, "POST", "/api/servidora/1/email/token", "").at("token").(string)
	if !strings.HasPrefix(tok, "servidora_in_") {
		t.Fatalf("unexpected token prefix: %q", tok)
	}
	webhook := s.anonymous()
	webhook.header.Set("Authorization", "Bearer "+tok)
	res := postRawEmail(t, webhook, 201, "From: mei@example.com\r\nMessage-ID: <tok-1@example.com>\r\nSubject: Token ingest\r\n\r\nVia bearer token.")
	equal(t, "token ingest action", res.at("action"), "created_incident")

	badWebhook := s.anonymous()
	badWebhook.header.Set("Authorization", "Bearer servidora_in_wrongtoken")
	postRawEmail(t, badWebhook, 401, "From: mei@example.com\r\nSubject: Nope\r\n\r\nBody")

	// Revoke token -> previously valid token returns 401.
	ada.want(204, "DELETE", "/api/servidora/1/email/token", "")
	postRawEmail(t, webhook, 401, "From: mei@example.com\r\nSubject: Revoked\r\n\r\nBody")

	// Admin log recorded settings, template, and token changes without leaking the secret token.
	logRes := ada.want(200, "GET", "/api/servidora/1/log", "")
	rawLog, _ := json.Marshal(logRes.body)
	if strings.Contains(string(rawLog), tok) {
		t.Fatal("inbound token leaked into admin_log")
	}
	for _, action := range []string{"email_settings_changed", "email_template_changed", "email_token_changed"} {
		if !strings.Contains(string(rawLog), action) {
			t.Errorf("admin_log missing %s: %s", action, rawLog)
		}
	}
}

func TestEmailInboundCreateReplyThreadingAndWorkNotesIsolation(t *testing.T) {
	t.Parallel()
	smtp := mailtest.New(t)
	s := newSiteWith(t, Config{
		URL:        "https://servidora.example.com",
		Email:      true,
		SMTPFrom:   "servidora@example.com",
		SMTPServer: smtp.Addr,
	})
	bobID := s.addUser("bob@example.com", "Bob Requester", false)
	_ = bobID
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	// While disabled, inbound email is ignored_disabled without burning Message-ID.
	disabledRes := postRawEmail(t, ada, 200, "From: mei@example.com\r\nMessage-ID: <m-1@example.com>\r\nSubject: VPN outage\r\n\r\nCannot connect to VPN.")
	equal(t, "disabled action", disabledRes.at("action"), "ignored_disabled")

	// Enable email.
	ada.want(200, "PUT", "/api/servidora/1/email/settings", `{
		"enabled": true,
		"replyTo": "support@example.com",
		"unknownSender": "reject",
		"allowedDomains": [],
		"verifiedBy": "mx.example.com",
		"notifyOnCreate": true,
		"notifyOnComment": true,
		"notifyOnAssign": true,
		"notifyOnResolve": true
	}`)

	// 1. Mei sends a new email -> creates incident + queues incident_created notification with watermark.
	created := postRawEmail(t, ada, 201, "From: Mei Tanaka <mei@example.com>\r\nMessage-ID: <m-1@example.com>\r\nSubject: VPN outage\r\n\r\nCannot connect to VPN.")
	equal(t, "created action", created.at("action"), "created_incident")
	incID := created.at("recordId").(string)
	incNum := created.at("number").(string)
	if incID == "" || !strings.HasPrefix(incNum, "INC") {
		t.Fatalf("unexpected incident id=%q number=%q", incID, incNum)
	}

	// Duplicate Message-ID is idempotently ignored.
	dup := postRawEmail(t, ada, 200, "From: Mei Tanaka <mei@example.com>\r\nMessage-ID: <m-1@example.com>\r\nSubject: VPN outage\r\n\r\nCannot connect to VPN.")
	equal(t, "dup action", dup.at("action"), "ignored_duplicate")

	// Deliver outbound notification and inspect watermark + headers.
	drainOutbox(t, s, smtp)
	msgs := smtp.Messages()
	if len(msgs) != 1 {
		t.Fatalf("want 1 outbound email on create, got %d", len(msgs))
	}
	equal(t, "create recipient", msgs[0].To, "mei@example.com")
	hdr, plain, _ := mailtest.Read(t, msgs[0].Data)
	watermark := hdr.Get("X-Servidora-Watermark")
	outMsgID := hdr.Get("Message-Id")
	if !strings.HasPrefix(watermark, "Ref:MSG-") {
		t.Fatalf("missing watermark header: %q", watermark)
	}
	if !strings.Contains(plain, "["+watermark+"]") {
		t.Fatalf("plain body missing watermark: %q", plain)
	}
	equal(t, "Reply-To header", hdr.Get("Reply-To"), "<support@example.com>")
	equal(t, "Auto-Submitted header", hdr.Get("Auto-Submitted"), "auto-generated")
	equal(t, "X-Servidora-Origin header", hdr.Get("X-Servidora-Origin"), "servidora.example.com")

	// 2. Ada assigns the incident to herself (no self-email) and adds an internal work_note:
	// ZERO outbound email must be sent for work_notes!
	ada.want(200, "PATCH", "/api/now/table/incident/"+incID, fmt.Sprintf(`{"assigned_to":%q}`, s.ada))
	ada.want(201, "POST", "/api/servidora/1/records/incident/"+incID+"/journal", `{"field":"work_notes","body":"INTERNAL_SECRET_DIAGNOSTIC"}`)
	ada.want(200, "PATCH", "/api/now/table/incident/"+incID, `{"work_notes":"INTERNAL_SECRET_FROM_TABLE_API"}`)
	drainOutbox(t, s, smtp)
	if len(smtp.Messages()) != 1 {
		t.Fatalf("work_notes must NEVER trigger outbound email! got %d messages", len(smtp.Messages()))
	}

	// 3. Ada posts a public comment -> Mei receives an email quoting ONLY the public comment, never work_notes.
	ada.want(201, "POST", "/api/servidora/1/records/incident/"+incID+"/journal", `{"field":"comments","body":"Please restart your VPN client."}`)
	drainOutbox(t, s, smtp)
	msgs = smtp.Messages()
	if len(msgs) != 2 {
		t.Fatalf("want 2 outbound emails after agent comment, got %d", len(msgs))
	}
	equal(t, "comment email to caller", msgs[1].To, "mei@example.com")
	_, commentPlain, commentHTML := mailtest.Read(t, msgs[1].Data)
	if !strings.Contains(commentPlain, "Please restart your VPN client.") || strings.Contains(commentPlain, "INTERNAL_SECRET") || strings.Contains(commentHTML, "INTERNAL_SECRET") {
		t.Fatalf("comment email leaked work_notes or missed comment: plain=%q", commentPlain)
	}

	// 4. Mei replies via watermark -> adds public comment (stripped of quote), notifies assigned agent Ada, NOT Mei!
	reply1 := fmt.Sprintf("From: mei@example.com\r\nMessage-ID: <m-2@example.com>\r\nSubject: Re: VPN outage\r\n\r\nRestarted, still failing.\r\n\r\nOn Mon Ada wrote:\r\n> Please restart.\r\n> [%s]\r\n", watermark)
	r1 := postRawEmail(t, ada, 200, reply1)
	equal(t, "watermark reply action", r1.at("action"), "added_comment")
	equal(t, "watermark reply record", r1.at("recordId"), incID)

	drainOutbox(t, s, smtp)
	msgs = smtp.Messages()
	if len(msgs) != 3 {
		t.Fatalf("want 3 outbound emails after caller reply, got %d", len(msgs))
	}
	equal(t, "caller reply notifies assigned agent", msgs[2].To, "ada@example.com")

	// 5. Mei replies via In-Reply-To header (no watermark, no number in subject) -> still threads into same incident!
	reply2 := fmt.Sprintf("From: mei@example.com\r\nMessage-ID: <m-3@example.com>\r\nIn-Reply-To: %s\r\nSubject: Follow up\r\n\r\nHere is another detail via In-Reply-To.", outMsgID)
	r2 := postRawEmail(t, ada, 200, reply2)
	equal(t, "in-reply-to action", r2.at("action"), "added_comment")
	equal(t, "in-reply-to record", r2.at("recordId"), incID)

	// 6. Mei replies via subject ticket number -> still threads into same incident!
	reply3 := fmt.Sprintf("From: mei@example.com\r\nMessage-ID: <m-4@example.com>\r\nSubject: Re: [%s] VPN outage\r\n\r\nMatched by ticket number.", incNum)
	r3 := postRawEmail(t, ada, 200, reply3)
	equal(t, "subject number action", r3.at("action"), "added_comment")
	equal(t, "subject number record", r3.at("recordId"), incID)

	// Verify Mei sees her comments and NEVER sees Ada's work_notes.
	journalRes := mei.want(200, "GET", "/api/servidora/1/records/incident/"+incID+"/journal", "")
	rawJournal, _ := json.Marshal(journalRes.body)
	if !strings.Contains(string(rawJournal), "Restarted, still failing.") ||
		!strings.Contains(string(rawJournal), "Here is another detail via In-Reply-To.") ||
		!strings.Contains(string(rawJournal), "Matched by ticket number.") {
		t.Fatalf("missing emailed comments in journal: %s", rawJournal)
	}
	if strings.Contains(string(rawJournal), "INTERNAL_SECRET") || strings.Contains(string(rawJournal), "On Mon Ada wrote") {
		t.Fatalf("journal leaked work_notes or failed to strip quote: %s", rawJournal)
	}

	// 7. Cross-user protection: Bob cannot inject comments into Mei's private incident by guessing [INC...] or watermark!
	bobAttack := fmt.Sprintf("From: bob@example.com\r\nMessage-ID: <bob-1@example.com>\r\nSubject: Re: [%s] Steal ticket\r\n\r\nUnauthorized comment [%s]", incNum, watermark)
	attackRes := postRawEmail(t, ada, 200, bobAttack)
	equal(t, "bob attack rejected", attackRes.at("action"), "rejected_access")

	// 8. Resolving the incident sends incident_resolved email to Mei.
	ada.want(200, "PATCH", "/api/now/table/incident/"+incID, `{"state":"6","close_code":"solved_permanently","close_notes":"Fixed tunnel"}`)
	drainOutbox(t, s, smtp)
	foundResolved := false
	for _, m := range smtp.Messages() {
		if m.To == "mei@example.com" {
			_, txt, _ := mailtest.Read(t, m.Data)
			if strings.Contains(txt, "marked as resolved") {
				foundResolved = true
			}
		}
	}
	if !foundResolved {
		t.Fatal("expected incident_resolved email to mei@example.com")
	}

	// 9. Verify inbound & outbound logs via API.
	inLog := ada.want(200, "GET", "/api/servidora/1/email/log?kind=inbound", "")
	if len(inLog.at("entries").([]any)) < 5 {
		t.Fatalf("expected inbound log entries, got %v", inLog.at("entries"))
	}
	outLog := ada.want(200, "GET", "/api/servidora/1/email/log?kind=outbound", "")
	if len(outLog.at("entries").([]any)) < 3 {
		t.Fatalf("expected outbound log entries, got %v", outLog.at("entries"))
	}

	// 10. Deleting the incident removes its watermark cleanly.
	ada.want(204, "DELETE", "/api/now/table/incident/"+incID, "")
	var wmCount int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM email_watermarks WHERE record_id = $1::uuid", incID).Scan(&wmCount); err != nil {
		t.Fatal(err)
	}
	equal(t, "watermarks after record delete", wmCount, 0)
}

func TestEmailLoopSuppressionUnknownSendersAndAttachments(t *testing.T) {
	t.Parallel()
	smtp := mailtest.New(t)
	s := newSiteWith(t, Config{
		URL:        "https://servidora.example.com",
		Email:      true,
		SMTPFrom:   "servidora@example.com",
		SMTPServer: smtp.Addr,
	})
	ada := s.signIn("ada@example.com")
	ada.want(200, "PUT", "/api/servidora/1/email/settings", `{
		"enabled": true,
		"replyTo": "support@example.com",
		"unknownSender": "reject",
		"allowedDomains": [],
		"verifiedBy": "mx.example.com",
		"notifyOnCreate": true,
		"notifyOnComment": true,
		"notifyOnAssign": true,
		"notifyOnResolve": true
	}`)

	// Loop & automatic email suppression: zero incidents, zero outbound emails.
	autoEmails := []struct {
		raw  string
		want string
	}{
		{"From: mei@example.com\r\nAuto-Submitted: auto-replied\r\nMessage-ID: <a1@ex>\r\nSubject: OOO\r\n\r\nAway.", "ignored_auto"},
		{"From: mei@example.com\r\nPrecedence: bulk\r\nMessage-ID: <a2@ex>\r\nSubject: Bulk\r\n\r\nBulk.", "ignored_auto"},
		{"Return-Path: <>\r\nFrom: mei@example.com\r\nMessage-ID: <a3@ex>\r\nSubject: Bounce\r\n\r\nBounce.", "ignored_auto"},
		{"From: servidora@example.com\r\nMessage-ID: <a4@ex>\r\nSubject: Self\r\n\r\nSelf.", "ignored_loop"},
		{"From: support@example.com\r\nMessage-ID: <a5@ex>\r\nSubject: ReplyToSelf\r\n\r\nSelf.", "ignored_loop"},
		{"From: mei@example.com\r\nX-Servidora-Origin: servidora.example.com\r\nMessage-ID: <a6@ex>\r\nSubject: Origin\r\n\r\nLoop.", "ignored_loop"},
		{"From: mailer-daemon@example.com\r\nMessage-ID: <a7@ex>\r\nSubject: Delivery Failure\r\n\r\nFailed.", "ignored_auto"},
	}
	for _, tc := range autoEmails {
		r := postRawEmail(t, ada, 200, tc.raw)
		equal(t, "auto suppression", r.at("action"), tc.want)
	}

	// Inactive account rejected without sending any email.
	inactiveID := s.addUser("gone@example.com", "Gone User", false)
	s.exec("UPDATE users SET active = false WHERE id = $1::uuid", inactiveID)
	rInactive := postRawEmail(t, ada, 200, "From: gone@example.com\r\nMessage-ID: <inact-1@ex>\r\nSubject: Help\r\n\r\nStill here.")
	equal(t, "inactive sender", rInactive.at("action"), "rejected_inactive_sender")

	// Unknown sender rejected under default policy, zero outbound email.
	rReject := postRawEmail(t, ada, 200, "From: stranger@outside.example\r\nMessage-ID: <str-1@ex>\r\nSubject: Help\r\n\r\nHi.")
	equal(t, "unknown rejected", rReject.at("action"), "rejected_unknown_sender")

	equal(t, "incidents after suppressed/rejected", len(ada.want(200, "GET", "/api/now/table/incident", "").at("result").([]any)), 0)
	drainOutbox(t, s, smtp)
	equal(t, "zero outbound after suppressed/rejected", len(smtp.Messages()), 0)

	// Switch unknownSender to create_user with allowedDomains = ["partner.example"].
	ada.want(200, "PUT", "/api/servidora/1/email/settings", `{
		"enabled": true,
		"replyTo": "support@example.com",
		"unknownSender": "create_user",
		"allowedDomains": ["partner.example"],
		"verifiedBy": "mx.example.com",
		"notifyOnCreate": true,
		"notifyOnComment": true,
		"notifyOnAssign": true,
		"notifyOnResolve": true
	}`)
	rBlockedDomain := postRawEmail(t, ada, 200, "From: nope@other.example\r\nMessage-ID: <dom-1@ex>\r\nSubject: Blocked\r\n\r\nHi.")
	equal(t, "disallowed domain rejected", rBlockedDomain.at("action"), "rejected_unknown_sender")

	rCreateUser := postRawEmail(t, ada, 201, "From: Nora Partner <nora@partner.example>\r\nMessage-ID: <dom-2@ex>\r\nSubject: Partner issue\r\n\r\nNeed help.")
	equal(t, "create_user incident", rCreateUser.at("action"), "created_incident")
	var noraAdmin bool
	var noraPw string
	if err := s.db.QueryRow(t.Context(), "SELECT administrator, password_hash FROM users WHERE email = 'nora@partner.example'").Scan(&noraAdmin, &noraPw); err != nil {
		t.Fatal(err)
	}
	equal(t, "auto-created user is not admin", noraAdmin, false)
	equal(t, "auto-created user has no password", noraPw, "")

	// Switch unknownSender to guest_incident (no account created, no outbound reply).
	ada.want(200, "PUT", "/api/servidora/1/email/settings", `{
		"enabled": true,
		"replyTo": "support@example.com",
		"unknownSender": "guest_incident",
		"allowedDomains": [],
		"verifiedBy": "mx.example.com",
		"notifyOnCreate": true,
		"notifyOnComment": true,
		"notifyOnAssign": true,
		"notifyOnResolve": true
	}`)
	rGuest := postRawEmail(t, ada, 201, "From: Guest <guest@visitor.example>\r\nMessage-ID: <guest-1@ex>\r\nSubject: Guest bug\r\n\r\nSomething broke.")
	equal(t, "guest_incident created", rGuest.at("action"), "created_incident")
	guestIncID := rGuest.at("recordId").(string)
	guestIncNum := rGuest.at("number").(string)
	var guestUsers int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE email = 'guest@visitor.example'").Scan(&guestUsers); err != nil {
		t.Fatal(err)
	}
	equal(t, "guest_incident does not create user", guestUsers, 0)

	// Guest cannot comment on an existing ticket.
	rGuestReply := postRawEmail(t, ada, 200, fmt.Sprintf("From: guest@visitor.example\r\nMessage-ID: <guest-2@ex>\r\nSubject: Re: [%s] Guest bug\r\n\r\nReply.", guestIncNum))
	equal(t, "guest cannot comment on existing ticket", rGuestReply.at("action"), "rejected_access")
	guestInc := ada.want(200, "GET", "/api/now/table/incident/"+guestIncID, "")
	equal(t, "guest's caller", guestInc.at("result", "caller_id"), "")
	equal(t, "guest's opener", guestInc.at("result", "opened_by"), "")
	equal(t, "guest's text", guestInc.at("result", "description"), "From: Guest <guest@visitor.example>\n\nSomething broke.")
	var toGuest int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM email_outbox WHERE record_id = $1::uuid", guestIncID).Scan(&toGuest); err != nil {
		t.Fatal(err)
	}
	equal(t, "nothing is sent to a guest", toGuest, 0)

	// Safe vs unsafe attachment filtering reusing S5's validator.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R'}
	elfBytes := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0, 0, 0, 0, 0}
	multipartRaw := strings.Join([]string{
		"From: mei@example.com",
		"Message-ID: <att-1@example.com>",
		"Subject: Screenshot and logs",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="attmix"`,
		"",
		"--attmix",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Attached are the logs.",
		"--attmix",
		`Content-Type: text/plain; name="notes.txt"`,
		`Content-Disposition: attachment; filename="notes.txt"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("safe text attachment\n")),
		"--attmix",
		`Content-Type: image/png; name="screen.png"`,
		`Content-Disposition: attachment; filename="screen.png"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString(pngBytes),
		"--attmix",
		`Content-Type: text/html; name="phish.html"`,
		`Content-Disposition: attachment; filename="phish.html"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>")),
		"--attmix",
		`Content-Type: application/octet-stream; name="malware.bin"`,
		`Content-Disposition: attachment; filename="malware.bin"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString(elfBytes),
		"--attmix",
		`Content-Type: text/plain; name="../etc/passwd"`,
		`Content-Disposition: attachment; filename="../etc/passwd"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("root:x:0:0")),
		"--attmix--",
		"",
	}, "\r\n")

	attRes := postRawEmail(t, ada, 201, multipartRaw)
	equal(t, "attachment incident created", attRes.at("action"), "created_incident")
	equal(t, "safe attachments count", attRes.at("attachments"), float64(2))
	equal(t, "unsafe attachments skipped", attRes.at("skippedAttachments"), float64(3))

	attIncID := attRes.at("recordId").(string)
	filesRes := s.signIn("mei@example.com").want(200, "GET", "/api/servidora/1/records/incident/"+attIncID+"/files", "")
	files := filesRes.at("files").([]any)
	equal(t, "stored files count", len(files), 2)
	rawFiles, _ := json.Marshal(files)
	if !strings.Contains(string(rawFiles), "notes.txt") || !strings.Contains(string(rawFiles), "screen.png") {
		t.Fatalf("missing safe files: %s", rawFiles)
	}
	if strings.Contains(string(rawFiles), "phish.html") || strings.Contains(string(rawFiles), "malware.bin") || strings.Contains(string(rawFiles), "passwd") {
		t.Fatalf("unsafe attachment leaked into record_attachments: %s", rawFiles)
	}
}

const emailOn = `{"enabled":true,"replyTo":"support@example.com","unknownSender":"create_user","allowedDomains":[],"verifiedBy":"mx.example.com",
	"notifyOnCreate":true,"notifyOnComment":true,"notifyOnAssign":true,"notifyOnResolve":true}`

// Anyone can write any address as the sender.
func TestEmailNeedsAVerifiedSender(t *testing.T) {
	t.Parallel()
	s := newSiteWith(t, Config{URL: "https://servidora.example.com"})
	ada := s.signIn("ada@example.com")
	settings := "/api/servidora/1/email/settings"
	ada.want(400, "PUT", settings, `{"unknownSender":"reject"}`)
	equal(t, "still off", ada.want(200, "GET", settings, "").at("settings", "enabled"), false)
	ada.want(200, "PUT", settings, strings.Replace(emailOn, "mx.example.com", "", 1))
	message := "From: ada@example.com\r\nMessage-ID: <1@example.com>\r\nSubject: Hello\r\n\r\nHello"
	equal(t, "without a server", postRawEmail(t, ada, 200, message).at("action"), "rejected_unverified")
	ada.want(200, "PUT", settings, emailOn)
	equal(t, "forged", postUnchecked(t, ada, 200, message).at("action"), "rejected_unverified")
	equal(t, "forged header", postUnchecked(t, ada, 200, "Authentication-Results: mx.evil.example; dmarc=pass header.from=example.com\r\n"+message).at("action"), "rejected_unverified")
	equal(t, "forged reply of a machine", postUnchecked(t, ada, 200, "Auto-Submitted: auto-replied\r\n"+message).at("action"), "ignored_auto")
	equal(t, "no sender", postUnchecked(t, ada, 200, strings.Replace(message, "From: ada@example.com\r\n", "", 1)).at("action"), "rejected_invalid")
	// The forged ones don't keep out the real one with the same ID.
	equal(t, "real", postRawEmail(t, ada, 201, message).at("action"), "created_incident")
}

// What a message says depends on what its recipient may read when it is sent.
func TestEmailFollowsTheRules(t *testing.T) {
	t.Parallel()
	smtp := mailtest.New(t)
	s := newSiteWith(t, Config{URL: "https://servidora.example.com", Email: true, SMTPFrom: "servidora@example.com", SMTPServer: smtp.Addr})
	ada := s.signIn("ada@example.com")
	ada.want(200, "PUT", "/api/servidora/1/email/settings", emailOn)
	bob, group := s.addUser("bob@example.com", "Bob", false), ""
	group = ada.want(201, "POST", "/api/now/table/sys_user_group", `{"name":"Network"}`).at("result", "sys_id").(string)
	ada.want(201, "POST", "/api/now/table/sys_user_grmember", fmt.Sprintf(`{"group":%q,"user":%q}`, group, bob))
	sent := func() int { drainOutbox(t, s, smtp); return len(smtp.Messages()) }
	state := func(event string) (status string) {
		t.Helper()
		if err := s.db.QueryRow(t.Context(), "SELECT status FROM email_outbox WHERE event = $1 ORDER BY id DESC LIMIT 1", event).Scan(&status); err != nil {
			t.Fatal(event, err)
		}
		return status
	}

	// Bob is in the group, but can't read incidents of others.
	id := ada.want(201, "POST", "/api/now/table/incident", fmt.Sprintf(`{"short_description":"Secret","caller_id":%q,"assignment_group":%q}`, s.mei, group)).at("result", "sys_id").(string)
	equal(t, "sent to the caller only", sent(), 1)
	equal(t, "to", smtp.Messages()[0].To, "mei@example.com")
	equal(t, "to who can't read it", state("incident_assigned"), "suppressed")

	// Someone loses the account while a message waits.
	comment := func(text string) {
		t.Helper()
		ada.want(201, "POST", "/api/servidora/1/records/incident/"+id+"/journal", fmt.Sprintf(`{"field":"comments","body":%q}`, text))
	}
	comment("While it waits")
	s.exec("UPDATE users SET active = false WHERE id = $1::uuid", s.mei)
	equal(t, "after the account ended", sent(), 1)
	equal(t, "comment", state("incident_commented"), "suppressed")
	s.exec("UPDATE users SET active = true WHERE id = $1::uuid", s.mei)
	ada.want(200, "PUT", "/api/servidora/1/email/templates/incident_commented", `{"name":"Comment","enabled":true,"subject":"News about {number}","body":"{actor} wrote."}`)
	comment("Now")
	equal(t, "to an active account", sent(), 2)
	if subject := smtp.Messages()[1].Data; !strings.Contains(string(subject), "Subject: News about INC") {
		t.Errorf("the message doesn't follow its template: %s", subject)
	}

	// The name of a group that she can't read stays out, although she may read the field.
	ada.rules("sys_user_group", `{"action":"read","role":"agent"}`)
	ada.want(200, "PUT", "/api/servidora/1/email/templates/incident_commented", `{"name":"Comment","enabled":true,"subject":"News","body":"Group <{assignment_group}>, {number}."}`)
	comment("Group")
	equal(t, "about a hidden group", sent(), 3)
	if _, text, _ := mailtest.Read(t, smtp.Messages()[2].Data); strings.Contains(text, "Network") || !strings.Contains(text, "Group <>, INC") {
		t.Errorf("the message names a hidden group: %s", text)
	}

	// Turned off while it waits.
	comment("Turned off")
	ada.want(200, "PUT", "/api/servidora/1/email/settings", strings.Replace(emailOn, `"notifyOnComment":true`, `"notifyOnComment":false`, 1))
	equal(t, "after it was turned off", sent(), 3)
}

// Replies that have nothing new, many references, and a reply with only a file.
func TestEmailReplies(t *testing.T) {
	t.Parallel()
	s := newSiteWith(t, Config{URL: "https://servidora.example.com"})
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.want(200, "PUT", "/api/servidora/1/email/settings", emailOn)
	made := postRawEmail(t, ada, 201, "From: mei@example.com\r\nMessage-ID: <first@example.com>\r\nSubject: Printer\r\n\r\nNo paper")
	id := made.at("recordId").(string)
	again := postRawEmail(t, ada, 200, "From: mei@example.com\r\nMessage-ID: <second@example.com>\r\nIn-Reply-To: <first@example.com>\r\nSubject: Re\r\n\r\nOn Monday Ada wrote:\r\n> Old text")
	equal(t, "only a quote", again.at("action"), "rejected_invalid")
	var refs strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&refs, " <%d@example.com>\r\n", i)
	}
	many := postRawEmail(t, ada, 200, "From: mei@example.com\r\nMessage-ID: <third@example.com>\r\nReferences:"+refs.String()+" <first@example.com>\r\nSubject: Re\r\n\r\nStill none")
	equal(t, "the newest reference", many.at("recordId"), id)
	file := postRawEmail(t, ada, 200, "From: mei@example.com\r\nMessage-ID: <fourth@example.com>\r\nIn-Reply-To: <first@example.com>\r\nSubject: Re\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n"+
		"--b\r\nContent-Type: text/plain; name=photo.txt\r\n\r\nA photo\r\n--b\r\nContent-Type: text/html; name=page.html\r\n\r\n<script>1</script>\r\n--b--\r\n")
	equal(t, "only a file", file.at("attachments"), float64(1))
	// Whoever may not add files to incidents can't do it by email either.
	ada.role("filer")
	rules := []string{`{"action":"write","field":"comments","role":"filer"}`}
	for _, r := range ada.want(200, "GET", tablesPath+"/task/rules", "").at("rules").([]any) {
		data, _ := json.Marshal(r)
		rules = append(rules, string(data))
	}
	ada.rules("task", strings.Join(rules, ","))
	bare := postRawEmail(t, ada, 201, "From: mei@example.com\r\nMessage-ID: <with-file@example.com>\r\nSubject: Another\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n"+
		"--b\r\nContent-Type: text/plain\r\n\r\nSee the file\r\n--b\r\nContent-Type: text/plain; name=photo.txt\r\nContent-Disposition: attachment; filename=photo.txt\r\n\r\nA photo\r\n--b--\r\n")
	equal(t, "without the file", bare.at("attachments"), float64(0))
	equal(t, "skipped", bare.at("skippedAttachments"), float64(1))
	seen, _ := json.Marshal(mei.want(200, "GET", "/api/servidora/1/records/incident/"+id+"/journal", "").body)
	for text, want := range map[string]bool{"Old text": false, "Still none": true, "photo.txt": true, "page.html": false} {
		if strings.Contains(string(seen), text) != want {
			t.Errorf("%q in the comments: %t", text, !want)
		}
	}

	// A stranger's reply is refused, and gets them no account.
	stranger := postRawEmail(t, ada, 200, "From: stranger@example.com\r\nMessage-ID: <fifth@example.com>\r\nIn-Reply-To: <first@example.com>\r\nSubject: Re\r\n\r\nLet me in")
	equal(t, "a stranger's reply", stranger.at("action"), "rejected_access")
	var accounts int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE email = 'stranger@example.com'").Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	equal(t, "accounts of a stranger", accounts, 0)

	// Two first messages of one new person at the same time.
	var both sync.WaitGroup
	for i := range 4 {
		both.Go(func() {
			postRawEmail(t, ada, 201, fmt.Sprintf("From: new@example.com\r\nMessage-ID: <new-%d@example.com>\r\nSubject: Hi\r\n\r\nHi", i))
		})
	}
	both.Wait()
}
