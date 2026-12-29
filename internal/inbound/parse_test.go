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
