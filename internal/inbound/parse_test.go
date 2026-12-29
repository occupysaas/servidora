package inbound

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseMultipartAndReplyStrip(t *testing.T) {
	t.Parallel()
	b64 := base64.StdEncoding.EncodeToString([]byte("diagnostic log line\n"))
	raw := strings.Join([]string{
		"From: =?UTF-8?Q?Mei_Tanaka?= <MEI@example.com>",
		"To: Support <support@example.com>",
		"Subject: Re: [INC0000007] =?UTF-8?Q?VPN_Gr=C3=B6=C3=9Fe?=",
		"Message-ID: <Reply-123@mail.example.com>",
		"In-Reply-To: <srv-abc@servidora.example.com>",
		"References: <task-001@servidora.example.com> <srv-abc@servidora.example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="mix"`,
		"",
		"--mix",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Still disconnecting every 5 minutes.",
		"",
		"On Mon, Dec 29, 2026 Ada Bello wrote:",
		"> Please try reconnecting.",
		"> [Ref:MSG-0123456789abcdef]",
		"--mix",
		`Content-Type: text/plain; name="vpn.log"`,
		`Content-Disposition: attachment; filename="vpn.log"`,
		"Content-Transfer-Encoding: base64",
		"",
		b64,
		"--mix--",
		"",
	}, "\r\n")

	p, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if p.From != "mei@example.com" || p.FromName != "Mei Tanaka" {
		t.Errorf("From = %q (%q)", p.From, p.FromName)
	}
	if p.Subject != "Re: [INC0000007] VPN Größe" {
		t.Errorf("Subject = %q", p.Subject)
	}
	if p.MessageID != "reply-123@mail.example.com" {
		t.Errorf("MessageID = %q", p.MessageID)
	}
	if len(p.InReplyTo) != 1 || p.InReplyTo[0] != "srv-abc@servidora.example.com" {
		t.Errorf("InReplyTo = %v", p.InReplyTo)
	}
	if len(p.References) != 2 {
		t.Errorf("References = %v", p.References)
	}
	if p.Watermark != "Ref:MSG-0123456789abcdef" {
		t.Errorf("Watermark = %q", p.Watermark)
	}
	if p.ReplyText != "Still disconnecting every 5 minutes." {
		t.Errorf("ReplyText = %q", p.ReplyText)
	}
	if len(p.Attachments) != 1 || p.Attachments[0].FileName != "vpn.log" || string(p.Attachments[0].Data) != "diagnostic log line\n" {
		t.Errorf("Attachments = %+v", p.Attachments)
	}
}

func TestParseHTMLFallbackStripsScripts(t *testing.T) {
	t.Parallel()
	raw := strings.Join([]string{
		"From: mei@example.com",
		"Subject: HTML only",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<html><head><style>body{color:red}</style><script>alert(1)</script></head><body><p>Hello &amp; help!</p><p>Second line</p></body></html>",
	}, "\r\n")

	p, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Text, "alert(1)") || strings.Contains(p.Text, "color:red") {
		t.Errorf("script/style leaked into text: %q", p.Text)
	}
	if !strings.Contains(p.Text, "Hello & help!") || !strings.Contains(p.Text, "Second line") {
		t.Errorf("Text = %q", p.Text)
	}
}

