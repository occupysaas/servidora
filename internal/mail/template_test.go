package mail

import (
	"errors"
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/mail/mailtest"
)

func TestRenderTemplateAndSubject(t *testing.T) {
	t.Parallel()
	vals := map[string]string{
		"number":            "INC0000042",
		"short_description": "Printer offline\r\nBcc: eve@example.com",
		"actor":             "Ada Bello",
	}
	gotBody := RenderTemplate("Hello {actor}, ticket {number} ({unknown}) is ready.", vals)
	wantBody := "Hello Ada Bello, ticket INC0000042 ({unknown}) is ready."
	if gotBody != wantBody {
		t.Errorf("RenderTemplate = %q, want %q", gotBody, wantBody)
	}
	gotSubj := RenderSubject("[{number}] {short_description}", vals)
	if strings.ContainsAny(gotSubj, "\r\n") {
		t.Errorf("RenderSubject left line break: %q", gotSubj)
	}
	if !strings.HasPrefix(gotSubj, "[INC0000042] Printer offline") {
		t.Errorf("RenderSubject = %q", gotSubj)
	}
}

func TestCustomTemplateBodyAndHeaders(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	s := sender(t, server.Addr)
	err := s.Send(t.Context(), Message{
		To:        "mei@example.com",
		Subject:   "[INC0000001] VPN down",
		BodyText:  "Line one <script>alert(1)</script>\nLine two",
		Quote:     "Please check logs",
		ReplyTo:   "support@example.com",
		Watermark: "Ref:MSG-0123456789abcdef",
		Link:      "https://servidora.example.com/records/incident?open=incident/abc",
		Button:    Phrase{Key: "email.open"},
		ID:        "out-1",
		Thread:    "task-abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := server.Messages()
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1", len(got))
	}
	header, text, page := mailtest.Read(t, got[0].Data)
	if header.Get("Reply-To") != "<support@example.com>" {
		t.Errorf("Reply-To = %q", header.Get("Reply-To"))
	}
	if header.Get("X-Servidora-Origin") != "servidora.example.com" {
		t.Errorf("X-Servidora-Origin = %q", header.Get("X-Servidora-Origin"))
	}
	if header.Get("X-Servidora-Watermark") != "Ref:MSG-0123456789abcdef" {
		t.Errorf("X-Servidora-Watermark = %q", header.Get("X-Servidora-Watermark"))
	}
	if header.Get("Auto-Submitted") != "auto-generated" {
		t.Errorf("Auto-Submitted = %q", header.Get("Auto-Submitted"))
	}
	if !strings.Contains(text, "[Ref:MSG-0123456789abcdef]") {
		t.Errorf("text missing watermark: %q", text)
	}
	if strings.Contains(page, "<script>") {
		t.Errorf("HTML did not escape script tag: %q", page)
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(page, "[Ref:MSG-0123456789abcdef]") {
		t.Errorf("page = %q", page)
	}
}

func TestHeaderInjectionAndSSRFLinkGuards(t *testing.T) {
	t.Parallel()
	server := mailtest.New(t)
	s := sender(t, server.Addr)
	cases := []struct {
		name string
		msg  Message
	}{
		{"CRLF in To", Message{To: "mei@example.com\r\nBcc: eve@example.com", Text: Phrase{Key: "email.test"}}},
		{"CRLF in ReplyTo", Message{To: "mei@example.com", ReplyTo: "support@example.com\nBcc: eve@example.com", Text: Phrase{Key: "email.test"}}},
		{"CRLF in Watermark", Message{To: "mei@example.com", Watermark: "Ref:MSG-1234\r\nX-Evil: 1", Text: Phrase{Key: "email.test"}}},
		{"CRLF in ID", Message{To: "mei@example.com", ID: "bad\r\nid", Text: Phrase{Key: "email.test"}}},
		{"CRLF in Thread", Message{To: "mei@example.com", Thread: "bad\nthread", Text: Phrase{Key: "email.test"}}},
		{"javascript link", Message{To: "mei@example.com", Link: "javascript:alert(1)", Text: Phrase{Key: "email.test"}}},
		{"external host link", Message{To: "mei@example.com", Link: "https://evil.example.org/phish", Text: Phrase{Key: "email.test"}}},
		{"metadata IP link", Message{To: "mei@example.com", Link: "http://169.254.169.254/latest/meta-data/", Text: Phrase{Key: "email.test"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := s.Send(t.Context(), tc.msg)
			if !errors.Is(err, ErrRefused) {
				t.Errorf("Send(%s) = %v, want ErrRefused", tc.name, err)
			}
		})
	}
	if len(server.Messages()) != 0 {
		t.Errorf("sent %d messages on rejected inputs, want 0", len(server.Messages()))
	}
}

func TestRenderTemplateHasALimit(t *testing.T) {
	t.Parallel()
	got := RenderTemplate(strings.Repeat("{comment}", 2000), map[string]string{"comment": strings.Repeat("é", 50_000)})
	if len(got) > maxRendered+4 || !strings.HasSuffix(got, "é…") {
		t.Errorf("%d bytes", len(got))
	}
}
