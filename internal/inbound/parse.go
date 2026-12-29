// Package inbound parses incoming emails, suppresses automatic mail loops,
// creates incidents or adds public comments to existing tickets, and queues
// template-rendered outbound notifications.
package inbound

import (
	"bytes"
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/occupysaas/servidora/internal/journal"
	"golang.org/x/text/encoding/charmap"
)

const (
	// MaxRawEmailBytes caps the total size of one raw RFC 5322 message (25 MiB).
	MaxRawEmailBytes = 25 << 20
	maxMIMEParsing   = 10 // maximum multipart nesting depth
	maxMIMEParts     = 50
	maxAttachments   = 10
)

// AttachmentPart is one candidate file extracted from an incoming MIME email
// prior to S5 safety validation.
type AttachmentPart struct {
	FileName string
	Data     []byte
}

// Parsed holds the normalized headers, body, reply text, and attachments of an
// incoming RFC 5322 email.
type Parsed struct {
	From               string
	FromName           string
	To                 string
	ReturnPath         string
	Subject            string
	MessageID          string
	InReplyTo          []string
	References         []string
	Watermark          string
	Text               string
	ReplyText          string
	ContentType        string
	Headers            netmail.Header
	Attachments        []AttachmentPart
	SkippedAttachments int
}

var (
	wordDecoder = mime.WordDecoder{
		CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
			switch strings.ToLower(strings.TrimSpace(charset)) {
			case "utf-8", "utf8", "us-ascii", "ascii":
				return input, nil
			case "iso-8859-1", "latin1", "latin-1":
				return charmap.ISO8859_1.NewDecoder().Reader(input), nil
			case "windows-1252", "cp1252":
				return charmap.Windows1252.NewDecoder().Reader(input), nil
			default:
				return input, nil
			}
		},
	}
	msgIDPattern     = regexp.MustCompile(`<([^<>\s]+)>`)
	watermarkPattern = regexp.MustCompile(`Ref:MSG-[0-9a-fA-F]{16}`)
	scriptStyleRe    = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	blockBreakRe     = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|blockquote)[^>]*>`)
	htmlTagRe        = regexp.MustCompile(`<[^>]+>`)
	quoteHeaderRe    = regexp.MustCompile(`(?i)^(on .+ wrote:|am .+ schrieb .+:?|le .+ a écrit\s*:?|em .+ escreveu\s*:?|----+ ?original message ?----+|_{5,}|from:\s+.+|sent:\s+.+)`)
)

// Parse decodes a raw RFC 5322 email message into normalized fields.
func Parse(raw []byte) (*Parsed, error) {
	if len(raw) == 0 {
		return nil, errors.New("email message is empty")
	}
	if len(raw) > MaxRawEmailBytes {
		return nil, errors.New("email message exceeds maximum allowed size")
	}
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("could not parse email headers")
	}
	p := &Parsed{
		Headers:     msg.Header,
		ReturnPath:  strings.TrimSpace(msg.Header.Get("Return-Path")),
		ContentType: strings.TrimSpace(msg.Header.Get("Content-Type")),
	}
	if fromRaw := strings.TrimSpace(msg.Header.Get("From")); fromRaw != "" {
		decoded, _ := decodeHeader(fromRaw)
		if addr, err := netmail.ParseAddress(decoded); err == nil {
			p.From = strings.ToLower(strings.TrimSpace(addr.Address))
			p.FromName = strings.TrimSpace(addr.Name)
		} else if list, err := netmail.ParseAddressList(decoded); err == nil && len(list) > 0 {
			p.From = strings.ToLower(strings.TrimSpace(list[0].Address))
			p.FromName = strings.TrimSpace(list[0].Name)
		}
	}
	if toRaw := strings.TrimSpace(msg.Header.Get("To")); toRaw != "" {
		decoded, _ := decodeHeader(toRaw)
		if list, err := netmail.ParseAddressList(decoded); err == nil && len(list) > 0 {
			p.To = strings.ToLower(strings.TrimSpace(list[0].Address))
		}
	}
	p.Subject = sanitizeLine(mustDecodeHeader(msg.Header.Get("Subject")))
	p.MessageID = normalizeMsgID(msg.Header.Get("Message-ID"))
	p.InReplyTo = extractMsgIDs(msg.Header.Get("In-Reply-To"))
	p.References = extractMsgIDs(msg.Header.Get("References"))

	var plainParts []string
	var htmlParts []string
	seenParts := 0

	var walk func(ct, cte, disp string, r io.Reader, depth int) error
	walk = func(ct, cte, disp string, r io.Reader, depth int) error {
		if depth > maxMIMEParsing || seenParts >= maxMIMEParts {
			return nil
		}
		seenParts++
		if ct == "" {
			ct = "text/plain"
		}
		mediaType, params, err := mime.ParseMediaType(ct)
		if err != nil {
			mediaType = "text/plain"
			params = map[string]string{}
		}
		mediaType = strings.ToLower(mediaType)

		if strings.HasPrefix(mediaType, "multipart/") {
			boundary := params["boundary"]
			if boundary == "" {
				return nil
			}
			mr := multipart.NewReader(r, boundary)
			for {
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return nil
				}
				err = walk(
					part.Header.Get("Content-Type"),
					part.Header.Get("Content-Transfer-Encoding"),
					part.Header.Get("Content-Disposition"),
					part,
					depth+1,
				)
				_ = part.Close()
				if err != nil {
					return err
				}
			}
			return nil
		}

		decodedReader := decodeTransfer(cte, r)
		dispType, dispParams, _ := mime.ParseMediaType(disp)
		dispType = strings.ToLower(strings.TrimSpace(dispType))
		fileName := strings.TrimSpace(mustDecodeHeader(dispParams["filename"]))
		if fileName == "" {
			fileName = strings.TrimSpace(mustDecodeHeader(params["name"]))
		}

		isAttachment := dispType == "attachment" || (fileName != "" && mediaType != "text/plain" && mediaType != "text/html")
		if isAttachment {
			if fileName == "" {
				p.SkippedAttachments++
				return nil
			}
			if len(p.Attachments) >= maxAttachments {
				p.SkippedAttachments++
				return nil
			}
			data, err := io.ReadAll(io.LimitReader(decodedReader, journal.MaxFileBytes+1))
			if err != nil || len(data) == 0 || int64(len(data)) > journal.MaxFileBytes {
				p.SkippedAttachments++
				return nil
			}
			p.Attachments = append(p.Attachments, AttachmentPart{FileName: fileName, Data: data})
			return nil
		}

		if mediaType == "text/plain" || mediaType == "text/html" {
			charset := params["charset"]
			if charset != "" {
				decodedReader = decodeCharset(charset, decodedReader)
			}
			rawBody, err := io.ReadAll(io.LimitReader(decodedReader, 2<<20))
			if err != nil {
				return nil
			}
			text := sanitizeText(string(rawBody))
			if mediaType == "text/plain" {
				if text != "" {
					plainParts = append(plainParts, text)
				}
			} else if text != "" {
				htmlParts = append(htmlParts, htmlToText(text))
			}
		}
		return nil
	}

	if err := walk(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Transfer-Encoding"),
		msg.Header.Get("Content-Disposition"),
		msg.Body,
		0,
	); err != nil {
		return nil, err
	}

	if len(plainParts) > 0 {
		p.Text = strings.TrimSpace(strings.Join(plainParts, "\n\n"))
	} else if len(htmlParts) > 0 {
		p.Text = strings.TrimSpace(strings.Join(htmlParts, "\n\n"))
	}
	p.ReplyText = stripQuotedReply(p.Text)
	p.Watermark = findWatermark(msg.Header.Get("X-Servidora-Watermark"), p.Subject, p.Text)
	return p, nil
}

func decodeHeader(raw string) (string, error) {
	decoded, err := wordDecoder.DecodeHeader(raw)
	if err != nil {
		return raw, err
	}
	return decoded, nil
}

func mustDecodeHeader(raw string) string {
	decoded, _ := decodeHeader(raw)
	return decoded
}

func decodeTransfer(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	default:
		return r
	}
}

func decodeCharset(charset string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "latin1", "latin-1":
		return charmap.ISO8859_1.NewDecoder().Reader(r)
	case "windows-1252", "cp1252":
		return charmap.Windows1252.NewDecoder().Reader(r)
	default:
		return r
	}
}

func normalizeMsgID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m := msgIDPattern.FindStringSubmatch(raw); len(m) == 2 {
		return strings.ToLower(strings.TrimSpace(m[1]))
	}
	raw = strings.Trim(raw, "<>")
	if strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	return strings.ToLower(raw)
}

func extractMsgIDs(raw string) []string {
	matches := msgIDPattern.FindAllStringSubmatch(raw, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		id := strings.ToLower(strings.TrimSpace(m[1]))
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 && strings.TrimSpace(raw) != "" {
		for _, tok := range strings.Fields(raw) {
			if id := normalizeMsgID(tok); id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

func findWatermark(headerVal, subject, body string) string {
	for _, s := range []string{headerVal, subject, body} {
		if m := watermarkPattern.FindString(s); m != "" {
			return m
		}
	}
	return ""
}

func htmlToText(s string) string {
	s = scriptStyleRe.ReplaceAllString(s, "")
	s = blockBreakRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return sanitizeText(s)
}

func sanitizeLine(s string) string {
	s = sanitizeText(s)
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func sanitizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blanks := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == "" {
			blanks++
			if blanks <= 2 {
				out = append(out, "")
			}
			continue
		}
		blanks = 0
		out = append(out, trimmed)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// stripQuotedReply removes common email reply quote chains and signature blocks
// so ticket comments contain only the sender's new message.
func stripQuotedReply(body string) string {
	if body == "" {
		return ""
	}
	lines := strings.Split(body, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "--" || line == "-- " {
			break
		}
		if quoteHeaderRe.MatchString(trimmed) {
			break
		}
		if strings.HasPrefix(trimmed, ">") {
			continue
		}
		if watermarkPattern.MatchString(trimmed) && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			continue
		}
		kept = append(kept, line)
	}
	res := strings.TrimSpace(strings.Join(kept, "\n"))
	if res == "" {
		return strings.TrimSpace(body)
	}
	return res
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