func TestCheckLoopSuppression(t *testing.T) {
	t.Parallel()
	own := []string{"servidora@example.com", "support@example.com"}
	const host = "servidora.example.com"

	cases := []struct {
		name       string
		raw        string
		wantAction string
	}{
		{
			name:       "normal human email allowed",
			raw:        "From: mei@example.com\r\nAuto-Submitted: no\r\nSubject: Laptop broken\r\n\r\nPlease help.",
			wantAction: "",
		},
		{
			name:       "Auto-Submitted auto-replied",
			raw:        "From: mei@example.com\r\nAuto-Submitted: auto-replied\r\nSubject: Out of office\r\n\r\nI am away.",
			wantAction: "ignored_auto",
		},
		{
			name:       "Auto-Submitted auto-generated",
			raw:        "From: mei@example.com\r\nAuto-Submitted: auto-generated\r\nSubject: Notice\r\n\r\nAuto.",
			wantAction: "ignored_auto",
		},
		{
			name:       "Precedence bulk",
			raw:        "From: mei@example.com\r\nPrecedence: bulk\r\nSubject: Newsletter\r\n\r\nNews.",
			wantAction: "ignored_auto",
		},
		{
			name:       "Precedence auto_reply",
			raw:        "From: mei@example.com\r\nPrecedence: auto_reply\r\nSubject: OOO\r\n\r\nAway.",
			wantAction: "ignored_auto",
		},
		{
			name:       "Empty Return-Path bounce",
			raw:        "Return-Path: <>\r\nFrom: mei@example.com\r\nSubject: Undelivered\r\n\r\nBounce.",
			wantAction: "ignored_auto",
		},
		{
			name:       "X-Auto-Response-Suppress",
			raw:        "From: mei@example.com\r\nX-Auto-Response-Suppress: All\r\nSubject: OOF\r\n\r\nAway.",
			wantAction: "ignored_auto",
		},
		{
			name:       "X-Autoreply yes",
			raw:        "From: mei@example.com\r\nX-Autoreply: yes\r\nSubject: OOF\r\n\r\nAway.",
			wantAction: "ignored_auto",
		},
		{
			name:       "X-Failed-Recipients",
			raw:        "From: mei@example.com\r\nX-Failed-Recipients: bob@example.com\r\nSubject: Failed\r\n\r\nFailed.",
			wantAction: "ignored_auto",
		},
		{
			name:       "List-Id mailing list",
			raw:        "From: mei@example.com\r\nList-Id: <team.example.com>\r\nSubject: Digest\r\n\r\nDigest.",
			wantAction: "ignored_auto",
		},
		{
			name:       "multipart/report DSN",
			raw:        "From: mei@example.com\r\nContent-Type: multipart/report; report-type=delivery-status; boundary=b\r\nSubject: DSN\r\n\r\n--b--\r\n",
			wantAction: "ignored_auto",
		},
		{
			name:       "own SMTP address",
			raw:        "From: servidora@example.com\r\nSubject: Loop\r\n\r\nLoop.",
			wantAction: "ignored_loop",
		},
		{
			name:       "own Reply-To address",
			raw:        "From: support@example.com\r\nSubject: Loop\r\n\r\nLoop.",
			wantAction: "ignored_loop",
		},
		{
			name:       "X-Servidora-Origin loop header",
			raw:        "From: mei@example.com\r\nX-Servidora-Origin: servidora.example.com\r\nSubject: Echo\r\n\r\nEcho.",
			wantAction: "ignored_loop",
		},
		{
			name:       "mailer-daemon sender",
			raw:        "From: Mailer-Daemon@mail.example.com\r\nSubject: Undelivered Mail\r\n\r\nBounce.",
			wantAction: "ignored_auto",
		},
		{
			name:       "noreply sender",
			raw:        "From: no-reply@vendor.example.com\r\nSubject: Receipt\r\n\r\nReceipt.",
			wantAction: "ignored_auto",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := Parse([]byte(tc.raw))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			got, _ := CheckLoop(parsed, own, host)
			if got != tc.wantAction {
				t.Errorf("CheckLoop(%s) = %q, want %q", tc.name, got, tc.wantAction)
			}
		})
	}
}

func TestVerifiedSender(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		headers string
		want    bool
	}{
		"nothing":                 {"", false},
		"dmarc":                   {"Authentication-Results: mx.example.com; spf=fail; dmarc=pass (p=none) header.from=example.com\r\n", true},
		"version and case":        {"Authentication-Results: MX.example.com 1; DMARC=Pass header.from=Example.com\r\n", true},
		"spaces around signs":     {"Authentication-Results: mx.example.com; dmarc = pass header.from = example.com\r\n", true},
		"own signature":           {"Authentication-Results: mx.example.com; dkim=fail header.d=x.org; dkim=pass header.d=example.com\r\n", true},
		"signature of another":    {"Authentication-Results: mx.example.com; dkim=pass header.d=evil.example\r\n", false},
		"dmarc decides":           {"Authentication-Results: mx.example.com; dkim=pass header.d=example.com; dmarc=fail header.from=example.com\r\n", false},
		"dmarc of another domain": {"Authentication-Results: mx.example.com; dmarc=pass header.from=evil.example\r\n", false},
		"another server":          {"Authentication-Results: mx.evil.example; dmarc=pass header.from=example.com\r\n", false},
		"forged below":            {"Authentication-Results: mx.example.com; dmarc=fail header.from=example.com\r\nAuthentication-Results: mx.example.com; dmarc=pass header.from=example.com\r\n", false},
		"in quotes":               {`Authentication-Results: mx.example.com; spf=pass smtp.mailfrom="a; dmarc=pass header.from=example.com"` + "\r\n", false},
		"in a comment":            {"Authentication-Results: mx.example.com; spf=pass (a; dmarc=pass header.from=example.com)\r\n", false},
		"open comment":            {"Authentication-Results: mx.example.com; dmarc=pass header.from=example.com (\r\n", false},
		"only spf":                {"Authentication-Results: mx.example.com; spf=pass smtp.mailfrom=example.com\r\n", false},
	} {
		msg, err := Parse([]byte(tc.headers + "From: Ada <ada@example.com>\r\n\r\nHi"))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := verified(msg, "mx.example.com"); got != tc.want {
			t.Errorf("%s: verified = %t", name, got)
		}
		if verified(msg, "") {
			t.Errorf("%s: verified without a server", name)
		}
	}
}

