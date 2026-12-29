// Package inbound parses incoming emails, suppresses automatic mail loops,
// creates incidents or adds public comments to existing tickets, and queues
// template-rendered outbound notifications.
package inbound

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"golang.org/x/text/encoding/htmlindex"
)

const (
	// MaxRawEmailBytes caps the total size of one raw RFC 5322 message (25 MiB).
	MaxRawEmailBytes = 25 << 20
	maxMIMEParsing   = 10 // maximum multipart nesting depth
	maxMIMEParts     = 50
	maxAttachments   = 10
	maxMsgIDBytes    = 500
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
			return decodeCharset(charset, input), nil
		},
	}
	msgIDPattern     = regexp.MustCompile(`<([^<>\s]+)>`)
	watermarkPattern = regexp.MustCompile(`Ref:MSG-[0-9a-fA-F]{16}`)
	scriptStyleRe    = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	blockBreakRe     = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6])[^>]*>`)
	htmlTagRe        = regexp.MustCompile(`<[^>]+>`)
	wroteRe          = regexp.MustCompile(`(?i)^(on .+ wrote\s*:|am .+ schrieb .+:|le .+ a écrit\s*:|em .+ escreveu\s*:|.+ כתב(?:/ה|ה)?\s*:)$`)
	wroteStartRe     = regexp.MustCompile(`(?i)^(on|am|le|em) .*\d`)
	originalRe       = regexp.MustCompile(`(?i)^-{4,} ?original message ?-{4,}$`)
	lineRe           = regexp.MustCompile(`^_{5,}$`)
	fromLineRe       = regexp.MustCompile(`(?i)^\*?(from|von|de|מאת)\s*:\*?\s*\S`)
	dateLineRe       = regexp.MustCompile(`(?i)^\*?(sent|date|gesendet|datum|envoyé|enviad[ao]( em)?|data|נשלח)\s*:\*?\s*\S`)
	aboutLineRe      = regexp.MustCompile(`(?i)^\*?(to|subject|an|betreff|à|objet|para|assunto|אל|נושא)\s*:\*?\s*\S`)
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
	// One sender only: the check of the domain is about one. Names are decoded
	// after the address is taken apart, so that they can't become part of it.
	if from := msg.Header["From"]; len(from) == 1 {
		addresses := netmail.AddressParser{WordDecoder: &wordDecoder}
		if list, err := addresses.ParseList(from[0]); err == nil && len(list) == 1 {
			p.From = strings.ToLower(strings.TrimSpace(list[0].Address))
			p.FromName = sanitizeLine(list[0].Name)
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

	seenParts := 0

	// walk returns the text of a part, and whether it was plain.
	var walk func(ct, cte, disp string, r io.Reader, depth int) (string, bool)
	walk = func(ct, cte, disp string, r io.Reader, depth int) (string, bool) {
		if depth > maxMIMEParsing {
			p.SkippedAttachments++
			return "", true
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
				return "", true
			}
			mr := multipart.NewReader(r, boundary)
			var texts []string
			allPlain := true
			add := func(text string, plain bool) {
				if text == "" {
					return
				}
				// The same text in several forms: plain is best.
				if mediaType == "multipart/alternative" && len(texts) > 0 {
					if plain && !allPlain {
						texts, allPlain = []string{text}, true
					}
					return
				}
				texts, allPlain = append(texts, text), allPlain && plain
			}
			done := func() (string, bool) { return strings.Join(texts, "\n\n"), allPlain }
			for {
				if seenParts >= maxMIMEParts {
					p.SkippedAttachments++
					return done()
				}
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return done()
				}
				add(walk(
					part.Header.Get("Content-Type"),
					part.Header.Get("Content-Transfer-Encoding"),
					part.Header.Get("Content-Disposition"),
					part,
					depth+1,
				))
				_ = part.Close()
			}
			return done()
		}

		decodedReader := decodeTransfer(cte, r)
		dispType, dispParams, _ := mime.ParseMediaType(disp)
		dispType = strings.ToLower(strings.TrimSpace(dispType))
		fileName := strings.TrimSpace(mustDecodeHeader(dispParams["filename"]))
		if fileName == "" {
			fileName = strings.TrimSpace(mustDecodeHeader(params["name"]))
		}

		isAttachment := dispType == "attachment" || fileName != ""
		if isAttachment {
			if fileName == "" {
				p.SkippedAttachments++
				return "", true
			}
			if len(p.Attachments) >= maxAttachments {
				p.SkippedAttachments++
				return "", true
			}
			data, err := io.ReadAll(io.LimitReader(decodedReader, journal.MaxFileBytes+1))
			if err != nil || len(data) == 0 || int64(len(data)) > journal.MaxFileBytes {
				p.SkippedAttachments++
				return "", true
			}
			p.Attachments = append(p.Attachments, AttachmentPart{FileName: fileName, Data: data})
			return "", true
		}

		if mediaType == "text/plain" || mediaType == "text/html" {
			charset := params["charset"]
			if charset != "" {
				decodedReader = decodeCharset(charset, decodedReader)
			}
			rawBody, err := io.ReadAll(io.LimitReader(decodedReader, 2<<20))
			if err != nil {
				return "", true
			}
			text := sanitizeText(string(rawBody))
			if mediaType == "text/html" {
				return htmlToText(text), false
			}
			return text, true
		}
		return "", true
	}

	text, _ := walk(
		msg.Header.Get("Content-Type"),
		msg.Header.Get("Content-Transfer-Encoding"),
		msg.Header.Get("Content-Disposition"),
		msg.Body,
		0,
	)
	p.Text = strings.TrimSpace(text)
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
	known, err := htmlindex.Get(strings.TrimSpace(charset))
	if err != nil {
		return r
	}
	return known.NewDecoder().Reader(r)
}

func normalizeMsgID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m := msgIDPattern.FindStringSubmatch(raw); len(m) == 2 {
		return shortMsgID(strings.ToLower(strings.TrimSpace(m[1])))
	}
	raw = strings.Trim(raw, "<>")
	if strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	return shortMsgID(strings.ToLower(raw))
}

// shortMsgID keeps an ID that is too long for the index recognizable.
func shortMsgID(id string) string {
	id = strings.ToValidUTF8(strings.ReplaceAll(id, "\x00", ""), "")
	if len(id) <= maxMsgIDBytes {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func extractMsgIDs(raw string) []string {
	matches := msgIDPattern.FindAllStringSubmatch(raw, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		id := shortMsgID(strings.ToLower(strings.TrimSpace(m[1])))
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

// htmlToText leaves the text, with quotes as in a plain message.
func htmlToText(s string) string {
	s = scriptStyleRe.ReplaceAllString(s, "")
	var out strings.Builder
	depth, end := 0, 0
	write := func(text string) {
		text = html.UnescapeString(text)
		if depth > 0 {
			text = strings.ReplaceAll(text, "\n", "\n> ")
		}
		out.WriteString(text)
	}
	for _, at := range htmlTagRe.FindAllStringIndex(s, -1) {
		write(s[end:at[0]])
		end = at[1]
		tag := strings.ToLower(s[at[0]:at[1]])
		switch {
		case strings.HasPrefix(tag, "<blockquote"):
			depth++
			write("\n")
		case strings.HasPrefix(tag, "</blockquote"):
			depth = max(0, depth-1)
			write("\n")
		case blockBreakRe.MatchString(tag):
			write("\n")
		}
	}
	write(s[end:])
	return sanitizeText(out.String())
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

// stripQuotedReply leaves only what the sender wrote: no quoted messages and no
// signature. If there is nothing else, it returns nothing.
func stripQuotedReply(body string) string {
	lines := strings.Split(body, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	// next is the first line with text from i on.
	next := func(i int) string {
		for ; i < len(lines); i++ {
			if lines[i] != "" {
				return lines[i]
			}
		}
		return ""
	}
	kept := make([]string, 0, len(lines))
scan:
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		wrote := wroteRe.MatchString(line)
		if !wrote && wroteStartRe.MatchString(line) && i+1 < len(lines) && wroteRe.MatchString(line+" "+lines[i+1]) {
			wrote = true // broken into two lines
			i++
		}
		switch {
		case line == "--", originalRe.MatchString(line), quotedHead(lines[i:]):
			break scan
		case lineRe.MatchString(line) && quotedHead(lines[i+1:]):
			break scan
		case wrote && !strings.HasPrefix(next(i+1), ">"):
			break scan
		case wrote, strings.HasPrefix(line, ">"):
		case watermarkPattern.MatchString(line) && strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
		default:
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// quotedHead says whether the lines start with the head of a quoted message, as
// Outlook writes it. A single line like "From: floor 3" isn't one.
func quotedHead(lines []string) bool {
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	if len(lines) == 0 || !fromLineRe.MatchString(lines[0]) {
		return false
	}
	date, about := false, false
	for _, line := range lines[1:min(len(lines), 6)] {
		date = date || dateLineRe.MatchString(line)
		about = about || aboutLineRe.MatchString(line)
	}
	return date && about
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
