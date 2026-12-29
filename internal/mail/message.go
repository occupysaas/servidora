package mail

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"html"
	"html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Message is one email to one person.
type Message struct {
	To string
	// Language is what the reader chose, such as fr. English if it's unknown.
	Language string
	// Subject is shown as it is. Without one the subject is Text.
	Subject string
	Text    Phrase
	// BodyText overrides Text when a customizable template body is rendered.
	BodyText string
	// Quote is what someone wrote, such as a comment, with its line breaks. It
	// comes under Text.
	Quote string
	// Title is a line that people wrote, such as a record's short description.
	Title string
	// Link is where the button leads. Must be http or https on this site's host.
	Link   string
	Button Phrase
	Note   Phrase
	// ReplyTo is an optional Reply-To mailbox address.
	ReplyTo string
	// Watermark is an optional thread tracking token (e.g. Ref:MSG-...) added
	// to a header and a quiet footer so replies match the record reliably.
	Watermark string
	// ID is the same if this message is sent again. Messages with the same
	// Thread are shown together.
	ID, Thread string
	// References lists additional Message-ID local parts or full <id@host> values
	// for threading replies.
	References []string
}

var page = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="{{.Language}}" dir="{{.Direction}}">
<head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>{{.Subject}}</title></head>
<body style="margin:24px;max-width:560px;font-family:sans-serif;font-size:16px;line-height:1.5">
<p>{{.Text}}</p>
{{- with .Quote}}
{{.}}
{{- end}}
{{- with .Title}}
<p style="font-size:18px;font-weight:bold"><bdi>{{.}}</bdi></p>
{{- end}}
{{- with .Link}}
<p><a href="{{.}}" style="display:inline-block;padding:12px 20px;background:#a50e13;color:#ffffff;font-weight:bold;text-decoration:none">{{$.Button}}</a></p>
{{- end}}
{{- with .Note}}
<p style="font-size:14px">{{.}}</p>
{{- end}}
{{- with .Watermark}}
<p style="font-size:12px;color:#595959">[{{.}}]</p>
{{- end}}
</body>
</html>
`))

// validateAddress checks that raw is a single bare email address with no
// control characters or CR/LF header-injection characters.
func validateAddress(raw string) (string, error) {
	if hasHeaderBreak(raw) {
		return "", errors.New("email address contains control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("email address is empty")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address == "" || hasHeaderBreak(addr.Address) {
		return "", errors.New("email address is not valid")
	}
	return addr.Address, nil
}

// validateHeaderToken rejects control characters, CR/LF, whitespace, and angle
// brackets in structured header tokens such as Message-ID local parts and
// watermarks.
func validateHeaderToken(raw, name string) (string, error) {
	if hasHeaderBreak(raw) || strings.ContainsAny(raw, " \t<>") {
		return "", fmt.Errorf("%s contains invalid characters", name)
	}
	return raw, nil
}

// validateLink verifies that an outbound button link is a safe http/https URL
// pointing strictly to this site's host (preventing javascript:/data: injection
// and external link/SSRF abuse).
func validateLink(raw, host string) error {
	if raw == "" {
		return nil
	}
	if hasHeaderBreak(raw) {
		return errors.New("link contains control characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("link must be an http or https URL")
	}
	if host != "" && !strings.EqualFold(u.Hostname(), host) {
		return errors.New("link host does not match this site")
	}
	return nil
}

func hasHeaderBreak(s string) bool {
	for _, r := range s {
		if r == '\r' || r == '\n' || r == 0 || unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return true
		}
	}
	return false
}

func formatMsgID(token, host string) (string, error) {
	token = strings.TrimSpace(token)
	if strings.HasPrefix(token, "<") && strings.HasSuffix(token, ">") {
		inner := token[1 : len(token)-1]
		if hasHeaderBreak(inner) || strings.ContainsAny(inner, " \t<>") || !strings.Contains(inner, "@") {
			return "", errors.New("message ID is not valid")
		}
		return "<" + inner + ">", nil
	}
	if _, err := validateHeaderToken(token, "message ID"); err != nil {
		return "", err
	}
	if strings.Contains(token, "@") {
		return "<" + token + ">", nil
	}
	return "<" + token + "@" + host + ">", nil
}

// build returns the message as it is sent, except for the dots that SMTP adds.
func (s *Sender) build(m Message, now time.Time) ([]byte, error) {
	if !Known(m.Language) {
		m.Language = fallback
	}
	toAddr, err := validateAddress(m.To)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	var replyTo string
	if m.ReplyTo != "" {
		replyTo, err = validateAddress(m.ReplyTo)
		if err != nil {
			return nil, fmt.Errorf("%w: reply-to: %w", ErrRefused, err)
		}
	}
	if err := validateLink(m.Link, s.host); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	if m.Watermark != "" {
		if _, err := validateHeaderToken(m.Watermark, "watermark"); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRefused, err)
		}
	}

	plainIntro := m.BodyText
	if plainIntro == "" {
		plainIntro = m.Text.text(m.Language)
	} else {
		plainIntro = strings.ReplaceAll(plainIntro, "\r\n", "\n")
	}
	subject := clean(m.Subject)
	if subject == "" {
		subject = clean(plainIntro)
	}
	id := m.ID
	if id == "" {
		id = rand.Text()
	}
	msgID, err := formatMsgID(id, s.host)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}

	var inReplyTo string
	var refs []string
	if m.Thread != "" {
		tid, err := formatMsgID(m.Thread, s.host)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRefused, err)
		}
		inReplyTo = tid
		refs = append(refs, tid)
	}
	for _, r := range m.References {
		if r == "" {
			continue
		}
		rid, err := formatMsgID(r, s.host)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRefused, err)
		}
		if rid != inReplyTo {
			refs = append(refs, rid)
		}
	}

	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	part := func(kind string, write func(*quotedprintable.Writer) error) error {
		w, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type": {kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return err
		}
		q := quotedprintable.NewWriter(w)
		if err := write(q); err != nil {
			return err
		}
		return q.Close()
	}
	err = part("text/plain", func(w *quotedprintable.Writer) error {
		blocks := []string{plainIntro}
		if m.Quote != "" {
			blocks = append(blocks, quote(m.Quote, "> "))
		}
		if m.Title != "" {
			blocks = append(blocks, clean(m.Title))
		}
		if m.Link != "" {
			btn := m.Button.text(m.Language)
			if btn == "" {
				btn = Translate(m.Language, "email.open")
			}
			blocks = append(blocks, btn+"\n"+m.Link)
		}
		if m.Note.Key != "" {
			blocks = append(blocks, m.Note.text(m.Language))
		}
		if m.Watermark != "" {
			blocks = append(blocks, "["+m.Watermark+"]")
		}
		_, err := w.Write([]byte(strings.Join(blocks, "\n\n") + "\n"))
		return err
	})
	if err == nil {
		err = part("text/html", func(w *quotedprintable.Writer) error {
			var htmlIntro template.HTML
			if m.BodyText != "" {
				htmlIntro = template.HTML(strings.ReplaceAll(html.EscapeString(plainIntro), "\n", "<br>"))
			} else {
				htmlIntro = template.HTML(m.Text.html(m.Language))
			}
			btn := m.Button.text(m.Language)
			if m.Link != "" && btn == "" {
				btn = Translate(m.Language, "email.open")
			}
			view := map[string]any{
				"Language": m.Language, "Direction": direction(m.Language), "Subject": subject,
				"Text": htmlIntro, "Quote": quoteHTML(m.Quote), "Title": clean(m.Title),
				"Link": m.Link, "Button": btn, "Watermark": m.Watermark,
			}
			if m.Note.Key != "" {
				view["Note"] = template.HTML(m.Note.html(m.Language))
			}
			return page.Execute(w, view)
		})
	}
	if err == nil {
		err = parts.Close()
	}
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	header := func(name, value string) { out.WriteString(name + ": " + value + "\r\n") }
	header("From", s.from.String())
	if replyTo != "" {
		header("Reply-To", (&mail.Address{Address: replyTo}).String())
	}
	header("To", (&mail.Address{Address: toAddr}).String())
	// Go puts a space between the pieces of a long subject. Lines must stay short.
	header("Subject", strings.ReplaceAll(mime.BEncoding.Encode("utf-8", subject), "?= =?", "?=\r\n =?"))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", msgID)
	if inReplyTo != "" {
		header("In-Reply-To", inReplyTo)
		header("References", strings.Join(refs, " "))
	}
	header("Auto-Submitted", "auto-generated")
	header("X-Servidora-Origin", s.host)
	if m.Watermark != "" {
		header("X-Servidora-Watermark", m.Watermark)
	}
	header("MIME-Version", "1.0")
	header("Content-Type", `multipart/alternative; boundary="`+parts.Boundary()+`"`)
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}