func TestOneSenderOnly(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"From: ada@example.com, eve@evil.example\r\n":                   "",
		"From: ada@example.com\r\nFrom: eve@evil.example\r\n":           "",
		"From: =?utf-8?q?ada=40example.com=2C?= <eve@evil.example>\r\n": "eve@evil.example",
		"From: Ada <ADA@example.com>\r\n":                               "ada@example.com",
	} {
		msg, err := Parse([]byte(raw + "\r\nHi"))
		if err != nil {
			t.Fatal(err)
		}
		if msg.From != want {
			t.Errorf("%q is from %q, want %q", raw, msg.From, want)
		}
	}
}

func TestStripQuotedReply(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		"On Monday Ada wrote:\n> Hello\n> there":                                                       "",
		"On Mon, 28 Dec 2026 at 10:00, Ada Bello\n<ada@example.com> wrote:\n> Hello":                   "",
		"Yes.\n\nOn Monday Ada wrote:\n\nHello there":                                                  "Yes.",
		"On Monday Ada wrote:\n> Works?\n\nYes, it does.":                                              "Yes, it does.",
		"Here are the details\nFrom: floor 3\nTo: floor 5\nRestart it":                                 "Here are the details\nFrom: floor 3\nTo: floor 5\nRestart it",
		"Done.\n________________________________\nFrom: Ada\nSent: Monday\nTo: Mei\nSubject: X\n\nOld": "Done.",
		"Fertig.\n\nVon: Ada\nGesendet: Montag\nAn: Mei\nBetreff: X\n\nAlt":                            "Fertig.",
		"A\n_____\nB":              "A\n_____\nB",
		"Thanks\n--\nMei\nFloor 3": "Thanks",
	} {
		if got := stripQuotedReply(body); got != want {
			t.Errorf("%q leaves %q, want %q", body, got, want)
		}
	}
}

func TestPartsOfAMessage(t *testing.T) {
	t.Parallel()
	part := func(kind, text string) string {
		return "--b\r\nContent-Type: " + kind + "\r\n\r\n" + text + "\r\n"
	}
	for name, tc := range map[string]struct{ raw, want string }{
		"alternatives":      {"multipart/alternative; boundary=b\r\n\r\n" + part("text/html", "<b>Hi</b>") + part("text/plain", "Hi, plain") + "--b--", "Hi, plain"},
		"one after another": {"multipart/mixed; boundary=b\r\n\r\n" + part("text/plain", "Intro") + part("text/html", "<p>Details</p>") + "--b--", "Intro\n\nDetails"},
		"answer below":      {"text/html\r\n\r\n<p>On Tuesday Alice wrote:</p><blockquote><p>Is it fixed?</p><p>Is it?</p></blockquote><p>No, it still fails.</p>", "No, it still fails."},
		"answer above":      {"text/html\r\n\r\n<div>No.</div><div class=q>On Tuesday Alice wrote:<br><blockquote>Is it<br>fixed?</blockquote></div>", "No."},
	} {
		msg, err := Parse([]byte("From: a@example.com\r\nContent-Type: " + tc.raw))
		if err != nil || msg.ReplyText != tc.want {
			t.Errorf("%s: %q, %v, want %q", name, msg.ReplyText, err, tc.want)
		}
	}
}

func TestMessageLimits(t *testing.T) {
	t.Parallel()
	// A file with text isn't the message, even if it isn't marked as attached.
	msg, err := Parse([]byte("From: a@example.com\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html\r\n\r\n<p>The message</p>\r\n" +
		"--b\r\nContent-Type: text/plain; name=diagnostics.txt\r\n\r\nThe file\r\n--b--\r\n"))
	if err != nil || msg.Text != "The message" || len(msg.Attachments) != 1 {
		t.Errorf("text %q, %d files, %v", msg.Text, len(msg.Attachments), err)
	}
	msg, err = Parse([]byte("From: a@example.com\r\nMessage-ID: <" + strings.Repeat("x", 5000) + "@example.com>\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		strings.Repeat("--b\r\nContent-Type: text/plain\r\n\r\nPart\r\n", 500) + "--b--\r\n"))
	if err != nil || strings.Count(msg.Text, "Part") != maxMIMEParts-1 || len(msg.MessageID) > maxMsgIDBytes {
		t.Errorf("%d parts, an ID of %d bytes, %v", strings.Count(msg.Text, "Part"), len(msg.MessageID), err)
	}
	// Hebrew in an old encoding.
	msg, err = Parse([]byte("From: a@example.com\r\nContent-Type: text/plain; charset=windows-1255\r\n\r\n\xf9\xec\xe5\xed"))
	if err != nil || msg.Text != "שלום" {
		t.Errorf("text %q, %v", msg.Text, err)
	}
}
